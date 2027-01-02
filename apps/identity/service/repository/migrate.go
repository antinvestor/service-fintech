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

	"github.com/pitabwire/frame/v3/datastore"

	"github.com/antinvestor/service-fintech/apps/identity/service/models"
	"github.com/antinvestor/service-fintech/pkg/dbmigrate"
)

// Models are the models the service's schema is built from. Every
// column and index, including the partial unique indexes and the generated
// searchable columns, is declared on the model and applied by AutoMigrate.
func Models() []any {
	return []any{
		&models.Organization{},
		&models.Branch{},
		&models.Agent{},
		&models.AgentBranch{},
		&models.Client{},
		&models.ClientAssignmentHistory{},
		&models.ClientResponsibilityHistory{},
		&models.CreditLimitChangeRequest{},
		&models.ApprovalCase{},
		&models.ClientGroup{},
		&models.Membership{},
		&models.Investor{},
		&models.WorkforceMember{},
		&models.Department{},
		&models.Position{},
		&models.PositionAssignment{},
		&models.InternalTeam{},
		&models.TeamMembership{},
		&models.AccessRoleAssignment{},
		&models.BusinessRelationship{},
		&models.ClientDataEntry{},
		&models.ClientDataEntryHistory{},
		&models.FormTemplate{},
		&models.FormSubmission{},
		&models.ClientRelationship{},
		&models.ClientConsentChallenge{},
	}
}

// Migrate runs database migrations for all identity models.
func Migrate(ctx context.Context, dbManager datastore.Manager, migrationsDirPath string) error {
	dbPool, err := dbmigrate.Pool(ctx, dbManager)
	if err != nil {
		return err
	}
	return dbManager.Migrate(ctx, dbPool, migrationsDirPath, Models()...)
}
