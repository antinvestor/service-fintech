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
	"unicode/utf8"

	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	identityv1 "buf.build/gen/go/antinvestor/identity/protocolbuffers/go/identity/v1"
	"github.com/pitabwire/frame/v3/data"
	"github.com/pitabwire/util"

	"github.com/antinvestor/service-fintech/apps/identity/service/models"
	"github.com/antinvestor/service-fintech/apps/identity/service/repository"
	"github.com/antinvestor/service-fintech/pkg/apperrors"
	"github.com/antinvestor/service-fintech/pkg/upsert"
)

const (
	maxRelationshipRoles    = 32
	maxRelationshipRoleSize = 64
	maxRelationshipNameSize = 255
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
	Delete(ctx context.Context, id string) error
}

type businessRelationshipBusiness struct {
	repo repository.BusinessRelationshipRepository
}

func NewBusinessRelationshipBusiness(
	_ context.Context,
	repo repository.BusinessRelationshipRepository,
) BusinessRelationshipBusiness {
	return &businessRelationshipBusiness{repo: repo}
}

func validRelationshipType(kind identityv1.BusinessRelationshipType) bool {
	switch kind {
	case identityv1.BusinessRelationshipType_BUSINESS_RELATIONSHIP_TYPE_EMPLOYEE,
		identityv1.BusinessRelationshipType_BUSINESS_RELATIONSHIP_TYPE_CUSTOMER,
		identityv1.BusinessRelationshipType_BUSINESS_RELATIONSHIP_TYPE_SUPPLIER:
		return true
	default:
		return false
	}
}

func validProfileID(id string) bool {
	if len(id) < 3 || len(id) > 40 {
		return false
	}
	for _, char := range id {
		switch {
		case char >= 'a' && char <= 'z',
			char >= '0' && char <= '9',
			char == '_', char == '-':
		default:
			return false
		}
	}
	return true
}

