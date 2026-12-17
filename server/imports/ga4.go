package imports

import (
	"net/http"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/importables"
	"hitkeep/realtime"
	"hitkeep/server/shared"
)

func (h *handler) handleGA4Views() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		importID, ok := shared.PathUUID(w, r, "importID", "Invalid import_id")
		if !ok {
			return
		}
		job, err := h.ctx.Store.GetSiteImport(r.Context(), siteID, importID)
		if err != nil {
			writeImportLookupError(w, r, err, "GA4 history not found")
			return
		}
		if job == nil || job.Provider != importables.ProviderGA4 || job.Status != database.ImportStatusCompleted {
			http.Error(w, "GA4 history not found", http.StatusNotFound)
			return
		}
		store, err := h.ctx.AnalyticsStore(r.Context(), siteID)
		if err != nil {
			http.Error(w, "Analytics store unavailable", http.StatusServiceUnavailable)
			return
		}
		views, err := store.GA4ViewsForImport(r.Context(), job)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to read GA4 history", "error", err, "site_id", siteID, "import_id", importID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if views == nil {
			http.Error(w, "GA4 history not found", http.StatusNotFound)
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, views)
	}
}

func (h *handler) publishJobChange(job *api.ImportJob, rows int64) {
	if job.Provider != importables.ProviderGA4 || (job.Manifest != nil && job.Manifest.Overlap.Policy == database.ImportOverlapPolicySkipNativeDay) {
		h.publishImportChange(job.SiteID, rows)
		return
	}
	// GA4 history changes neither hits nor events.
	h.ctx.Realtime.Publish(realtime.Event{
		SiteID: job.SiteID,
		Kinds:  []string{realtime.KindImports},
		Counts: map[string]int{realtime.KindImports: 1},
	})
}
