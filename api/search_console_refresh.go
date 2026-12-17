package api

import (
	"time"

	"github.com/google/uuid"
)

// SearchConsoleV2RefreshRequest starts one explicit window or continues the
// exact pending generation returned by a previous refresh or status read.
type SearchConsoleV2RefreshRequest struct {
	Scope             string     `json:"scope"`
	MappingRevision   uuid.UUID  `json:"mapping_revision"`
	StartDate         *DateOnly  `json:"start_date,omitempty"`
	EndDate           *DateOnly  `json:"end_date,omitempty"`
	Generation        *uuid.UUID `json:"generation,omitempty"`
	ReplaceGeneration *uuid.UUID `json:"replace_generation,omitempty"`
}

// SearchConsoleV2RefreshStatus describes staged work. Published report
// coverage is independent of whether another refresh is pending.
type SearchConsoleV2RefreshStatus struct {
	SiteID          uuid.UUID  `json:"site_id"`
	PropertyURI     string     `json:"property_uri"`
	MappingRevision uuid.UUID  `json:"mapping_revision"`
	Scope           string     `json:"scope"`
	MinDate         *DateOnly  `json:"min_date,omitempty"`
	MaxDate         DateOnly   `json:"max_date"`
	State           string     `json:"state"`
	Generation      uuid.UUID  `json:"generation,omitzero"`
	StartDate       *DateOnly  `json:"start_date,omitempty"`
	EndDate         *DateOnly  `json:"end_date,omitempty"`
	Scheduled       bool       `json:"scheduled,omitempty"`
	CompletedCells  int        `json:"completed_cells"`
	TotalCells      int        `json:"total_cells"`
	ErrorCategory   string     `json:"error_category,omitempty"`
	NextRetryAt     *time.Time `json:"next_retry_at,omitempty"`
}
