//go:build billing

package admin

import (
	"net/http"
	"time"

	"hitkeep/api"
	"hitkeep/server/shared"
)

// The aggregate view never loads per-site details or accepts row filters.
func (h *handler) writeCloudSetupReport(w http.ResponseWriter, r *http.Request) {
	cloud := h.ctx.CloudStatus()
	if cloud == nil {
		http.NotFound(w, r)
		return
	}
	if h.ctx.Store == nil {
		http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
		return
	}
	cohorts, err := h.ctx.Store.CloudSetupCohorts(r.Context(), time.Now().UTC())
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to load cloud setup cohorts", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	jurisdiction := shared.NormalizeCloudJurisdiction(cloud.Jurisdiction)
	if jurisdiction != "EU" && jurisdiction != "US" {
		jurisdiction = "unknown"
	}
	w.Header().Set("Cache-Control", "no-store")
	shared.WriteJSON(r.Context(), w, http.StatusOK, api.CloudSetupReport{
		Jurisdiction: jurisdiction,
		// No consented acquisition label is available on server milestones.
		Source:  "unknown",
		Cohorts: cohorts,
	})
}
