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

package migrations_test

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pitabwire/frame/v3"
	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/datastore/pool"
	"github.com/stretchr/testify/require"
)

// searchableTables are the tables whose searchable column the search RPCs
// query, per service.
//
//nolint:gochecknoglobals // static test table
var searchableTables = map[string][]string{
	"identity": {
		"organizations", "org_units", "agents", "clients", "client_groups", "memberships", "investors",
		"workforce_members", "departments", "positions", "position_assignments", "internal_teams",
		"team_memberships", "access_role_assignments",
	},
	"loans": {"loan_products", "loan_requests", "loan_accounts"},
}

// partialUniqueIndexes are the idempotency and uniqueness guards, per
// service, with the text their definition must contain.
//
//nolint:gochecknoglobals // static test table
var partialUniqueIndexes = map[string]map[string]string{
	"operations": {
		"uq_transfer_orders_reference":        "(reference) WHERE ((reference)::text <> ''::text)",
		"uq_incoming_payments_transaction_id": "(transaction_id) WHERE ((transaction_id)::text <> ''::text)",
		"uq_obligations_member_period_cause":  "(membership_id, period_id, cause_type) WHERE",
	},
	"seed": {
		"uq_seed_loan_requests_idempotency_key": "(idempotency_key) WHERE ((idempotency_key)::text <> ''::text)",
		"uq_seed_ussd_pins_profile":             "(partition_id, profile_id) WHERE (deleted_at IS NULL)",
	},
	"stawi": {
		"uq_periods_parent_period_id":  "(parent_period_id) WHERE ((parent_period_id)::text <> ''::text)",
		"uq_periods_tenure_position":   "(tenure_id, \"position\") WHERE ((tenure_id)::text <> ''::text)",
		"uq_tenures_active_group":      "(group_id) WHERE (state = 3)",
		"uq_loan_offers_window_member": "(loan_window_id, membership_id) WHERE ((loan_window_id)::text <> ''::text)",
	},
}

// A fresh database is set up entirely from the models: every searchable
// column is a generated column with its GIN index, every guard index
// exists, and no hand-made trigger or bookkeeping table is left.
// (savings still builds its searchable columns in SQL migration files.)
func (s *concurrentMigrateSuite) TestFreshDatabaseSchemaComesFromTheModels() {
	for _, svc := range services {
		s.Run(svc.name, func() {
			t := s.T()
			dsn := s.freshDatabase(t.Context())
			require.NoError(t, migrateAsJob(t, svc.name, dsn, svc.migrate, svc.dir))

			conn, err := pgx.Connect(t.Context(), dsn)
			require.NoError(t, err)
			defer func() { _ = conn.Close(t.Context()) }()

			for _, table := range searchableTables[svc.name] {
				var generated string
				require.NoError(t, conn.QueryRow(
					t.Context(),
					"SELECT attgenerated::text FROM pg_attribute WHERE attrelid = to_regclass($1) AND attname = 'searchable'",
					table,
				).Scan(&generated), "%s has no searchable column", table)
				require.Equal(t, "s", generated, "%s.searchable must be a stored generated column", table)

				var indexDef string
				require.NoError(t, conn.QueryRow(t.Context(),
					"SELECT indexdef FROM pg_indexes WHERE indexname = $1", "idx_"+table+"_searchable",
				).Scan(&indexDef), "%s has no searchable index", table)
				require.Contains(t, indexDef, "USING gin (searchable)")

				var triggers int
				require.NoError(t, conn.QueryRow(t.Context(),
					"SELECT count(*) FROM pg_trigger WHERE tgrelid = to_regclass($1) AND NOT tgisinternal",
					table).Scan(&triggers))
				require.Zero(t, triggers, "%s.searchable needs no trigger", table)
			}

			for name, want := range partialUniqueIndexes[svc.name] {
				var indexDef string
				require.NoError(t, conn.QueryRow(t.Context(),
					"SELECT indexdef FROM pg_indexes WHERE indexname = $1", name,
				).Scan(&indexDef), "index %s is missing", name)
				require.Contains(t, indexDef, "CREATE UNIQUE INDEX")
				require.Contains(t, indexDef, want)
			}

			for _, table := range []string{"searchable_column_specs", "operations_backfills"} {
				var exists bool
				require.NoError(
					t,
					conn.QueryRow(t.Context(), "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists),
				)
				require.False(t, exists, "%s is not part of the schema", table)
			}
		})
	}
}

// noOpMigrateBudget bounds a later deploy's AutoMigrate of a schema that is
// already in place, while serving pods read every table.
const noOpMigrateBudget = 20 * time.Second

// A later deploy migrates while the old pods still serve. When the schema
// the models declare is already in place, AutoMigrate must change nothing
// and so take no lock that conflicts with a reader: with a transaction
// holding ACCESS SHARE on every table, as reads do, it still finishes.
//
// This covers the models only. Frame's own tenancy install, which runs after
// AutoMigrate, re-runs ALTER TABLE ... ENABLE ROW LEVEL SECURITY and drops
// and recreates each policy on every migrate; that is a frame issue.
func (s *concurrentMigrateSuite) TestNoOpModelMigrateDoesNotBlockReaders() {
	for _, svc := range services {
		s.Run(svc.name, func() {
			t := s.T()
			dsn := s.freshDatabase(t.Context())
			require.NoError(t, migrateAsJob(t, svc.name, dsn, svc.migrate, svc.dir))

			reader, err := pgx.Connect(t.Context(), dsn)
			require.NoError(t, err)
			defer func() { _ = reader.Close(context.Background()) }()
			tx, err := reader.Begin(t.Context())
			require.NoError(t, err)
			defer func() { _ = tx.Rollback(context.Background()) }()

			rows, err := tx.Query(t.Context(), "SELECT tablename FROM pg_tables WHERE schemaname = 'public'")
			require.NoError(t, err)
			tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
			require.NoError(t, err)
			require.NotEmpty(t, tables)
			for _, table := range tables {
				_, err = tx.Exec(t.Context(), "LOCK TABLE "+pgx.Identifier{table}.Sanitize()+" IN ACCESS SHARE MODE")
				require.NoError(t, err)
			}

			ctx, svcFrame := frame.NewServiceWithContext(t.Context(),
				frame.WithName(svc.name+"-automigrate"),
				frame.WithDatastore(pool.WithConnection(dsn, false)),
			)
			defer svcFrame.Stop(ctx)
			svcFrame.Init(ctx)
			db := svcFrame.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName).DB(ctx, false)

			ctx, cancel := context.WithTimeout(ctx, noOpMigrateBudget)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- db.WithContext(ctx).AutoMigrate(svc.models()...) }()
			select {
			case err = <-done:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatalf("a no-op AutoMigrate waited on a lock the readers hold for %s", noOpMigrateBudget)
			}
		})
	}
}
