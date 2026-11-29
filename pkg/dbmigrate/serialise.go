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

package dbmigrate

import (
	"context"
	"fmt"
	"hash/fnv"

	"github.com/pitabwire/frame/v3/datastore/pool"
	"gorm.io/gorm"
)

// lockKeyPrefix namespaces the advisory key so it cannot collide with
// frame's migration lock or the advisory locks a service takes at runtime.
const lockKeyPrefix = "service-fintech:schema-steps:"

// LockKey derives the fixed advisory lock key for a service's schema steps.
// Overlapping setup Jobs of one service compute the same key.
func LockKey(service string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(lockKeyPrefix + service))
	return int64(h.Sum64()) //nolint:gosec // wraparound into the signed range is intended; pg keys are bigint
}

// Serialised runs fn in one transaction that first takes
// pg_advisory_xact_lock(LockKey(service)). It is for the schema steps a
// service runs around frame's migrate (renames, triggers, partial indexes,
// backfills), which frame's own migration lock does not cover. Overlapping
// setup Jobs run them one at a time, and each sees the previous one's work
// complete or not at all.
//
// The lock is transaction-scoped: Postgres releases it at commit or
// rollback, so it cannot leak onto a pooled server session behind
// transaction-mode PgBouncer. A statement fn deliberately lets fail must run
// in a nested transaction (a savepoint), since a failed statement aborts the
// whole transaction.
func Serialised(ctx context.Context, dbPool pool.Pool, service string, fn func(tx *gorm.DB) error) error {
	if dbPool == nil {
		return ErrPoolNotInitialised
	}
	db := dbPool.DB(ctx, false)
	if db == nil {
		return ErrPoolNotInitialised
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", LockKey(service)).Error; err != nil {
			return fmt.Errorf("schema steps lock: %w", err)
		}
		return fn(tx)
	})
}

// RenameIndex renames index oldName to newName when oldName exists and
// newName does not, and does nothing otherwise. It checks first instead of
// letting ALTER INDEX fail, because a failed statement would abort the
// Serialised transaction it runs in.
func RenameIndex(tx *gorm.DB, oldName, newName string) error {
	if oldName == newName {
		return nil
	}
	var state struct {
		OldExists bool
		NewExists bool
	}
	if err := tx.Raw(
		"SELECT to_regclass(?) IS NOT NULL AS old_exists, to_regclass(?) IS NOT NULL AS new_exists",
		oldName, newName,
	).Scan(&state).Error; err != nil {
		return fmt.Errorf("rename index %s: %w", oldName, err)
	}
	if !state.OldExists || state.NewExists {
		return nil
	}
	if err := tx.Exec("ALTER INDEX " + oldName + " RENAME TO " + newName).Error; err != nil {
		return fmt.Errorf("rename index %s to %s: %w", oldName, newName, err)
	}
	return nil
}
