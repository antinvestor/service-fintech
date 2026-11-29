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
	"time"

	"github.com/pitabwire/frame/v3/data"
)

// LoanOfferResponse defines a member's response to a loan offer.
type LoanOfferResponse int32

const (
	LoanOfferResponseNone   LoanOfferResponse = 0
	LoanOfferResponseAccept LoanOfferResponse = 1
	LoanOfferResponseReject LoanOfferResponse = 2
	LoanOfferResponseHalf   LoanOfferResponse = 3
	LoanOfferResponseBlock  LoanOfferResponse = 4
	LoanOfferResponseCustom LoanOfferResponse = 5
)

// LoanOfferType defines whether a loan was offered or self-initiated.
type LoanOfferType int32

const (
	LoanOfferTypeUnspecified   LoanOfferType = 0
	LoanOfferTypeOffered       LoanOfferType = 1
	LoanOfferTypeSelfInitiated LoanOfferType = 2
)

// LoanWindow represents a lending window for a member within a group cycle.
type LoanWindow struct {
	data.BaseModel
	GroupID        string `gorm:"type:varchar(50);index:idx_lw_group;not null"`
	MembershipID   string `gorm:"type:varchar(50);index:idx_lw_member;not null"`
	TenureID       string `gorm:"type:varchar(50);index:idx_lw_tenure;not null"`
	PeriodID       string `gorm:"type:varchar(50);index:idx_lw_period;not null"`
	GracePeriod    int32
	LoanTenure     int32
	Position       int32
	PeriodicAmount int64 // minor units
	// LeverageHundredths is the leverage factor scaled by 100: 190 means 1.90x.
	// The column keeps its original name so no rename migration is needed.
	LeverageHundredths int64  `gorm:"column:leverage"`
	Currency           string `gorm:"type:varchar(3)"`
	State              int32
	Properties         data.JSONMap
}

func (m *LoanWindow) TableName() string { return "loan_windows" }

// LoanOffer represents a loan offer to a member (maps from Java LoanRequest).
type LoanOffer struct {
	data.BaseModel
	// One offer per member per loan window: generating a window's offers
	// again (a retried window open) must not offer anyone a second loan.
	MembershipID   string `gorm:"type:varchar(50);index:idx_lo_member;not null;uniqueIndex:uq_loan_offers_window_member,priority:2"`
	LoanWindowID   string `gorm:"type:varchar(50);index:idx_lo_window;not null;uniqueIndex:uq_loan_offers_window_member,priority:1,where:loan_window_id <> ''"`
	PeriodID       string `gorm:"type:varchar(50);index:idx_lo_period;not null"`
	Amount         int64  // minor units - offered amount
	Currency       string `gorm:"type:varchar(3)"`
	OfferType      int32  `gorm:"column:offer_type"`
	Response       int32  // LoanOfferResponse
	ExpiryDate     *time.Time
	NotificationID string `gorm:"type:varchar(50)"`
	Description    string `gorm:"type:text"`
	LoanAccountID  string `gorm:"type:varchar(50)"` // cross-ref to Lender LoanAccountObject
	ApplicationID  string `gorm:"type:varchar(50)"` // the loans service's loan request id
	// DisbursementID is the loans service's disbursement of the offer's loan.
	DisbursementID string `gorm:"type:varchar(50)"`
	// OriginationStatus is empty until the member accepts; see
	// OriginationPending and its siblings.
	OriginationStatus string `gorm:"type:varchar(20);index:idx_lo_origination"`
	// RetryAt is when the scheduled sweep may next try an offer whose last
	// step failed, so one stuck offer never blocks the rest.
	RetryAt    *time.Time `gorm:"index:idx_lo_retry_at"`
	State      int32
	Properties data.JSONMap
}

// Origination statuses of an accepted offer. Pending covers every step from
// acceptance to a settled disbursement, so a retry resumes where it stopped.
const (
	OriginationPending   = "pending"
	OriginationDisbursed = "disbursed"
	OriginationFailed    = "failed"
)

func (m *LoanOffer) TableName() string { return "loan_offers" }

// PeriodType defines the period frequency.
type PeriodType int32

const (
	PeriodTypeUnspecified PeriodType = 0
	PeriodTypeWeekly      PeriodType = 1
	PeriodTypeBiweekly    PeriodType = 2
	PeriodTypeMonthly     PeriodType = 3
)

// InfractionType defines types of infractions.
type InfractionType int32

const (
	InfractionTypeUnspecified               InfractionType = 0
	InfractionTypeGroupClosedOwesMoney      InfractionType = 1
	InfractionTypeGroupInactivated          InfractionType = 2
	InfractionTypeGroupClosedVoluntarily    InfractionType = 3
	InfractionTypeAccountInvalid            InfractionType = 4
	InfractionTypeSavingsLowerThanExpected  InfractionType = 5
	InfractionTypeLoanPaymentsNotAsExpected InfractionType = 6
	InfractionTypeSystemError               InfractionType = 7
)

// Tenure represents a group's lifecycle period (e.g. 52 weeks).
type Tenure struct {
	data.BaseModel
	// One active tenure per group (state 3 is active): "open a tenure" claims
	// it, and only the database can enforce it under concurrency.
	GroupID   string `gorm:"type:varchar(50);index:idx_ten_group;not null;uniqueIndex:uq_tenures_active_group,where:state = 3"`
	StartDate *time.Time
	EndDate   *time.Time
	Duration  int32 // number of periods
	Position  int32
	// Welcomed marks a tenure whose setup finished: ledger accounts, lender
	// registration, the first period and its obligations, and the welcome.
	Welcomed bool
	// SetupRetryAt holds setup off a tenure whose last attempt failed.
	SetupRetryAt *time.Time
	// CheckedAt is when the group's state in identity was last compared
	// with this tenure.
	CheckedAt  *time.Time `gorm:"index:idx_ten_checked_at"`
	State      int32
	Properties data.JSONMap
}

