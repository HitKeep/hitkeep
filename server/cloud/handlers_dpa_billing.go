//go:build billing

package cloud

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"hitkeep/auth"
	"hitkeep/database"
	"hitkeep/jsonapi"
	"hitkeep/server/shared"
)

func (h *handler) registerDPA(mux *http.ServeMux) {
	if !h.ctx.Config.CloudHosted {
		return
	}
	cfg := shared.HandlerConfig{HumanOnly: true, ActiveTeamCap: auth.CapTeamManageSettings, RateLimiter: h.ctx.ApiLimiter}
	mux.HandleFunc("GET /api/cloud/dpa", h.ctx.Handler(cfg, h.dpa(h.dpaState, true)))
	mux.HandleFunc("POST /api/cloud/dpa", h.ctx.Handler(cfg, h.dpa(h.acceptDPA, false)))
	mux.HandleFunc("GET /api/cloud/dpa/pdf", h.ctx.Handler(cfg, h.dpa(h.downloadDPA, false)))
}

func (h *handler) dpa(next func(http.ResponseWriter, *http.Request, uuid.UUID, bool), allowFree bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		ctx := r.Context()
		user := shared.GetUserIDFromContext(r)
		team, err := h.ctx.Store.GetActiveTenantID(ctx, user)
		if err != nil {
			http.Error(w, "Unable to resolve team", http.StatusBadRequest)
			return
		}
		if expected := r.URL.Query().Get("team_id"); expected != "" && expected != team.String() {
			http.Error(w, "Active team changed", http.StatusConflict)
			return
		}
		role, err := h.ctx.Store.GetTenantRole(ctx, team, user)
		if err != nil || !auth.TeamRoleHasCapability(role, auth.CapTeamManageSettings) {
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}
		account, err := h.ctx.Store.GetCloudBillingAccount(ctx, team)
		if err != nil && !errors.Is(err, database.ErrCloudBillingAccountNotFound) {
			http.Error(w, "Unable to load billing state", http.StatusInternalServerError)
			return
		}
		plan, _ := effectivePlanCode(account)
		eligible := plan == database.CloudPlanPro || plan == database.CloudPlanBusiness || h.ctx.Limits().TeamBypassesCloudLimits(ctx, team)
		if !eligible && !allowFree {
			shared.WriteJSON(ctx, w, http.StatusForbidden, map[string]string{"error": "paid_plan_required", "message": "Data Processing Agreement is available on paid plans."})
			return
		}
		next(w, r, uuid.UUID(team), eligible)
	}
}

func (h *handler) configuredDPA() (*dpaTemplate, error) {
	return loadDPATemplate(h.ctx.Config.CloudDPAFile, h.ctx.Config.CloudRegion, shared.NormalizeCloudJurisdiction(h.ctx.Config.CloudJurisdiction))
}

func (h *handler) dpaState(w http.ResponseWriter, r *http.Request, team uuid.UUID, eligible bool) {
	state := map[string]any{"eligible": eligible, "required_plan": "pro", "current_version": "", "revision": "", "agreement": nil}
	if eligible {
		a, err := h.ctx.Store.GetDPAAgreement(r.Context(), team)
		if err != nil {
			http.Error(w, "Unable to load agreement", http.StatusInternalServerError)
			return
		}
		state["agreement"] = a
		if template, err := h.configuredDPA(); err == nil {
			state["current_version"] = template.Version
			state["revision"] = template.revision
			state["terms"] = template.Terms
		}
	}
	shared.WriteJSON(r.Context(), w, http.StatusOK, state)
}

func (h *handler) acceptDPA(w http.ResponseWriter, r *http.Request, team uuid.UUID, _ bool) {
	var req struct {
		database.DPAController
		Accepted bool   `json:"accepted"`
		Version  string `json:"version"`
		Revision string `json:"revision"`
	}
	if err := jsonapi.UnmarshalRead(http.MaxBytesReader(w, r.Body, 8192), &req); err != nil || !req.Accepted || (req.Language != "de" && req.Language != "en") {
		http.Error(w, "Invalid agreement", http.StatusBadRequest)
		return
	}
	for _, v := range []*string{&req.CompanyName, &req.Street, &req.PostalCode, &req.City, &req.Country, &req.ContactName} {
		*v = strings.TrimSpace(*v)
		if *v == "" || utf8.RuneCountInString(*v) > 160 || strings.ContainsFunc(*v, func(r rune) bool { return !unicode.IsPrint(r) }) {
			http.Error(w, "Invalid controller details", http.StatusBadRequest)
			return
		}
	}
	template, err := h.configuredDPA()
	if err != nil {
		http.Error(w, "Agreement configuration unavailable", http.StatusServiceUnavailable)
		return
	}
	if req.Version != template.Version || req.Revision != template.revision {
		http.Error(w, "Agreement terms changed", http.StatusConflict)
		return
	}
	user, err := h.ctx.Store.GetUserByID(r.Context(), shared.GetUserIDFromContext(r))
	if err != nil || user == nil {
		http.Error(w, "Unable to load accepting account", http.StatusInternalServerError)
		return
	}
	a := database.DPAAgreement{DPAController: req.DPAController, ID: uuid.New(), TenantID: team, Version: template.Version, Region: template.Region,
		AcceptedByUserID: uuid.UUID(user.ID), AcceptedByName: cmp.Or(strings.TrimSpace(user.GivenName+" "+user.LastName), user.Email), ContactEmail: user.Email, AcceptedAt: h.now().UTC().Truncate(time.Microsecond)}
	document, err := renderDPA(a, template)
	if errors.Is(err, errDPACharacter) {
		http.Error(w, "Unsupported character in agreement details", http.StatusUnprocessableEntity)
		return
	}
	if err == nil {
		err = h.ctx.Store.SaveDPAAgreement(r.Context(), a, document)
	}
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Unable to issue DPA", "error", err)
		http.Error(w, "Unable to issue agreement", http.StatusInternalServerError)
		return
	}
	shared.WriteJSON(r.Context(), w, http.StatusOK, a)
}

func (h *handler) downloadDPA(w http.ResponseWriter, r *http.Request, team uuid.UUID, _ bool) {
	file, lang, accepted, err := h.ctx.Store.DPAFile(r.Context(), team, r.URL.Query().Get("id"))
	if err != nil {
		http.Error(w, "Unable to load document", http.StatusInternalServerError)
		return
	}
	if len(file) == 0 {
		http.NotFound(w, r)
		return
	}
	name := "dpa"
	if lang == "de" {
		name = "av-vertrag"
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="hitkeep-%s-%s.pdf"`, name, accepted.UTC().Format(time.DateOnly)))
	w.Header().Set("Content-Type", "application/pdf")
	_, _ = w.Write(file)
}
