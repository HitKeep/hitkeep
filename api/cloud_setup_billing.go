//go:build billing

package api

import "time"

type CloudSetupReport struct {
	Jurisdiction string             `json:"jurisdiction"`
	Source       string             `json:"source"`
	Cohorts      []CloudSetupCohort `json:"cohorts"`
}

type CloudSetupCohort struct {
	WeekStart          time.Time `json:"week_start"`
	VerifiedWorkspaces int       `json:"verified_workspaces"`
	FirstSite7d        *int      `json:"first_site_7d"`
	FirstHit7d         *int      `json:"first_hit_7d"`
}
