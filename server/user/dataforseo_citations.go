package user

import (
	"mime"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"hitkeep/database"
	"hitkeep/dataforseo"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

const dataForSEOCitationsPattern = "POST /api/user/teams/{id}/integrations/dataforseo/citations"

type citationRequest struct {
	Revision    uuid.UUID `json:"revision"`
	SiteID      uuid.UUID `json:"site_id"`
	RequestID   uuid.UUID `json:"request_id"`
	ConfirmPaid bool      `json:"confirm_paid"`
	dataforseo.CitationTarget
}

// A human confirms one source-only lookup against the saved active-team pair.
// There is no provider URL, free-form filter, keyword or task list in this API.
func (h *handler) dataForSEOCitations(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, transport http.RoundTripper) {
	ctx := r.Context()
	var in citationRequest
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || r.URL.RawQuery != "" ||
		json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 8<<10), &in) != nil ||
		!in.ConfirmPaid || in.Revision == uuid.Nil || in.SiteID == uuid.Nil || in.RequestID == uuid.Nil || !in.Valid() {
		writeDataForSEOError(ctx, w, errDataForSEORequest)
		return
	}
	actor := shared.GetUserIDFromContext(r)
	store := h.ctx.Store
	conn, err := store.GetDataForSEOConnection(ctx, teamID, actor)
	if err != nil {
		writeDataForSEOError(ctx, w, err)
		return
	}
	if conn.Revision != in.Revision || conn.EncryptedCredentials == "" {
		writeDataForSEOError(ctx, w, database.ErrDataForSEOStale)
		return
	}
	scope := database.DataForSEOCitationScope{
		TeamID: teamID, ActorID: actor, SiteID: in.SiteID, CitationTarget: in.CitationTarget, Connection: conn,
	}
	if err := store.CheckDataForSEOCitation(ctx, scope); err != nil {
		writeDataForSEOError(ctx, w, err)
		return
	}
	pair, err := dataforseo.OpenCredentials(h.ctx.Config.PersistentJWTSecret(), teamID, in.Revision, conn.EncryptedCredentials)
	if err != nil {
		writeDataForSEOError(ctx, w, errDataForSEOEncryption)
		return
	}

	// Revalidate the exact market before incurring a charge. The free catalog
	// cannot authorize a task on its own, even if it was loaded in another tab.
	markets, lookupErr := pair.Markets(ctx, transport)
	if h.ctx.Cluster != nil && !h.ctx.Cluster.IsLeader() {
		writeDataForSEOError(ctx, w, errDataForSEONode)
		return
	}
	supported := slices.ContainsFunc(markets, func(m dataforseo.Market) bool {
		return m.LocationCode == in.LocationCode && m.LanguageCode == in.LanguageCode && slices.Contains(m.Platforms, in.Platform)
	})
	if lookupErr != nil || !supported {
		if err := store.CheckDataForSEOCitation(ctx, scope); err != nil {
			writeDataForSEOError(ctx, w, err)
			return
		}
		if lookupErr == nil {
			lookupErr = errDataForSEORequest
		}
		writeDataForSEOError(ctx, w, lookupErr)
		return
	}
	reservation, err := store.ReserveDataForSEOCitation(ctx, scope, in.RequestID)
	if err != nil {
		writeDataForSEOError(ctx, w, err)
		return
	}
	metrics, lookupErr := pair.Citations(ctx, transport, in.CitationTarget)
	if h.ctx.Cluster != nil && !h.ctx.Cluster.IsLeader() {
		writeDataForSEOError(ctx, w, errDataForSEONode)
		return
	}
	if lookupErr != nil {
		if err := store.CheckDataForSEOCitation(ctx, scope); err != nil {
			writeDataForSEOError(ctx, w, err)
			return
		}
		writeDataForSEOError(ctx, w, lookupErr)
		return
	}
	var mentions, volume *int64
	if !metrics.NoData {
		mentions, volume = &metrics.Mentions, &metrics.AISearchVolume
	}
	if err := store.SaveDataForSEOCitation(ctx, reservation, mentions, volume); err != nil {
		writeDataForSEOError(ctx, w, err)
		return
	}
	shared.WriteJSON(ctx, w, http.StatusOK, map[string]any{
		"team_id": teamID, "revision": conn.Revision, "site_id": in.SiteID, "domain": in.Domain,
		"location_code": in.LocationCode, "language_code": in.LanguageCode, "platform": in.Platform,
		"no_data": metrics.NoData, "mentions": mentions, "ai_search_volume": volume, "cost_usd": metrics.CostUSD,
	})
}
