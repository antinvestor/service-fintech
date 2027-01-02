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

	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/datastore/pool"
	"github.com/pitabwire/frame/v3/workerpool"

	"github.com/antinvestor/service-fintech/apps/identity/service/models"
)

type BusinessRelationshipRepository interface {
	datastore.BaseRepository[*models.BusinessRelationship]
	// GetByProfileAndType finds the live relationship for a profile and type
	// in the caller's partition scope, if any.
	GetByProfileAndType(
		ctx context.Context,
		profileID string,
		relationshipType int32,
	) (*models.BusinessRelationship, error)
}

type businessRelationshipRepository struct {
	datastore.BaseRepository[*models.BusinessRelationship]
}

func NewBusinessRelationshipRepository(
	ctx context.Context,
	dbPool pool.Pool,
	workMan workerpool.Manager,
) BusinessRelationshipRepository {
	return &businessRelationshipRepository{
		BaseRepository: datastore.NewBaseRepository[*models.BusinessRelationship](
			ctx, dbPool, workMan, func() *models.BusinessRelationship { return &models.BusinessRelationship{} },
		),
	}
}

func (repo *businessRelationshipRepository) GetByProfileAndType(
	ctx context.Context,
	profileID string,
	relationshipType int32,
) (*models.BusinessRelationship, error) {
	rel := models.BusinessRelationship{}
	err := repo.Pool().DB(ctx, true).
		Where(
			"profile_id = ? AND relationship_type = ? AND state <> ? AND deleted_at IS NULL",
			profileID, relationshipType, int32(commonv1.STATE_DELETED.Number()),
		).
		First(&rel).Error
	if err != nil {
		return nil, err
	}
	return &rel, nil
}
