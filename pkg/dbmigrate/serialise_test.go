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

package dbmigrate_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/antinvestor/service-fintech/pkg/dbmigrate"
)

func TestLockKeyIsStablePerService(t *testing.T) {
	// The key must not change between releases: an old and a new Job overlap.
	require.Equal(t, int64(8409890174304878757), dbmigrate.LockKey("identity"))
	require.NotEqual(t, dbmigrate.LockKey("identity"), dbmigrate.LockKey("loans"))
}

func TestSerialisedNeedsAPool(t *testing.T) {
	err := dbmigrate.Serialised(t.Context(), nil, "x", func(*gorm.DB) error { return nil })
	require.ErrorIs(t, err, dbmigrate.ErrPoolNotInitialised)
}
