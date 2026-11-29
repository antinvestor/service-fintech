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

	"github.com/pitabwire/frame/v3"
	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/datastore/pool"
	"github.com/pitabwire/frame/v3/frametests/definition"
	"github.com/pitabwire/frame/v3/frametests/deps/testpostgres"
	"github.com/pitabwire/util"

	"github.com/antinvestor/service-fintech/apps/operations/service/repository"
)

// Overlapping setup Jobs run the post-migrate step at the same moment. Each
// must succeed, and the obligation_consumed backfill is recorded once.
func (s *claimsSuite) TestOverlappingPostMigrateStepsAllSucceed() {
	ctx := s.T().Context()
	var db definition.DependancyConn
	for _, r := range s.Resources() {
		if r.Name() == testpostgres.PostgresqlDBImage && r.GetDS(ctx).IsDB() {
			db = r
		}
	}
	s.Require().NotNil(db, "postgres resource not found")
	dsn, cleanup, err := db.GetRandomisedDS(ctx, util.RandomAlphaNumericString(8))
	s.Require().NoError(err)
	s.T().Cleanup(func() { cleanup(context.Background()) })

	ctx, svc := frame.NewServiceWithContext(ctx,
		frame.WithName("operations-migrate-steps"),
		frame.WithDatastore(pool.WithConnection(dsn.String(), false)),
	)
	s.T().Cleanup(func() { svc.Stop(ctx) })
	svc.Init(ctx)
	s.Require().NoError(repository.Migrate(ctx, svc.DatastoreManager(), "../../migrations"))
	dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)

	const jobs = 8
	errs := make(chan error, jobs)
	for range jobs {
		go func() { errs <- repository.RunPostMigrate(ctx, dbPool) }()
	}
	for range jobs {
		s.Require().NoError(<-errs)
	}

	var markers int64
	s.Require().NoError(dbPool.DB(ctx, false).Raw(
		"SELECT count(*) FROM operations_backfills WHERE name = 'obligation_consumed_v1'",
	).Scan(&markers).Error)
	s.Equal(int64(1), markers)
}
