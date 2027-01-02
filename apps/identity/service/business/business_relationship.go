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

package business

import (
	"context"
	"strings"

	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	identityv1 "buf.build/gen/go/antinvestor/identity/protocolbuffers/go/identity/v1"
	"github.com/pitabwire/frame/v3/data"
	fevents "github.com/pitabwire/frame/v3/events"
	"github.com/pitabwire/util"

	"github.com/antinvestor/service-fintech/apps/identity/service/events"
	"github.com/antinvestor/service-fintech/apps/identity/service/models"
	"github.com/antinvestor/service-fintech/apps/identity/service/repository"
	"github.com/antinvestor/service-fintech/pkg/apperrors"
)

const (
	maxRelationshipRoles    = 32
	maxRelationshipRoleSize = 64
	relationshipProfileLen  = 50
)

type BusinessRelationshipBusiness interface {
	Save(
		ctx context.Context,
		obj *identityv1.BusinessRelationshipObject,
	) (*identityv1.BusinessRelationshipObject, error)
	Get(ctx context.Context, id string) (*identityv1.BusinessRelationshipObject, error)
	Search(
		ctx context.Context,
		req *identityv1.BusinessRelationshipSearchRequest,
		consumer func(ctx context.Context, batch []*identityv1.BusinessRelationshipObject) error,
	) error
}

type businessRelationshipBusiness struct {
	eventsMan fevents.Manager
	repo      repository.BusinessRelationshipRepository
}

func NewBusinessRelationshipBusiness(
	_ context.Context,
	eventsMan fevents.Manager,
	repo repository.BusinessRelationshipRepository,
) BusinessRelationshipBusiness {
	return &businessRelationshipBusiness{eventsMan: eventsMan, repo: repo}
}

func validateBusinessRelationship(obj *identityv1.BusinessRelationshipObject) error {
	if obj == nil {
		return apperrors.NewError(apperrors.BadRequest, "business relationship is required")
	}
	switch obj.GetType() {
	case identityv1.BusinessRelationshipType_BUSINESS_RELATIONSHIP_TYPE_EMPLOYEE,
		identityv1.BusinessRelationshipType_BUSINESS_RELATIONSHIP_TYPE_CUSTOMER,
		identityv1.BusinessRelationshipType_BUSINESS_RELATIONSHIP_TYPE_SUPPLIER:
	default:
		return apperrors.NewError(apperrors.BadRequest, "relationship type must be employee, customer or supplier")
	}
	if strings.TrimSpace(obj.GetName()) == "" && strings.TrimSpace(obj.GetProfileId()) == "" {
		return apperrors.NewError(apperrors.BadRequest, "relationship name or profile id is required")
	}
	if len(obj.GetProfileId()) > relationshipProfileLen {
		return apperrors.NewError(apperrors.BadRequest, "profile id is too long")
	}
	if len(obj.GetRoles()) > maxRelationshipRoles {
		return apperrors.NewError(apperrors.BadRequest, "too many relationship roles")
	}
	for _, role := range obj.GetRoles() {
		if strings.TrimSpace(role) == "" || len(role) > maxRelationshipRoleSize {
			return apperrors.NewError(apperrors.BadRequest, "relationship role is invalid")
		}
	}
	return nil
}

func (b *businessRelationshipBusiness) Save(
	ctx context.Context,
	obj *identityv1.BusinessRelationshipObject,
) (*identityv1.BusinessRelationshipObject, error) {
	if err := validateBusinessRelationship(obj); err != nil {
		return nil, err
	}
	rel := models.BusinessRelationshipFromAPI(ctx, obj)
	if err := carryStoredTenancy(ctx, b.repo, rel); err != nil {
		return nil, err
	}
	// Preserve the stored lifecycle state when an edit leaves it unspecified.
	if rel.GetID() != "" && rel.State == 0 {
		if stored, getErr := b.repo.GetByID(ctx, rel.GetID()); getErr == nil && stored != nil {
			rel.State = stored.State
		}
	}
	if rel.State == 0 {
		rel.State = int32(commonv1.STATE_CREATED.Number())
	}
	if err := b.eventsMan.Emit(ctx, events.BusinessRelationshipSaveEvent, rel); err != nil {
		util.Log(ctx).WithError(err).Error("could not emit business relationship save event")
		return nil, err
	}
	return rel.ToAPI(), nil
}

func (b *businessRelationshipBusiness) Get(
	ctx context.Context,
	id string,
) (*identityv1.BusinessRelationshipObject, error) {
	rel, err := b.repo.GetByID(ctx, id)
	if err != nil {
		return nil, apperrors.NewError(apperrors.NotFound, "business relationship not found")
	}
	return rel.ToAPI(), nil
}

func (b *businessRelationshipBusiness) Search(
	ctx context.Context,
	req *identityv1.BusinessRelationshipSearchRequest,
	consumer func(ctx context.Context, batch []*identityv1.BusinessRelationshipObject) error,
) error {
	var searchOpts []data.SearchOption
	cursorOpts, cursorErr := cursorSearchOptions(req.GetCursor())
	if cursorErr != nil {
		return cursorErr
	}
	searchOpts = append(searchOpts, cursorOpts...)

	if req.GetQuery() != "" {
		searchOpts = append(searchOpts,
			data.WithSearchFiltersOrByValue(
				map[string]any{searchableTSQuery: req.GetQuery()},
			),
		)
	}
	andQueryVal := map[string]any{}
	if profileID := strings.TrimSpace(req.GetProfileId()); profileID != "" {
		andQueryVal["profile_id = ?"] = profileID
	}
	if req.GetType() != identityv1.BusinessRelationshipType_BUSINESS_RELATIONSHIP_TYPE_UNSPECIFIED {
		andQueryVal["relationship_type = ?"] = int32(req.GetType())
	}
	if len(req.GetStates()) > 0 {
		states := make([]int32, 0, len(req.GetStates()))
		for _, state := range req.GetStates() {
			states = append(states, int32(state))
		}
		andQueryVal["state IN ?"] = states
	}
	if len(andQueryVal) > 0 {
		searchOpts = append(searchOpts, data.WithSearchFiltersAndByValue(andQueryVal))
	}

	results, err := b.repo.Search(ctx, data.NewSearchQuery(searchOpts...))
	if err != nil {
		util.Log(ctx).WithError(err).Error("failed to search business relationships")
		return err
	}
	return workerpoolConsumeStream(ctx, results, func(batch []*models.BusinessRelationship) error {
		out := make([]*identityv1.BusinessRelationshipObject, 0, len(batch))
		for _, rel := range batch {
			out = append(out, rel.ToAPI())
		}
		return consumer(ctx, out)
	})
}
