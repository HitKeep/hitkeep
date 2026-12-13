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

func (h *handler) registerDataForSEO(mux *http.ServeMux, transport http.RoundTripper) {
	config := shared.HandlerConfig{TeamCap: auth.CapTeamManageIntegrations, HumanOnly: true, RateLimiter: h.ctx.ApiLimiter}
	handle := h.handleDataForSEO(transport)
	mux.HandleFunc("GET /api/user/teams/{id}/integrations/dataforseo/status", h.ctx.Handler(config, handle))
	config.RateLimiter = h.ctx.AuthLimiter
	mux.HandleFunc("POST /api/user/teams/{id}/integrations/dataforseo/test", h.ctx.Handler(config, handle))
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
			err = pair.Check(ctx, transport)
			if h.ctx.Cluster != nil && !h.ctx.Cluster.IsLeader() {
				writeDataForSEOError(ctx, w, errDataForSEONode)
				return
			}
			if err != nil {
				writeDataForSEOError(ctx, w, err)
				return
			}
			checked := time.Now().UTC().Truncate(time.Microsecond)
			if r.Method == http.MethodPost {
				h.finishDataForSEOTest(w, r, teamID, actorID, conn, checked)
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

// The read-only test needs the same post-lookup authority and revision
// checks that the store performs transactionally for saves.
func (h *handler) finishDataForSEOTest(w http.ResponseWriter, r *http.Request, teamID, actorID uuid.UUID, previous database.DataForSEOConnection, checked time.Time) {
	ctx := r.Context()
	conn, err := h.ctx.Store.GetDataForSEOConnection(ctx, teamID, actorID)
	if err != nil {
		writeDataForSEOError(ctx, w, err)
		return
	}
	if !conn.Matches(previous) {
		writeDataForSEOError(ctx, w, database.ErrDataForSEOStale)
		return
	}
	shared.WriteJSON(ctx, w, http.StatusOK, map[string]any{"team_id": teamID, "revision": conn.Revision, "checked_at": checked})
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

	var input struct {
		Login    string    `json:"login"`
		Password string    `json:"password"`
		Revision uuid.UUID `json:"revision"`
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || r.URL.RawQuery != "" ||
		json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 8<<10), &input) != nil || input.Revision == uuid.Nil {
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
