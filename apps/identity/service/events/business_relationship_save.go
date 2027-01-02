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

package events //nolint:dupl // similar event handlers for different entity types

import (
	"context"
	"errors"

	"github.com/pitabwire/util"

	"github.com/antinvestor/service-fintech/apps/identity/service/models"
	"github.com/antinvestor/service-fintech/apps/identity/service/repository"
	"github.com/antinvestor/service-fintech/pkg/upsert"
)

const BusinessRelationshipSaveEvent = "business_relationship.save"

type BusinessRelationshipSave struct {
	repo repository.BusinessRelationshipRepository
}

func NewBusinessRelationshipSave(
	_ context.Context,
	repo repository.BusinessRelationshipRepository,
) *BusinessRelationshipSave {
	return &BusinessRelationshipSave{repo: repo}
}

func (e *BusinessRelationshipSave) Name() string     { return BusinessRelationshipSaveEvent }
func (e *BusinessRelationshipSave) PayloadType() any { return &models.BusinessRelationship{} }

func (e *BusinessRelationshipSave) Validate(_ context.Context, payload any) error {
	rel, ok := payload.(*models.BusinessRelationship)
	if !ok {
		return errors.New("payload is not of type models.BusinessRelationship")
	}
	if rel.GetID() == "" {
		return errors.New("business relationship ID should already have been set")
	}
	return nil
}

func (e *BusinessRelationshipSave) Execute(ctx context.Context, payload any) error {
	rel, ok := payload.(*models.BusinessRelationship)
	if !ok {
		return errors.New("payload is not of type models.BusinessRelationship")
	}

	logger := util.Log(ctx).WithFields(map[string]any{logFieldType: e.Name(), "relationship_id": rel.GetID()})
	defer logger.Release()

	if err := upsert.ByID(ctx, e.repo, rel); err != nil {
		logger.WithError(err).Error("could not save business relationship in db")
		return err
	}

	return nil
}
