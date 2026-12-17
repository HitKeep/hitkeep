package user

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/database"
	"hitkeep/dataforseo"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

const dataForSEOMarketsPattern = "POST /api/user/teams/{id}/integrations/dataforseo/markets"

func (h *handler) registerDataForSEO(mux *http.ServeMux, transport http.RoundTripper) {
	mux.HandleFunc("GET /api/sites/{id}/dataforseo/citations", h.ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    auth.PermSiteView,
		RateLimiter: h.ctx.ApiLimiter,
	}, h.readDataForSEOCitations))
	mux.HandleFunc("GET /api/sites/{id}/dataforseo/prompts", h.ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    auth.PermSiteView,
		RateLimiter: h.ctx.ApiLimiter,
	}, h.readDataForSEOPrompts))
	mux.HandleFunc("GET /api/sites/{id}/dataforseo/keyword-volume", h.ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    auth.PermSiteView,
		RateLimiter: h.ctx.ApiLimiter,
	}, h.readDataForSEOKeywordVolumes))

	config := shared.HandlerConfig{TeamCap: auth.CapTeamManageIntegrations, HumanOnly: true, RateLimiter: h.ctx.ApiLimiter}
	handle := h.handleDataForSEO(transport)
	mux.HandleFunc("GET /api/user/teams/{id}/integrations/dataforseo/status", h.ctx.Handler(config, handle))
	config.RateLimiter = h.ctx.AuthLimiter
	mux.HandleFunc("POST /api/user/teams/{id}/integrations/dataforseo/test", h.ctx.Handler(config, handle))
	mux.HandleFunc(dataForSEOMarketsPattern, h.ctx.Handler(config, handle))
	mux.HandleFunc(dataForSEOCitationsPattern, h.ctx.Handler(config, handle))
	mux.HandleFunc(dataForSEOPromptsPattern, h.ctx.Handler(config, handle))
	mux.HandleFunc(dataForSEOKeywordVolumePattern, h.ctx.Handler(config, handle))
	mux.HandleFunc("PUT /api/user/teams/{id}/integrations/dataforseo", h.ctx.Handler(config, handle))
	mux.HandleFunc("DELETE /api/user/teams/{id}/integrations/dataforseo", h.ctx.Handler(config, handle))
}

type dataForSEOStatus struct {
	TeamID        uuid.UUID  `json:"team_id"`
	Revision      uuid.UUID  `json:"revision"`
	Available     bool       `json:"available"`
	Connected     bool       `json:"connected"`
	LastCheckedAt *time.Time `json:"last_checked_at"`
}

func dataForSEOConnectionStatus(teamID uuid.UUID, key string, conn database.DataForSEOConnection) dataForSEOStatus {
	status := dataForSEOStatus{
		TeamID: teamID, Revision: conn.Revision, LastCheckedAt: conn.LastCheckedAt,
		Available: key != "", Connected: conn.EncryptedCredentials != "",
	}
	if status.Available && status.Connected {
		_, err := dataforseo.OpenCredentials(key, teamID, conn.Revision, conn.EncryptedCredentials)
		status.Available = err == nil
	}
	return status
}

var (
	errDataForSEORequest    = errors.New("invalid DataForSEO request")
	errDataForSEOEncryption = errors.New("DataForSEO encryption unavailable")
	errDataForSEONode       = errors.New("DataForSEO store unavailable")
)

