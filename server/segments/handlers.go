// Package segments manages site-shared analytics filter definitions.
package segments

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

type handler struct{ ctx *shared.Context }

func Register(mux *http.ServeMux, ctx *shared.Context) {
	h := handler{ctx}
	mux.HandleFunc("GET /api/sites/{id}/segments", ctx.Handler(shared.HandlerConfig{OAuthScope: "analytics:read", SitePerm: auth.PermSiteView, RateLimiter: ctx.ApiLimiter}, h.read))
	mux.HandleFunc("GET /api/sites/{id}/segments/{segmentID}", ctx.Handler(shared.HandlerConfig{OAuthScope: "analytics:read", SitePerm: auth.PermSiteView, RateLimiter: ctx.ApiLimiter}, h.read))
	mux.HandleFunc("POST /api/sites/{id}/segments", ctx.Handler(shared.HandlerConfig{OAuthScope: "segments:write", SitePerm: auth.PermSiteManageSegments, RateLimiter: ctx.ApiLimiter}, h.write))
	mux.HandleFunc("PUT /api/sites/{id}/segments/{segmentID}", ctx.Handler(shared.HandlerConfig{OAuthScope: "segments:write", SitePerm: auth.PermSiteManageSegments, RateLimiter: ctx.ApiLimiter}, h.write))
	mux.HandleFunc("DELETE /api/sites/{id}/segments/{segmentID}", ctx.Handler(shared.HandlerConfig{OAuthScope: "segments:write", SitePerm: auth.PermSiteManageSegments, RateLimiter: ctx.ApiLimiter}, h.write))
}

func (h handler) read(w http.ResponseWriter, r *http.Request) {
	site, ok := shared.PathUUID(w, r, "id", "Invalid site ID")
	if !ok {
		return
	}
	var result any
	var err error
	if r.PathValue("segmentID") == "" {
		result, err = h.ctx.Store.SavedSegments(r.Context(), site)
	} else {
		id, ok := shared.PathUUID(w, r, "segmentID", "Invalid segment ID")
		if !ok {
			return
		}
		result, err = h.ctx.Store.SavedSegment(r.Context(), site, id)
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	shared.WriteJSON(r.Context(), w, http.StatusOK, result)
}

func (h handler) write(w http.ResponseWriter, r *http.Request) {
	site, ok := shared.PathUUID(w, r, "id", "Invalid site ID")
	if !ok {
		return
	}
	var id uuid.UUID
	var revision int64
	var definition api.SegmentDefinition
	if r.Method != http.MethodPost {
		id, ok = shared.PathUUID(w, r, "segmentID", "Invalid segment ID")
		if !ok {
			return
		}
	}
	body := http.MaxBytesReader(w, r.Body, 64<<10)
	switch r.Method {
	case http.MethodPost:
		if err := json.UnmarshalReadStrict(body, &definition); err != nil {
			writeError(w, r, database.ErrSegmentInvalid)
			return
		}
	case http.MethodPut:
		var input struct {
			api.SegmentDefinition
			Revision int64 `json:"revision"`
		}
		if err := json.UnmarshalReadStrict(body, &input); err != nil || input.Revision < 1 {
			writeError(w, r, database.ErrSegmentInvalid)
			return
		}
		definition, revision = input.SegmentDefinition, input.Revision
	case http.MethodDelete:
		value, err := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
		if err != nil || value < 1 {
			writeError(w, r, database.ErrSegmentInvalid)
			return
		}
		revision = value
	}
	team, err := h.ctx.Store.GetSiteTenantID(r.Context(), site)
	if err != nil {
		writeError(w, r, err)
		return
	}
	action := map[string]string{"POST": "created", "PUT": "updated", "DELETE": "deleted"}[r.Method]
	audit, err := h.ctx.BuildAuditEntryParams(r.Context(), r, shared.AuditEvent{TeamID: team, Action: "site.segment_" + action, TargetType: "saved_segment", Outcome: "success"})
	if err != nil {
		writeError(w, r, err)
		return
	}
	if r.Method == http.MethodDelete {
		if err := h.ctx.Store.DeleteSegment(r.Context(), site, id, revision, &audit); err != nil {
			writeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	result, err := h.ctx.Store.SaveSegment(r.Context(), site, id, revision, definition, &audit)
	if err != nil {
		writeError(w, r, err)
		return
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
	}
	shared.WriteJSON(r.Context(), w, status, result)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var code string
	var status int
	switch {
	case errors.Is(err, database.ErrSegmentInvalid):
		code, status = "invalid", 400
	case errors.Is(err, database.ErrSegmentStale):
		code, status = "stale", 409
	case errors.Is(err, database.ErrSegmentDuplicate):
		code, status = "duplicate", 409
	case errors.Is(err, database.ErrSegmentQuota):
		code, status = "quota", 409
	case errors.Is(err, sql.ErrNoRows):
		code, status = "missing", 404
	default:
		shared.LoggerFromContext(r.Context()).Error("Saved segment operation failed", "error", err)
		code, status = "unavailable", 500
	}
	shared.WriteJSON(r.Context(), w, status, map[string]string{"error": code})
}