func (m *Tenure) TableName() string { return "tenures" }
func (m *Tenure) SetVersion(v uint) { m.Version = v }

// Period represents a single time period within a tenure (e.g. 1 week).
type Period struct {
	data.BaseModel
	GroupID string `gorm:"type:varchar(50);index:idx_per_group;not null"`
	// One period per position within a tenure: "open the next period" claims
	// it, and only the database can enforce it under concurrency.
	TenureID   string `gorm:"type:varchar(50);index:idx_per_tenure;not null;uniqueIndex:uq_periods_tenure_position,priority:1,where:tenure_id <> ''"`
	StartDate  *time.Time
	EndDate    *time.Time
	PeriodType int32 `gorm:"column:period_type"`
	Position   int32 `gorm:"uniqueIndex:uq_periods_tenure_position,priority:2"`
	// ParentPeriodID is empty for the first period of a tenure, so the unique
	// index covers only periods that name a parent: every tenure can have
	// exactly one first period.
	ParentPeriodID string `gorm:"type:varchar(50);index:idx_per_parent;uniqueIndex:uq_periods_parent_period_id,where:parent_period_id <> ''"`
	// CloseRetryAt holds closing off a due period whose last attempt failed.
	CloseRetryAt *time.Time
	// NextReminderAt is when members still owing are next reminded; empty
	// once every reminder of the period has gone out.
	NextReminderAt *time.Time `gorm:"index:idx_per_next_reminder"`
	State          int32
	Properties     data.JSONMap
}

func (m *Period) TableName() string { return "periods" }
func (m *Period) SetVersion(v uint) { m.Version = v }

// Notice records a notification stawi sent, under a key naming what it was
// about (for example a period, a member and a reminder offset). The unique
// key is claimed before the message goes out, so a retried job never sends
// the same message twice.
type Notice struct {
	data.BaseModel
	Key       string `gorm:"type:varchar(250);uniqueIndex:uq_notices_key;not null"`
	GroupID   string `gorm:"type:varchar(50);index:idx_notice_group"`
	ProfileID string `gorm:"type:varchar(50)"`
	Template  string `gorm:"type:varchar(100)"`
}

func (m *Notice) TableName() string { return "notices" }

// Motion represents a group voting/decision motion.
type Motion struct {
	data.BaseModel
	GroupID     string `gorm:"type:varchar(50);index:idx_mot_group;not null"`
	MotionType  int32
	Agenda      string `gorm:"type:text"`
	Threshold   int32  // minimum votes needed
	ExpiryDate  *time.Time
	Description string `gorm:"type:text"`
	State       int32
	Properties  data.JSONMap
}

func (m *Motion) TableName() string { return "motions" }
func (m *Motion) SetVersion(v uint) { m.Version = v }

// MotionVote represents a member's vote on a motion.
type MotionVote struct {
	data.BaseModel
	MotionID     string `gorm:"type:varchar(50);index:idx_mv_motion;not null"`
	MembershipID string `gorm:"type:varchar(50);index:idx_mv_member;not null"`
	Choice       int32
	Properties   data.JSONMap
}

func (m *MotionVote) TableName() string { return "motion_votes" }

// Infraction represents a rule violation by a member.
type Infraction struct {
	data.BaseModel
	OwnerID        string `gorm:"type:varchar(50);index:idx_inf_owner"`
	OwnerType      string `gorm:"type:varchar(50)"`
	GroupID        string `gorm:"type:varchar(50);index:idx_inf_group"`
	InfractionType int32  `gorm:"column:infraction_type"`
	Amount         int64  // minor units
	Currency       string `gorm:"type:varchar(3)"`
	Message        string `gorm:"type:text"`
	Canceled       bool
	State          int32
	Properties     data.JSONMap
}

func (m *Infraction) TableName() string { return "infractions" }
func (m *Infraction) SetVersion(v uint) { m.Version = v }

// GroupWarning represents a warning issued to a group.
type GroupWarning struct {
	data.BaseModel
	GroupID     string `gorm:"type:varchar(50);index:idx_gw_group;not null"`
	WarningType int32
	Message     string `gorm:"type:text"`
	State       int32
	Properties  data.JSONMap
}

func (m *GroupWarning) TableName() string { return "group_warnings" }

// MemberScore represents a member's compliance/creditworthiness score.
type MemberScore struct {
	data.BaseModel
	MembershipID string `gorm:"type:varchar(50);index:idx_ms_member;not null"`
	Score        int32
	ScoreType    int32
	Description  string `gorm:"type:text"`
	Properties   data.JSONMap
}

func (m *MemberScore) TableName() string { return "member_scores" }

// Occurrence represents a notable event in a group's lifecycle.
type Occurrence struct {
	data.BaseModel
	GroupID     string `gorm:"type:varchar(50);index:idx_occ_group"`
	OccurType   int32
	Description string `gorm:"type:text"`
	Properties  data.JSONMap
}

func (m *Occurrence) TableName() string { return "occurrences" }

// RequestLog represents an audit log of API requests.
type RequestLog struct {
	data.BaseModel
	GroupID     string `gorm:"type:varchar(50);index:idx_rl_group"`
	RequestType int32
	Details     string `gorm:"type:text"`
	State       int32
	Properties  data.JSONMap
}

func (m *RequestLog) TableName() string { return "request_logs" }
