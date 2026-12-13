package user

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
	"hitkeep/worker"
)

func (h *handler) handleSearchConsoleV2Refresh() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		siteID, teamID, ok := h.resolveGoogleSearchConsoleSiteScope(w, r, userID)
		if !ok {
			return
		}
		if h.ctx.TenantStores == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}
		mapping, err := h.ctx.Store.GetGoogleSearchConsoleSiteMappingForTeam(r.Context(), siteID, teamID)
		if err != nil {
			writeSearchConsoleV2Error(w, r, err)
			return
		}
		if mapping == nil {
			writeTeamActionError(r.Context(), w, http.StatusPreconditionFailed, "not_mapped", "Google Search Console property is not mapped")
			return
		}

		syncer := worker.NewSearchConsoleSyncWorker(h.ctx.TenantStores, h.googleSearchConsoleClient())
		var status api.SearchConsoleV2RefreshStatus
		if r.Method == http.MethodPost {
			status, err = h.advanceSearchConsoleV2(w, r, syncer, *mapping, userID)
		} else {
			scopes := r.URL.Query()["scope"]
			if len(scopes) != 1 {
				writeSearchConsoleV2Error(w, r, worker.ErrSearchConsoleV2Request)
				return
			}
			status, err = syncer.SearchConsoleV2Status(r.Context(), *mapping, scopes[0])
		}
		if err != nil {
			writeSearchConsoleV2Error(w, r, err)
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, status)
	}
}

func (h *handler) advanceSearchConsoleV2(w http.ResponseWriter, r *http.Request, syncer *worker.SearchConsoleSyncWorker, mapping database.GoogleSearchConsoleSiteMapping, userID uuid.UUID) (api.SearchConsoleV2RefreshStatus, error) {
	var req api.SearchConsoleV2RefreshRequest
	if err := json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 4<<10), &req); err != nil {
		return api.SearchConsoleV2RefreshStatus{}, worker.ErrSearchConsoleV2Request
	}
	audit, err := h.googleSearchConsoleSiteAuditParams(r, mapping.TeamID, mapping.SiteID, userID, "google_search_console.sync_v2_requested", "success", "")
	if err != nil {
		return api.SearchConsoleV2RefreshStatus{}, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), worker.SearchConsoleV2RefreshTimeout)
	defer cancel()
	return syncer.AdvanceSearchConsoleV2(ctx, mapping, req, audit)
}

func writeSearchConsoleV2Error(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, worker.ErrSearchConsoleV2Request):
		writeTeamActionError(r.Context(), w, http.StatusBadRequest, "invalid_request", "Invalid Search Console refresh request")
	case errors.Is(err, worker.ErrSearchConsoleSyncInProgress):
		writeTeamActionError(r.Context(), w, http.StatusConflict, "sync_in_progress", "Search Console sync already running")
	case errors.Is(err, worker.ErrSearchConsoleV2Pending):
		writeTeamActionError(r.Context(), w, http.StatusConflict, "generation_required", "Continue the pending Search Console refresh")
	case errors.Is(err, database.ErrGoogleSearchConsoleMappingChanged):
		writeTeamActionError(r.Context(), w, http.StatusPreconditionFailed, "mapping_changed", "Search Console mapping or connection changed")
	case errors.Is(err, database.ErrSearchConsoleV2Stale):
		writeTeamActionError(r.Context(), w, http.StatusPreconditionFailed, "stale_generation", "Search Console refresh is no longer available")
	default:
		shared.LoggerFromContext(r.Context()).Error("Could not process Search Console refresh")
		http.Error(w, "Could not process Search Console refresh", http.StatusInternalServerError)
	}
}