func validateBusinessRelationship(obj *identityv1.BusinessRelationshipObject) error {
	if obj == nil {
		return apperrors.NewError(apperrors.BadRequest, "business relationship is required")
	}
	if !validRelationshipType(obj.GetType()) {
		return apperrors.NewError(apperrors.BadRequest, "relationship type must be employee, customer or supplier")
	}
	name := strings.TrimSpace(obj.GetName())
	profileID := strings.TrimSpace(obj.GetProfileId())
	if name == "" && profileID == "" {
		return apperrors.NewError(apperrors.BadRequest, "relationship name or profile id is required")
	}
	if utf8.RuneCountInString(name) > maxRelationshipNameSize {
		return apperrors.NewError(apperrors.BadRequest, "relationship name is too long")
	}
	if profileID != "" && !validProfileID(profileID) {
		return apperrors.NewError(apperrors.BadRequest, "profile id is invalid")
	}
	if len(profileID) > relationshipProfileLen {
		return apperrors.NewError(apperrors.BadRequest, "profile id is too long")
	}
	if len(obj.GetRoles()) > maxRelationshipRoles {
		return apperrors.NewError(apperrors.BadRequest, "too many relationship roles")
	}
	for _, role := range obj.GetRoles() {
		if strings.TrimSpace(role) == "" || utf8.RuneCountInString(role) > maxRelationshipRoleSize {
			return apperrors.NewError(apperrors.BadRequest, "relationship role is invalid")
		}
	}
	switch obj.GetState() {
	case commonv1.STATE_CREATED,
		commonv1.STATE_CHECKED,
		commonv1.STATE_ACTIVE,
		commonv1.STATE_INACTIVE,
		commonv1.STATE_DELETED:
	default:
		return apperrors.NewError(apperrors.BadRequest, "relationship state is invalid")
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

	var existing *models.BusinessRelationship
	if rel.GetID() != "" {
		stored, getErr := b.repo.GetByID(ctx, rel.GetID())
		switch {
		case getErr == nil && stored != nil:
			existing = stored
			applyStoredTenancy(rel, stored)
			// Preserve the stored lifecycle state when an edit leaves it unspecified.
			if obj.GetState() == commonv1.STATE_CREATED {
				rel.State = stored.State
			}
		case getErr != nil && !data.ErrorIsNoRows(getErr):
			return nil, getErr
		}
	}
	if rel.State == int32(commonv1.STATE_CREATED.Number()) {
		rel.State = int32(commonv1.STATE_ACTIVE.Number())
	}

	if rel.State != int32(commonv1.STATE_DELETED.Number()) && rel.ProfileID != "" {
		other, dupErr := b.repo.GetByProfileAndType(ctx, rel.ProfileID, rel.RelationshipType)
		switch {
		case dupErr == nil && other != nil && other.GetID() != rel.GetID():
			return nil, ErrBusinessRelationshipDuplicate
		case dupErr != nil && !data.ErrorIsNoRows(dupErr):
			return nil, dupErr
		}
	}

	if err := upsert.ByID(ctx, b.repo, rel); err != nil {
		if data.ErrorIsDuplicateKey(err) {
			return nil, ErrBusinessRelationshipDuplicate
		}
		util.Log(ctx).WithError(err).WithField("relationship_id", rel.GetID()).
			Error("could not save business relationship")
		return nil, err
	}
	if stored, getErr := b.repo.GetByID(ctx, rel.GetID()); getErr == nil && stored != nil && existing == nil {
		rel = stored
	}
	return rel.ToAPI(), nil
}

func (b *businessRelationshipBusiness) Get(
	ctx context.Context,
	id string,
) (*identityv1.BusinessRelationshipObject, error) {
	rel, err := b.repo.GetByID(ctx, id)
	if err != nil || rel.State == int32(commonv1.STATE_DELETED.Number()) {
		return nil, apperrors.NewError(apperrors.NotFound, "business relationship not found")
	}
	return rel.ToAPI(), nil
}

func (b *businessRelationshipBusiness) Delete(ctx context.Context, id string) error {
	rel, err := b.repo.GetByID(ctx, id)
	if err != nil {
		if data.ErrorIsNoRows(err) {
			return apperrors.NewError(apperrors.NotFound, "business relationship not found")
		}
		return err
	}
	if rel.State == int32(commonv1.STATE_DELETED.Number()) {
		return nil
	}
	rel.State = int32(commonv1.STATE_DELETED.Number())
	if err := upsert.ByID(ctx, b.repo, rel); err != nil {
		util.Log(ctx).WithError(err).WithField("relationship_id", id).
			Error("could not delete business relationship")
		return err
	}
	return nil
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

	typeSet := make(map[int32]struct{})
	if req.GetType() != identityv1.BusinessRelationshipType_BUSINESS_RELATIONSHIP_TYPE_UNSPECIFIED {
		if !validRelationshipType(req.GetType()) {
			return apperrors.NewError(apperrors.BadRequest, "relationship type is invalid")
		}
		typeSet[int32(req.GetType())] = struct{}{}
	}
	for _, kind := range req.GetTypes() {
		if kind == identityv1.BusinessRelationshipType_BUSINESS_RELATIONSHIP_TYPE_UNSPECIFIED {
			continue
		}
		if !validRelationshipType(kind) {
			return apperrors.NewError(apperrors.BadRequest, "relationship type is invalid")
		}
		typeSet[int32(kind)] = struct{}{}
	}
	switch len(typeSet) {
	case 0:
	case 1:
		for kind := range typeSet {
			andQueryVal["relationship_type = ?"] = kind
		}
	default:
		kinds := make([]int32, 0, len(typeSet))
		for kind := range typeSet {
			kinds = append(kinds, kind)
		}
		andQueryVal["relationship_type IN ?"] = kinds
	}

	if len(req.GetStates()) > 0 {
		states := make([]int32, 0, len(req.GetStates()))
		for _, state := range req.GetStates() {
			switch state {
			case commonv1.STATE_CREATED,
				commonv1.STATE_CHECKED,
				commonv1.STATE_ACTIVE,
				commonv1.STATE_INACTIVE,
				commonv1.STATE_DELETED:
				states = append(states, int32(state))
			default:
				return apperrors.NewError(apperrors.BadRequest, "relationship state is invalid")
			}
		}
		andQueryVal["state IN ?"] = states
	}
	if !req.GetIncludeDeleted() {
		andQueryVal["state <> ?"] = int32(commonv1.STATE_DELETED.Number())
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
