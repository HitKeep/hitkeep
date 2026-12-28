package sites

import (
	"errors"
	"net/http"
	"time"

	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

func (h *handler) earlyWarning(w http.ResponseWriter, r *http.Request) {
	id, ok := shared.PathUUID(w, r, "id", "Invalid site ID")
	if !ok {
		return
	}
	store, err := h.ctx.AnalyticsStore(r.Context(), id)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	result, err := store.TrafficWarning(r.Context(), id, time.Now(), 24, true)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	shared.WriteJSON(r.Context(), w, http.StatusOK, result)
}
func (h *handler) trafficAlerts(w http.ResponseWriter, r *http.Request) {
	site, ok := shared.PathUUID(w, r, "id", "Invalid site ID")
	if !ok {
		return
	}
	team, ok := h.siteTeamID(w, r, site)
	if !ok {
		return
	}
	ctx := r.Context()
	allowed := h.ctx.Limits().AllowsTrafficAlerts(ctx, shared.GetUserIDFromContext(r), team)
	if r.Method == http.MethodPut || r.Method == http.MethodPatch {
		if !allowed {
			http.Error(w, "Traffic alerts require Pro", http.StatusForbidden)
			return
		}
		body := http.MaxBytesReader(w, r.Body, 4096)
		var err error
		if r.Method == http.MethodPatch {
			var changes map[string]*bool
			if err := json.UnmarshalReadStrict(body, &changes); err != nil {
				http.Error(w, "Invalid alert settings", http.StatusBadRequest)
				return
			}
			err = h.ctx.Store.PatchTrafficAlertRule(ctx, site, changes)
		} else {
			var rule database.TrafficAlertRule
			if err := json.UnmarshalReadStrict(body, &rule); err != nil {
				http.Error(w, "Invalid alert settings", http.StatusBadRequest)
				return
			}
			err = h.ctx.Store.SetTrafficAlertRule(ctx, site, rule)
		}
		if errors.Is(err, database.ErrInvalidTrafficAlertPatch) {
			http.Error(w, "Invalid alert settings", http.StatusBadRequest)
			return
		}
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
	}
	rule, err := h.ctx.Store.GetTrafficAlertRule(ctx, site)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	shared.WriteJSON(ctx, w, http.StatusOK, struct {
		Allowed bool                      `json:"allowed"`
		Rule    database.TrafficAlertRule `json:"rule"`
	}{allowed, rule})
}
