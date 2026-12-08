package api

import (
	"time"

	"github.com/google/uuid"
)

type SegmentDefinition struct {
	Name    string   `json:"name"`
	Filters []Filter `json:"filters"`
}

type SavedSegment struct {
	SegmentDefinition
	ID        uuid.UUID `json:"id"`
	SiteID    uuid.UUID `json:"site_id"`
	Revision  int64     `json:"revision"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
