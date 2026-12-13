package api

import "github.com/google/uuid"

// SearchConsoleLandings describes all native traffic on one site and path.
// The saved page selects the path. It supplies no attribution or metrics.
type SearchConsoleLandings struct {
	MappingRevision uuid.UUID                   `json:"mapping_revision"`
	DataSource      string                      `json:"data_source"`
	GoalID          *uuid.UUID                  `json:"goal_id"`
	Current         SearchConsoleLandingPeriod  `json:"current"`
	Previous        *SearchConsoleLandingPeriod `json:"previous"`
}

type SearchConsoleLandingPeriod struct {
	From            DateOnly `json:"from"`
	To              DateOnly `json:"to"`
	Sessions        int64    `json:"sessions"`
	OnePageSessions int64    `json:"one_page_sessions"`
	OnePageRate     *float64 `json:"one_page_rate"`
	GoalSessions    *int64   `json:"goal_sessions"`
}
