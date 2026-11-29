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

package handlers

import (
	"context"
	"testing"

	operationsv1 "buf.build/gen/go/antinvestor/operations/protocolbuffers/go/operations/v1"
	"github.com/golang-jwt/jwt/v5"
	"github.com/pitabwire/frame/v3"
	"github.com/pitabwire/frame/v3/data"
	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/datastore/pool"
	"github.com/pitabwire/frame/v3/frametests"
	"github.com/pitabwire/frame/v3/frametests/definition"
	"github.com/pitabwire/frame/v3/frametests/deps/testpostgres"
	"github.com/pitabwire/frame/v3/security"
	"github.com/pitabwire/frame/v3/workerpool"
	"github.com/pitabwire/util"
	"github.com/stretchr/testify/suite"

	"github.com/antinvestor/service-fintech/apps/operations/service/models"
	"github.com/antinvestor/service-fintech/apps/operations/service/repository"
	"github.com/antinvestor/service-fintech/pkg/constants"
)

type incomingPaymentSearchSuite struct {
	frametests.FrameBaseTestSuite
}

func TestIncomingPaymentSearchSuite(t *testing.T) {
	suite.Run(t, new(incomingPaymentSearchSuite))
}

func (s *incomingPaymentSearchSuite) SetupSuite() {
	s.InitResourceFunc = func(_ context.Context) []definition.TestResource {
		return []definition.TestResource{
			testpostgres.NewWithOpts(
				"operations_payment_search",
				definition.WithUserName("ant"),
				definition.WithCredential("s3cr3t"),
				definition.WithEnableLogging(false),
			),
		}
	}
	s.FrameBaseTestSuite.SetupSuite()
}

func (s *incomingPaymentSearchSuite) newRepo() (context.Context, repository.IncomingPaymentRepository) {
	s.T().Helper()

	ctx := (&security.AuthenticationClaims{
		TenantID:         "tenant-ops",
		PartitionID:      "partition-ops",
		RegisteredClaims: jwt.RegisteredClaims{Subject: "profile-ops"},
	}).ClaimsToContext(s.T().Context())

	var db definition.DependancyConn
	for _, r := range s.Resources() {
		if r.Name() == testpostgres.PostgresqlDBImage && r.GetDS(ctx).IsDB() {
			db = r
		}
	}
	s.Require().NotNil(db, "postgres resource not found")

	dsn, cleanup, err := db.GetRandomisedDS(ctx, util.RandomAlphaNumericString(8))
	s.Require().NoError(err)
	s.T().Cleanup(func() { cleanup(ctx) })

	ctx, svc := frame.NewServiceWithContext(
		ctx,
		frame.WithName("operations-payment-search-test"),
		frame.WithDatastore(pool.WithConnection(dsn.String(), false)),
	)
	s.T().Cleanup(func() { svc.Stop(ctx) })
	svc.Init(ctx)

	dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)
	s.Require().NotNil(dbPool)
	s.Require().NoError(repository.MigrateForTest(ctx, dbPool))

	return ctx, repository.NewIncomingPaymentRepository(ctx, dbPool, svc.WorkManager())
}

func (s *incomingPaymentSearchSuite) seed(
	ctx context.Context,
	repo repository.IncomingPaymentRepository,
	txn, ownerID string,
	state int32,
	props data.JSONMap,
) {
	s.T().Helper()
	payment := &models.IncomingPayment{
		Amount:        1000,
		Currency:      "KES",
		TransactionID: txn,
		OwnerID:       ownerID,
		State:         state,
		Properties:    props,
	}
	payment.GenID(ctx)
	_, err := repo.CreateIfAbsent(ctx, payment)
	s.Require().NoError(err)
}

func (s *incomingPaymentSearchSuite) search(
	ctx context.Context,
	repo repository.IncomingPaymentRepository,
	req *operationsv1.IncomingPaymentSearchRequest,
) []string {
	s.T().Helper()
	results, err := repo.Search(ctx, incomingPaymentSearchQuery(req))
	s.Require().NoError(err)
	var got []string
	s.Require().NoError(workerpool.ConsumeResultStream(ctx, results, func(batch []*models.IncomingPayment) error {
		for _, p := range batch {
			got = append(got, p.TransactionID)
		}
		return nil
	}))
	return got
}

// Every filter the search request can set must compile under frame's search
// grammar and select the intended rows from a real database.
func (s *incomingPaymentSearchSuite) TestFiltersSelectIntendedPayments() {
	ctx, repo := s.newRepo()

	s.seed(ctx, repo, "unmatched-1", "", constants.StateJustCreated, data.JSONMap{
		"product_id": "prod-a", "reference": "REF-ALPHA", "payer_name": "Jane",
	})
	s.seed(ctx, repo, "unmatched-2", "", constants.StateJustCreated, data.JSONMap{"product_id": "prod-b"})
	s.seed(ctx, repo, "matched-1", "loan-1", constants.StateJustCreated, data.JSONMap{"product_id": "prod-a"})
	s.seed(ctx, repo, "booked-1", "", constants.StateActive, data.JSONMap{"product_id": "prod-a"})

	cases := map[string]struct {
		req  *operationsv1.IncomingPaymentSearchRequest
		want []string
	}{
		"no filters": {
			req:  &operationsv1.IncomingPaymentSearchRequest{},
			want: []string{"unmatched-1", "unmatched-2", "matched-1", "booked-1"},
		},
		"unmatched only": {
			req:  &operationsv1.IncomingPaymentSearchRequest{UnmatchedOnly: true},
			want: []string{"unmatched-1", "unmatched-2"},
		},
		"unmatched for a product": {
			req:  &operationsv1.IncomingPaymentSearchRequest{UnmatchedOnly: true, ProductId: "prod-a"},
			want: []string{"unmatched-1"},
		},
		"query matches jsonb reference": {
			req:  &operationsv1.IncomingPaymentSearchRequest{Query: "alpha"},
			want: []string{"unmatched-1"},
		},
		"query matches transaction id": {
			req:  &operationsv1.IncomingPaymentSearchRequest{Query: "matched-1"},
			want: []string{"unmatched-1", "matched-1"},
		},
	}
	for name, tc := range cases {
		s.Run(name, func() {
			s.ElementsMatch(tc.want, s.search(ctx, repo, tc.req))
		})
	}
}