func (h *handler) handleDataForSEO(transport http.RoundTripper) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx := r.Context()
		if h.ctx.Store == nil || h.ctx.Config == nil || (h.ctx.Cluster != nil && !h.ctx.Cluster.IsLeader()) {
			writeDataForSEOError(ctx, w, errDataForSEONode)
			return
		}
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Hitkeep-Agent") != "" || r.Header.Get("X-Hitkeep-Embed-Parent") != "" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		teamID, ok := shared.PathUUID(w, r, "id", "Invalid team ID")
		if !ok {
			return
		}
		switch r.Pattern {
		case dataForSEOCitationsPattern:
			h.dataForSEOCitations(w, r, teamID, transport)
			return
		case dataForSEOPromptsPattern:
			h.dataForSEOPrompts(w, r, teamID, transport)
			return
		case dataForSEOKeywordVolumePattern:
			h.dataForSEOKeywordVolume(w, r, teamID, transport)
			return
		}
		// Read the bounded body before checking the active team and revision.
		// A slow upload must not carry stale authority into a provider call.
		var pair dataforseo.Credentials
		var revision uuid.UUID
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodDelete:
			var err error
			pair, revision, err = readDataForSEORequest(w, r)
			if err != nil {
				writeDataForSEOError(ctx, w, err)
				return
			}
		case http.MethodGet, http.MethodHead:
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		actorID := shared.GetUserIDFromContext(r)
		conn, err := h.ctx.Store.GetDataForSEOConnection(ctx, teamID, actorID)
		if err != nil {
			writeDataForSEOError(ctx, w, err)
			return
		}
		key := h.ctx.Config.PersistentJWTSecret()
		if r.Pattern == dataForSEOMarketsPattern {
			if revision != conn.Revision || conn.EncryptedCredentials == "" {
				writeDataForSEOError(ctx, w, database.ErrDataForSEOStale)
				return
			}
			saved, err := dataforseo.OpenCredentials(key, teamID, revision, conn.EncryptedCredentials)
			if err != nil {
				writeDataForSEOError(ctx, w, errDataForSEOEncryption)
				return
			}
			markets, lookupErr := saved.Markets(ctx, transport)
			if err := h.confirmDataForSEOLookup(ctx, teamID, actorID, conn); err != nil {
				writeDataForSEOError(ctx, w, err)
				return
			}
			if lookupErr != nil {
				writeDataForSEOError(ctx, w, lookupErr)
				return
			}
			shared.WriteJSON(ctx, w, http.StatusOK, map[string]any{"team_id": teamID, "revision": revision, "markets": markets})
			return
		}

		// Disconnect only clears an existing pair. The store rechecks the
		// snapshot and authority without needing to open the ciphertext.
		if r.Method != http.MethodDelete {
			status := dataForSEOConnectionStatus(teamID, key, conn)
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				shared.WriteJSON(ctx, w, http.StatusOK, status)
				return
			}
			if !status.Available {
				writeDataForSEOError(ctx, w, errDataForSEOEncryption)
				return
			}
		}

		if revision != conn.Revision {
			writeDataForSEOError(ctx, w, database.ErrDataForSEOStale)
			return
		}
		next := database.DataForSEOConnection{Revision: uuid.New()}
		if r.Method != http.MethodDelete {
			lookupErr := pair.Check(ctx, transport)
			// A failed save, like a test, will not reach the store's write check.
			// A stale team or revision takes precedence over a provider error.
			if lookupErr != nil || r.Method == http.MethodPost {
				if err := h.confirmDataForSEOLookup(ctx, teamID, actorID, conn); err != nil {
					writeDataForSEOError(ctx, w, err)
					return
				}
			} else if h.ctx.Cluster != nil && !h.ctx.Cluster.IsLeader() {
				writeDataForSEOError(ctx, w, errDataForSEONode)
				return
			}
			if lookupErr != nil {
				writeDataForSEOError(ctx, w, lookupErr)
				return
			}
			checked := time.Now().UTC().Truncate(time.Microsecond)
			if r.Method == http.MethodPost {
				shared.WriteJSON(ctx, w, http.StatusOK, map[string]any{"team_id": teamID, "revision": revision, "checked_at": checked})
				return
			}
			next.LastCheckedAt = &checked
			next.EncryptedCredentials, err = pair.Seal(key, teamID, next.Revision)
			if err != nil {
				writeDataForSEOError(ctx, w, errDataForSEOEncryption)
				return
			}
		}
		if err := h.ctx.Store.UpdateDataForSEOConnection(ctx, teamID, actorID, conn, next); err != nil {
			writeDataForSEOError(ctx, w, err)
			return
		}
		shared.WriteJSON(ctx, w, http.StatusOK, dataForSEOConnectionStatus(teamID, key, next))
	}
}

