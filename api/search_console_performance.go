package api

import (
	"time"

	"github.com/google/uuid"
)

// SearchConsolePerformance contains final Web results from one tenant snapshot.
// Unavailable metrics and comparisons are explicit nulls.
type SearchConsolePerformance struct {
	MappingRevision uuid.UUID                        `json:"mapping_revision"`
	DataSource      string                           `json:"data_source"`
	Scope           string                           `json:"scope"`
	From            DateOnly                         `json:"from"`
	To              DateOnly                         `json:"to"`
	Coverage        SearchConsolePerformanceCoverage `json:"coverage"`
	Overview        *SearchConsolePerformanceMetrics `json:"overview"`
	Series          []SearchConsolePerformancePoint  `json:"series"`
	Previous        *SearchConsolePerformancePeriod  `json:"previous"`
	Table           *SearchConsolePerformanceTable   `json:"table"`
}

type SearchConsolePerformanceCoverage struct {
	Dataset         string     `json:"dataset"`
	CoveredDays     int        `json:"covered_days"`
	MissingDays     int        `json:"missing_days"`
	UnsupportedDays int        `json:"unsupported_days"`
	EmptyDays       int        `json:"empty_days"`
	Truncated       bool       `json:"truncated"`
	Partial         bool       `json:"partial"`
	LastImportedAt  *time.Time `json:"last_imported_at"`
	LastPublishedAt *time.Time `json:"last_published_at"`
}

type SearchConsolePerformanceMetrics struct {
	Clicks          int64    `json:"clicks"`
	Impressions     int64    `json:"impressions"`
	CTR             *float64 `json:"ctr"`
	AveragePosition *float64 `json:"average_position"`
}

type SearchConsolePerformancePoint struct {
	Date    DateOnly                         `json:"date"`
	Status  string                           `json:"status"`
	Metrics *SearchConsolePerformanceMetrics `json:"metrics"`
}

type SearchConsolePerformancePeriod struct {
	From     DateOnly                        `json:"from"`
	To       DateOnly                        `json:"to"`
	Overview SearchConsolePerformanceMetrics `json:"overview"`
}

type SearchConsolePerformanceTable struct {
	Name     string                           `json:"name"`
	Limit    int                              `json:"limit"`
	Offset   int                              `json:"offset"`
	HasMore  bool                             `json:"has_more"`
	Coverage SearchConsolePerformanceCoverage `json:"coverage"`
	Rows     []SearchConsolePerformanceRow    `json:"rows"`
}

type SearchConsolePerformanceRow struct {
	Value string `json:"value"`
	SearchConsolePerformanceMetrics
}
