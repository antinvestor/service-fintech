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

// Package migrations_test checks every service's setup migrate against a
// fresh database.
package migrations_test

import (
	"context"
	"testing"
	"time"

	"github.com/pitabwire/frame/v3"
	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/datastore/pool"
	"github.com/pitabwire/frame/v3/frametests"
	"github.com/pitabwire/frame/v3/frametests/definition"
	"github.com/pitabwire/frame/v3/frametests/deps/testpostgres"
	"github.com/pitabwire/util"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	fundingrepo "github.com/antinvestor/service-fintech/apps/funding/service/repository"
	identityrepo "github.com/antinvestor/service-fintech/apps/identity/service/repository"
	limitsrepo "github.com/antinvestor/service-fintech/apps/limits/service/repository"
	loansrepo "github.com/antinvestor/service-fintech/apps/loans/service/repository"
	operationsrepo "github.com/antinvestor/service-fintech/apps/operations/service/repository"
	savingsrepo "github.com/antinvestor/service-fintech/apps/savings/service/repository"
	seedrepo "github.com/antinvestor/service-fintech/apps/seed/service/repository"
	stawirepo "github.com/antinvestor/service-fintech/apps/stawi/service/repository"
)

const (
	// overlappingJobs is how many setup Jobs migrate the fresh database at
	// once: the hook's Job and its retry, or two releases racing.
	overlappingJobs = 4
	// redeploys is how many later deploys migrate the same database, each
	// with overlappingJobs Jobs at once.
	redeploys       = 1
	migrateDeadline = 2 * time.Minute
)

type migrateFunc func(ctx context.Context, dbManager datastore.Manager, migrationsDirPath string) error

// services lists every setup migrate with its SQL migration directory, as
// the image ships it (seed and stawi ship none).
//
//nolint:gochecknoglobals // static test table
var services = []struct {
	name    string
	migrate migrateFunc
	dir     string
	models  func() []any
}{
	{"funding", fundingrepo.Migrate, "../../apps/funding/migrations", fundingrepo.Models},
	{"identity", identityrepo.Migrate, "../../apps/identity/migrations", identityrepo.Models},
	{"limits", limitsrepo.Migrate, "../../apps/limits/migrations", limitsrepo.Models},
	{"loans", loansrepo.Migrate, "../../apps/loans/migrations", loansrepo.Models},
	{"operations", operationsrepo.Migrate, "../../apps/operations/migrations", operationsrepo.Models},
	{"savings", savingsrepo.Migrate, "../../apps/savings/migrations", savingsrepo.Models},
	{"seed", seedrepo.Migrate, "", seedrepo.Models},
	{"stawi", stawirepo.Migrate, "", stawirepo.Models},
}

type concurrentMigrateSuite struct {
	frametests.FrameBaseTestSuite
}

func TestConcurrentMigrateSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Docker")
	}
	suite.Run(t, new(concurrentMigrateSuite))
}

func (s *concurrentMigrateSuite) SetupSuite() {
	s.InitResourceFunc = func(_ context.Context) []definition.TestResource {
		return []definition.TestResource{
			testpostgres.NewWithOpts("fintech_migrate",
				definition.WithUserName("ant"),
				definition.WithCredential("s3cr3t"),
				definition.WithEnableLogging(false),
			),
		}
	}
	s.FrameBaseTestSuite.SetupSuite()
}

// freshDatabase returns the DSN of a new, empty database.
func (s *concurrentMigrateSuite) freshDatabase(ctx context.Context) string {
	var db definition.DependancyConn
	for _, r := range s.Resources() {
		if r.Name() == testpostgres.PostgresqlDBImage && r.GetDS(ctx).IsDB() {
			db = r
		}
	}
	s.Require().NotNil(db, "postgres resource not found")
	ds, cleanup, err := db.GetRandomisedDS(ctx, util.RandomAlphaNumericString(8))
	s.Require().NoError(err)
	s.T().Cleanup(func() { cleanup(context.Background()) })
	return ds.String()
}

// migrateAsJob runs one setup migrate the way a setup Job does: its own
// service and connection pool.
func migrateAsJob(t *testing.T, name, dsn string, migrate migrateFunc, dir string) error {
	ctx, svc := frame.NewServiceWithContext(t.Context(),
		frame.WithName(name+"-setup"),
		frame.WithDatastore(pool.WithConnection(dsn, false)),
	)
	defer svc.Stop(ctx)
	svc.Init(ctx)

	ctx, cancel := context.WithTimeout(ctx, migrateDeadline)
	defer cancel()
	return migrate(ctx, svc.DatastoreManager(), dir)
}

// On a first deploy several setup Jobs can migrate the same empty database
// at once, and later deploys can overlap the same way. Every Job must
// succeed.
func (s *concurrentMigrateSuite) TestOverlappingFirstDeployMigrations() {
	for _, svc := range services {
		s.Run(svc.name, func() {
			t := s.T()
			dsn := s.freshDatabase(t.Context())

			errs := make(chan error, overlappingJobs)
			for range overlappingJobs {
				go func() { errs <- migrateAsJob(t, svc.name, dsn, svc.migrate, svc.dir) }()
			}
			for range overlappingJobs {
				require.NoError(t, <-errs, "an overlapping first-deploy migrate failed")
			}

			// A later deploy finds the schema in place and must change
			// nothing, however many Jobs overlap.
			for redeploy := 1; redeploy <= redeploys; redeploy++ {
				for range overlappingJobs {
					go func() { errs <- migrateAsJob(t, svc.name, dsn, svc.migrate, svc.dir) }()
				}
				for range overlappingJobs {
					require.NoError(t, <-errs, "an overlapping migrate of redeploy %d failed", redeploy)
				}
			}
		})
	}
}