// Read-only lookups need the same post-lookup authority and revision
// checks that the store performs transactionally for saves.
func (h *handler) confirmDataForSEOLookup(ctx context.Context, teamID, actorID uuid.UUID, previous database.DataForSEOConnection) error {
	if h.ctx.Cluster != nil && !h.ctx.Cluster.IsLeader() {
		return errDataForSEONode
	}
	conn, err := h.ctx.Store.GetDataForSEOConnection(ctx, teamID, actorID)
	if err != nil {
		return err
	}
	if !conn.Matches(previous) {
		return database.ErrDataForSEOStale
	}
	return nil
}

func readDataForSEORequest(w http.ResponseWriter, r *http.Request) (dataforseo.Credentials, uuid.UUID, error) {
	if r.Method == http.MethodDelete {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) != 1 || len(query["revision"]) != 1 || r.ContentLength != 0 {
			return dataforseo.Credentials{}, uuid.Nil, errDataForSEORequest
		}
		revision, err := uuid.Parse(query.Get("revision"))
		if err != nil || revision == uuid.Nil {
			return dataforseo.Credentials{}, uuid.Nil, errDataForSEORequest
		}
		return dataforseo.Credentials{}, revision, nil
	}

	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || r.URL.RawQuery != "" {
		return dataforseo.Credentials{}, uuid.Nil, errDataForSEORequest
	}
	body := http.MaxBytesReader(w, r.Body, 8<<10)
	if r.Pattern == dataForSEOMarketsPattern {
		var input struct {
			Revision uuid.UUID `json:"revision"`
		}
		if json.UnmarshalReadStrict(body, &input) != nil || input.Revision == uuid.Nil {
			return dataforseo.Credentials{}, uuid.Nil, errDataForSEORequest
		}
		return dataforseo.Credentials{}, input.Revision, nil
	}
	var input struct {
		Login    string    `json:"login"`
		Password string    `json:"password"`
		Revision uuid.UUID `json:"revision"`
	}
	if json.UnmarshalReadStrict(body, &input) != nil || input.Revision == uuid.Nil {
		return dataforseo.Credentials{}, uuid.Nil, errDataForSEORequest
	}
	pair, err := dataforseo.NewCredentials(input.Login, input.Password)
	if err != nil {
		return dataforseo.Credentials{}, uuid.Nil, errDataForSEORequest
	}
	return pair, input.Revision, nil
}

func writeDataForSEOError(ctx context.Context, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, database.ErrTenantMembershipRequired), errors.Is(err, database.ErrAccountDeletionBlocked):
		http.Error(w, "Forbidden", http.StatusForbidden)
	case errors.Is(err, errDataForSEORequest):
		writeTeamActionError(ctx, w, http.StatusBadRequest, "invalid_request", "Invalid DataForSEO request")
	case errors.Is(err, database.ErrDataForSEODuplicate):
		writeTeamActionError(ctx, w, http.StatusConflict, "duplicate_request", "DataForSEO lookup already requested")
	case errors.Is(err, database.ErrDataForSEOStale):
		writeTeamActionError(ctx, w, http.StatusConflict, "stale_revision", "Reload the connection status")
	case errors.Is(err, errDataForSEOEncryption):
		writeTeamActionError(ctx, w, http.StatusServiceUnavailable, "encryption_unavailable", "Credential encryption unavailable")
	case errors.Is(err, dataforseo.ErrRejected):
		writeTeamActionError(ctx, w, http.StatusUnprocessableEntity, "credentials_rejected", "DataForSEO rejected the credentials")
	case errors.Is(err, dataforseo.ErrUnavailable):
		writeTeamActionError(ctx, w, http.StatusBadGateway, "provider_unavailable", "Could not validate the DataForSEO connection")
	default:
		writeTeamActionError(ctx, w, http.StatusServiceUnavailable, "service_unavailable", "Connection service unavailable")
	}
}
