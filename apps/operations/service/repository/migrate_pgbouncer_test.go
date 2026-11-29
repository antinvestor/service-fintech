// Copyright 2023-2026 Ant Investor Ltd
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package repository_test

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	"github.com/pitabwire/frame/v3"
	"github.com/pitabwire/frame/v3/datastore/pool"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/antinvestor/service-fintech/apps/operations/service/repository"
)

const (
	// Images pinned by digest, as in frame's own pooler tests.
	bouncerPostgresImage = "postgres:17-alpine@sha256:" +
		"f9cf3e1f0066f0eb0c48707d864f0ac5941e9ff454a072077d97a4d278d07d73"
	// PgBouncer 1.26.1, the pooler the platform runs in transaction mode.
	bouncerImage = "edoburu/pgbouncer@sha256:" +
		"8638aa563607256d3c7440437534195f1066a92b68015d89ae9d6b935b444a6d"

	bouncerUser     = "ant"
	bouncerPassword = "s3cr3t"
	bouncerDB       = "operations"
	bouncerPGAlias  = "pg"

	migrateDeadline = 60 * time.Second
)

// startBehindPgBouncer starts Postgres and a transaction-mode PgBouncer in
// front of it, returning the direct and the pooled DSN.
func startBehindPgBouncer(t *testing.T) (string, string) {
	t.Helper()
	ctx := t.Context()

	nw, err := network.New(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = nw.Remove(context.Background()) })

	pg, err := tcpostgres.Run(ctx, bouncerPostgresImage,
		tcpostgres.WithDatabase(bouncerDB),
		tcpostgres.WithUsername(bouncerUser),
		tcpostgres.WithPassword(bouncerPassword),
		network.WithNetwork([]string{bouncerPGAlias}, nw),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).WithStartupTimeout(90*time.Second)),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pg.Terminate(context.Background()) })
	direct, err := pg.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	bouncer, err := testcontainers.Run(ctx, bouncerImage,
		network.WithNetwork(nil, nw),
		testcontainers.WithEnv(map[string]string{
			"DB_HOST":                 bouncerPGAlias,
			"DB_USER":                 bouncerUser,
			"DB_PASSWORD":             bouncerPassword,
			"DB_NAME":                 bouncerDB,
			"AUTH_TYPE":               "scram-sha-256",
			"POOL_MODE":               "transaction",
			"DEFAULT_POOL_SIZE":       "4",
			"MAX_PREPARED_STATEMENTS": "200",
		}),
		testcontainers.WithExposedPorts("5432/tcp"),
		testcontainers.WithWaitStrategy(wait.ForListeningPort("5432/tcp").WithStartupTimeout(60*time.Second)),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = bouncer.Terminate(context.Background()) })
	host, err := bouncer.Host(ctx)
	require.NoError(t, err)
	port, err := bouncer.MappedPort(ctx, "5432/tcp")
	require.NoError(t, err)
	pooled := fmt.Sprintf("postgres://%s:%s@%s/%s?sslmode=disable",
		bouncerUser, bouncerPassword, net.JoinHostPort(host, port.Port()), bouncerDB)
	return direct, pooled
}

// migrateOnce runs the operations setup migrate through dsn as a fresh setup
// Job would, bounded by migrateDeadline.
func migrateOnce(t *testing.T, dsn string) error {
	t.Helper()
	ctx, svc := frame.NewServiceWithContext(t.Context(),
		frame.WithName("operations-migrate-pgbouncer"),
		frame.WithDatastore(pool.WithConnection(dsn, false)),
	)
	defer svc.Stop(ctx)
	svc.Init(ctx)

	ctx, cancel := context.WithTimeout(ctx, migrateDeadline)
	defer cancel()
	return repository.Migrate(ctx, svc.DatastoreManager(), "../../migrations")
}

// advisoryLocksHeld counts advisory locks held by any server session,
// checked directly against Postgres.
func advisoryLocksHeld(t *testing.T, direct string) int {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), direct)
	require.NoError(t, err)
	defer func() { _ = conn.Close(context.Background()) }()
	var n int
	require.NoError(t, conn.QueryRow(t.Context(),
		`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND granted`).Scan(&n))
	return n
}

// The migration Jobs connect through the transaction-mode PgBouncer that the
// runtime pods share. Repeated and overlapping migrates must each finish and
// leave no advisory lock behind on a pooled server session: a leaked session
// lock makes the next migrate wait until its Job deadline.
func TestMigrateRepeatedlyBehindTransactionPgBouncer(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Docker")
	}
	direct, pooled := startBehindPgBouncer(t)

	// Runtime traffic on the same PgBouncer pool, so server sessions are
	// handed between clients as they are in production.
	runtime, err := sql.Open("pgx", pooled)
	require.NoError(t, err)
	t.Cleanup(func() { _ = runtime.Close() })
	stop := make(chan struct{})
	var traffic sync.WaitGroup
	for range 4 {
		traffic.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					_, _ = runtime.Exec("SELECT pg_sleep(0.01)")
				}
			}
		})
	}
	t.Cleanup(func() {
		close(stop)
		traffic.Wait()
	})

	for run := 1; run <= 3; run++ {
		start := time.Now()
		require.NoError(t, migrateOnce(t, pooled), "migrate run %d", run)
		t.Logf("migrate run %d took %s", run, time.Since(start).Round(time.Millisecond))
		require.Eventually(t, func() bool { return advisoryLocksHeld(t, direct) == 0 },
			5*time.Second, 50*time.Millisecond, "migrate run %d leaked an advisory lock", run)
	}

	// Two Jobs overlapping (a retried hook next to the original) both finish.
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- migrateOnce(t, pooled) }()
	}
	for range 2 {
		require.NoError(t, <-errs, "overlapping migrate")
	}
	require.Eventually(t, func() bool { return advisoryLocksHeld(t, direct) == 0 },
		5*time.Second, 50*time.Millisecond, "overlapping migrates leaked an advisory lock")
}
