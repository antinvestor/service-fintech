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

package repository

import (
	"context"
	"time"

	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/datastore/pool"
	"github.com/pitabwire/util"
	"gorm.io/gorm"

	"github.com/antinvestor/service-fintech/apps/operations/service/models"
	"github.com/antinvestor/service-fintech/pkg/audit"
	"github.com/antinvestor/service-fintech/pkg/constants"
	"github.com/antinvestor/service-fintech/pkg/dbmigrate"
)

// Migrate runs database migrations for all operations models.
func Migrate(ctx context.Context, dbManager datastore.Manager, migrationsDirPath string) error {
	dbPool, err := dbmigrate.Pool(ctx, dbManager)
	if err != nil {
		return err
	}

	if migrateErr := dbManager.Migrate(ctx, dbPool, migrationsDirPath,
		&models.TransferOrder{},
		&models.Obligation{},
		&models.IncomingPayment{},
		&models.AccountRef{},
		&models.LedgerRef{},
		&models.CBSSyncRecord{},
		&models.PayBack{},
		&models.TransactionCost{},
		&models.ServiceFee{},
		&audit.Event{},
	); migrateErr != nil {
		return migrateErr
	}

	if postErr := runPostMigrate(ctx, dbPool); postErr != nil {
		util.Log(ctx).WithError(postErr).Error("postMigrate -- failed")
		return postErr
	}

	return nil
}

// MigrateForTest applies the schema plus postMigrate against an already-open
// pool. Tests need the partial unique indexes, which are the whole point of
// the idempotency guarantees they exercise.
func MigrateForTest(ctx context.Context, dbPool pool.Pool) error {
	if err := dbPool.DB(ctx, false).AutoMigrate(
		&models.TransferOrder{},
		&models.Obligation{},
		&models.IncomingPayment{},
		&models.AccountRef{},
		&models.LedgerRef{},
		&models.CBSSyncRecord{},
		&models.PayBack{},
		&models.TransactionCost{},
		&models.ServiceFee{},
		&audit.Event{},
	); err != nil {
		return err
	}
	return runPostMigrate(ctx, dbPool)
}

// postMigrate applies schema changes that AutoMigrate cannot express, most
// notably partial unique indexes used as idempotency guards.
// serviceName keys the lock that serialises this service's schema steps.
const serviceName = "operations"

// runPostMigrate runs postMigrate in one transaction behind the service's
// schema-steps lock, so overlapping setup Jobs run it one at a time.
func runPostMigrate(ctx context.Context, dbPool pool.Pool) error {
	return dbmigrate.Serialised(ctx, dbPool, serviceName, func(tx *gorm.DB) error {
		return postMigrate(ctx, tx)
	})
}

func postMigrate(ctx context.Context, db *gorm.DB) error {
	// Partial unique index on transfer_orders.reference. The reference column
	// is used as a caller-supplied idempotency key (e.g. "repayment:{id}:principal")
	// so that retries of the same logical operation resolve to a single row.
	// Legacy rows with empty reference are excluded from the uniqueness constraint.
	if err := createPartialUniqueIndex(
		db,
		"uq_transfer_orders_reference",
		"transfer_orders",
		"reference",
		"reference <> ''",
	); err != nil {
		return err
	}

	// Partial unique index on incoming_payments.transaction_id. The payment
	// provider's transaction id is the dedupe key for inbound notifications;
	// without the index a retried notification creates a second payment row.
	// Legacy rows with an empty transaction id are excluded.
	if err := createPartialUniqueIndex(
		db,
		"uq_incoming_payments_transaction_id",
		"incoming_payments",
		"transaction_id",
		"transaction_id <> ''",
	); err != nil {
		return err
	}

	// A group member owes one savings and at most one penalty per period;
	// raising either is retried by the group service, so the database is
	// what keeps a retry from charging the member twice.
	if err := createPartialUniqueIndex(
		db,
		"uq_obligations_member_period_cause",
		"obligations",
		"membership_id, period_id, cause_type",
		"cause_type IN ('periodic_saving', 'penalty') AND deleted_at IS NULL",
	); err != nil {
		return err
	}

	// Allocation orders written before obligation_consumed existed had their
	// obligation consumed right after being written; mark them so a retry
	// does not try to consume again. Runs exactly once, behind a marker row
	// written in the same transaction: on the first deploy every existing
	// allocation order is by definition one written before the mark existed,
	// and no later deploy touches rows the new code wrote.
	if err := runBackfillOnce(ctx, db, "obligation_consumed_v1", func(tx *gorm.DB) error {
		return tx.Exec(
			"UPDATE transfer_orders SET obligation_consumed = true "+
				"WHERE reference LIKE 'payment:%:obligation:%' AND obligation_consumed = false AND state <> ?",
			int32(constants.StateShutdown),
		).Error
	}); err != nil {
		return err
	}

	return nil
}

// runBackfillOnce applies fn once per database. It claims the backfill by
// inserting its marker row first, with ON CONFLICT DO NOTHING: a marker that
// already exists means an earlier run applied it. db is the Serialised
// transaction, so a failing fn rolls the marker back with it.
func runBackfillOnce(_ context.Context, db *gorm.DB, name string, fn func(tx *gorm.DB) error) error {
	if err := db.Exec(
		"CREATE TABLE IF NOT EXISTS operations_backfills (name text PRIMARY KEY, applied_at timestamptz NOT NULL)",
	).Error; err != nil {
		return err
	}
	claimed := db.Exec(
		"INSERT INTO operations_backfills (name, applied_at) VALUES (?, ?) ON CONFLICT (name) DO NOTHING",
		name,
		time.Now().UTC(),
	)
	if claimed.Error != nil {
		return claimed.Error
	}
	if claimed.RowsAffected == 0 {
		return nil
	}
	return fn(db)
}

func createPartialUniqueIndex(db *gorm.DB, indexName, table, column, whereClause string) error {
	stmt := "CREATE UNIQUE INDEX IF NOT EXISTS " + indexName +
		" ON " + table + " (" + column + ") WHERE " + whereClause
	if err := db.Exec(stmt).Error; err != nil {
		util.Log(db.Statement.Context).
			WithField("index", indexName).
			WithError(err).
			Error("failed to create partial unique index")
		return err
	}
	return nil
}
