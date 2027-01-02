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

package models

import (
	"context"
	"encoding/json"
	"strings"

	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	identityv1 "buf.build/gen/go/antinvestor/identity/protocolbuffers/go/identity/v1"
	"github.com/pitabwire/frame/v3/data"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// BusinessRelationship is a profile's relationship with a business partition:
// employee, customer or supplier. The profile owns contacts and addresses;
// this row owns the relationship type, business-local label, roles and state.
type BusinessRelationship struct {
	data.BaseModel
	// Searchable is the full-text vector the search RPC matches. Postgres
	// computes it on every write; gorm never reads or writes it.
	Searchable string `gorm:"type:tsvector GENERATED ALWAYS AS (setweight(to_tsvector('english', coalesce(name, '')), 'A') || setweight(to_tsvector('english', coalesce(profile_id, '')), 'A') || setweight(to_tsvector('english', coalesce(roles, '')), 'B') || setweight(to_tsvector('english', coalesce(properties::text, '')), 'C')) STORED;->:false;<-:false;index:idx_business_relationships_searchable,type:gin"`
	ProfileID  string `gorm:"type:varchar(50);index:idx_business_relationship_profile"`
	Name       string `gorm:"type:varchar(255)"`
	// RelationshipType maps to identityv1.BusinessRelationshipType.
	RelationshipType int32 `gorm:"index:idx_business_relationship_type"`
	// Roles is a JSON array of business-defined role keys (e.g. employee roles).
	Roles      string `gorm:"type:text"`
	State      int32
	Properties data.JSONMap
}

func (m *BusinessRelationship) TableName() string { return "business_relationships" }

func (m *BusinessRelationship) ToAPI() *identityv1.BusinessRelationshipObject {
	return &identityv1.BusinessRelationshipObject{
		Id:          m.GetID(),
		ProfileId:   m.ProfileID,
		Name:        m.Name,
		Type:        identityv1.BusinessRelationshipType(m.RelationshipType),
		Roles:       decodeRelationshipRoles(m.Roles),
		State:       commonv1.STATE(m.State),
		Properties:  m.Properties.ToProtoStruct(),
		PartitionId: m.PartitionID,
		CreatedAt:   timestamppb.New(m.CreatedAt),
		UpdatedAt:   timestamppb.New(m.ModifiedAt),
	}
}

func BusinessRelationshipFromAPI(
	ctx context.Context,
	obj *identityv1.BusinessRelationshipObject,
) *BusinessRelationship {
	if obj == nil {
		return nil
	}

	model := &BusinessRelationship{
		ProfileID:        strings.TrimSpace(obj.GetProfileId()),
		Name:             strings.TrimSpace(obj.GetName()),
		RelationshipType: int32(obj.GetType()),
		Roles:            encodeRelationshipRoles(obj.GetRoles()),
		State:            int32(obj.GetState()),
	}
	if obj.GetProperties() != nil {
		model.Properties = (&data.JSONMap{}).FromProtoStruct(obj.GetProperties())
	}

	model.GenID(ctx)
	if model.ValidXID(obj.GetId()) {
		model.ID = obj.GetId()
	}

	return model
}

func encodeRelationshipRoles(roles []string) string {
	clean := make([]string, 0, len(roles))
	seen := make(map[string]struct{}, len(roles))
	for _, raw := range roles {
		role := strings.TrimSpace(strings.ToLower(raw))
		if role == "" {
			continue
		}
		if _, dup := seen[role]; dup {
			continue
		}
		seen[role] = struct{}{}
		clean = append(clean, role)
	}
	encoded, err := json.Marshal(clean)
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

func decodeRelationshipRoles(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}
	var roles []string
	if err := json.Unmarshal([]byte(raw), &roles); err != nil {
		return []string{}
	}
	return roles
}
