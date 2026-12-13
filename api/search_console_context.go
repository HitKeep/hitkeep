package api

import "github.com/google/uuid"

// SearchConsoleContext aligns site-wide HitKeep activity to Pacific dates.
// The mapping identifies the accompanying report, never a traffic filter.
type SearchConsoleContext struct {
	MappingRevision uuid.UUID                   `json:"mapping_revision"`
	From            DateOnly                    `json:"from"`
	To              DateOnly                    `json:"to"`
	Series          []SearchConsoleContextPoint `json:"series"`
}

type SearchConsoleContextPoint struct {
	Date        DateOnly `json:"date"`
	Sessions    *int64   `json:"sessions"`
	AIReferrals *int64   `json:"ai_referrals"`
	AIRequests  *int64   `json:"ai_requests"`
}
