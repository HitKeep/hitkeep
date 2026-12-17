package sites

import (
	"context"
	"net/http"

	"hitkeep/database"

	"hitkeep/server/shared"
)

func (h *handler) handleGetSiteRealtime() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Realtime == nil {
			http.Error(w, "Service not available", http.StatusServiceUnavailable)
			return
		}

		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}

		if database.HasSSORestrictions(r.Context()) {
			_, teamID, err := h.ctx.Store.GetLiveSite(r.Context(), siteID)
			if err != nil {
				http.Error(w, "Access denied", http.StatusForbidden)
				return
			}
			if deadline, ok := database.TeamSSODeadline(r.Context(), teamID); ok {
				ctx, cancel := context.WithDeadline(r.Context(), deadline)
				defer cancel()
				r = r.WithContext(ctx)
			}
		}
		shared.ServeRealtimeStream(w, r, h.ctx.Realtime, siteID)
	}
}
