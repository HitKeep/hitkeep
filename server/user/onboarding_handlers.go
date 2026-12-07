package user

import (
	"net/http"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/server/shared"
)

func (h *handler) onboardingOptions() database.OnboardingOptions {
	if h.ctx == nil || h.ctx.Config == nil || !h.ctx.Config.AIEnabled || !h.ctx.Config.MCPEnabled || h.ctx.OAuthProvider == nil || !h.ctx.OAuthProvider.Ready() {
		return database.OnboardingOptions{}
	}
	if h.ctx.Cluster != nil && !h.ctx.Cluster.IsLeader() {
		return database.OnboardingOptions{}
	}
	audience := h.ctx.OAuthProvider.Resource("mcp")
	if audience == "" {
		return database.OnboardingOptions{}
	}
	return database.OnboardingOptions{
		IncludeConnectAgent: true,
		AgentAudience:       audience,
	}
}

func (h *handler) handleGetUserOnboarding() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		opts := h.onboardingOptions()
		var onboarding *api.UserOnboarding
		var err error
		if h.ctx.TenantStores != nil {
			onboarding, err = h.ctx.TenantStores.GetUserOnboardingWithOptions(r.Context(), userID, opts)
		} else {
			onboarding, err = h.ctx.Store.GetUserOnboardingWithOptions(r.Context(), userID, opts, nil)
		}
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load user onboarding", "error", err, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, onboarding)
	}
}

func (h *handler) handleDismissUserOnboarding() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		if err := h.ctx.Store.DismissUserOnboarding(r.Context(), userID); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to dismiss user onboarding", "error", err, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}
