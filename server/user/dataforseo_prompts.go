package user

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"hitkeep/database"
	"hitkeep/dataforseo"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

const (
	dataForSEOPromptsPattern       = "POST /api/user/teams/{id}/integrations/dataforseo/prompts"
	dataForSEOKeywordVolumePattern = "POST /api/user/teams/{id}/integrations/dataforseo/keyword-volume"
)

type promptsRequest struct {
	Revision    uuid.UUID `json:"revision"`
	SiteID      uuid.UUID `json:"site_id"`
	RequestID   uuid.UUID `json:"request_id"`
	ConfirmPaid bool      `json:"confirm_paid"`
	Limit       int       `json:"limit"`
	dataforseo.CitationTarget
}

func (h *handler) dataForSEOPrompts(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, transport http.RoundTripper) {
	ctx := r.Context()
	var in promptsRequest
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || r.URL.RawQuery != "" ||
		json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 8<<10), &in) != nil ||
		!in.ConfirmPaid || in.Revision == uuid.Nil || in.SiteID == uuid.Nil || in.RequestID == uuid.Nil || !in.Valid() {
		writeDataForSEOError(ctx, w, errDataForSEORequest)
		return
	}
	if in.Limit == 0 {
		in.Limit = 10
	}
	if in.Limit < 1 || in.Limit > dataforseo.MaxPromptLimit {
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
	reservation, err := store.ReserveDataForSEOPrompts(ctx, scope, in.RequestID)
	if err != nil {
		writeDataForSEOError(ctx, w, err)
		return
	}
	result, lookupErr := pair.CitedPrompts(ctx, transport, in.CitationTarget, in.Limit)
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
	if err := store.SaveDataForSEOCitedPrompts(ctx, reservation, result.Prompts); err != nil {
		writeDataForSEOError(ctx, w, err)
		return
	}
	shared.WriteJSON(ctx, w, http.StatusOK, map[string]any{
		"team_id": teamID, "revision": conn.Revision, "site_id": in.SiteID, "domain": in.Domain,
		"location_code": in.LocationCode, "language_code": in.LanguageCode, "platform": in.Platform,
		"total_count": result.TotalCount, "prompts": result.Prompts, "cost_usd": result.CostUSD,
	})
}

type keywordVolumeRequest struct {
	Revision     uuid.UUID `json:"revision"`
	SiteID       uuid.UUID `json:"site_id"`
	RequestID    uuid.UUID `json:"request_id"`
	Domain       string    `json:"domain"`
	LocationCode int       `json:"location_code"`
	LanguageCode string    `json:"language_code"`
	Keywords     []string  `json:"keywords"`
	ConfirmPaid  bool      `json:"confirm_paid"`
}

func (h *handler) dataForSEOKeywordVolume(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, transport http.RoundTripper) {
	ctx := r.Context()
	var in keywordVolumeRequest
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || r.URL.RawQuery != "" ||
		json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 32<<10), &in) != nil ||
		!in.ConfirmPaid || in.Revision == uuid.Nil || in.SiteID == uuid.Nil || in.RequestID == uuid.Nil || in.Domain == "" {
		writeDataForSEOError(ctx, w, errDataForSEORequest)
		return
	}
	target := dataforseo.KeywordVolumeTarget{
		LocationCode: in.LocationCode,
		LanguageCode: in.LanguageCode,
		Keywords:     in.Keywords,
	}
	if !target.Valid() {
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
		TeamID: teamID, ActorID: actor, SiteID: in.SiteID,
		CitationTarget: dataforseo.CitationTarget{Domain: in.Domain, LocationCode: in.LocationCode, LanguageCode: in.LanguageCode},
		Connection:     conn,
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
	reservation, err := store.ReserveDataForSEOKeywordVolume(ctx, scope, in.RequestID)
	if err != nil {
		writeDataForSEOError(ctx, w, err)
		return
	}
	result, lookupErr := pair.KeywordVolumes(ctx, transport, target)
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
	if err := store.SaveDataForSEOKeywordVolumes(ctx, reservation, in.LocationCode, in.LanguageCode, result.Items); err != nil {
		writeDataForSEOError(ctx, w, err)
		return
	}
	shared.WriteJSON(ctx, w, http.StatusOK, map[string]any{
		"team_id": teamID, "revision": conn.Revision, "site_id": in.SiteID, "domain": in.Domain,
		"location_code": in.LocationCode, "language_code": in.LanguageCode,
		"items": result.Items, "cost_usd": result.CostUSD,
	})
}

func (h *handler) readDataForSEOPrompts(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	siteID, ok := shared.PathUUID(w, r, "id", "Invalid site ID")
	if !ok {
		return
	}
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeDataForSEOError(r.Context(), w, errDataForSEORequest)
		return
	}
	var platform string
	var limit int
	for key, values := range params {
		if len(values) != 1 || values[0] == "" {
			writeDataForSEOError(r.Context(), w, errDataForSEORequest)
			return
		}
		switch key {
		case "platform":
			platform = values[0]
		case "limit":
			n, err := strconv.ParseUint(values[0], 10, 31)
			if err != nil || n == 0 {
				writeDataForSEOError(r.Context(), w, errDataForSEORequest)
				return
			}
			limit = int(n)
		default:
			writeDataForSEOError(r.Context(), w, errDataForSEORequest)
			return
		}
	}
	report, err := h.ctx.Store.GetDataForSEOCitedPrompts(r.Context(), database.DataForSEOPromptsQuery{
		SiteID: siteID, Platform: platform, Limit: limit,
	})
	if errors.Is(err, database.ErrInvalidDataForSEOCitationQuery) {
		writeDataForSEOError(r.Context(), w, errDataForSEORequest)
		return
	}
	if err != nil {
		writeDataForSEOError(r.Context(), w, errDataForSEONode)
		return
	}
	h.ctx.RecheckSiteView(func(w http.ResponseWriter, r *http.Request) {
		shared.WriteJSON(r.Context(), w, http.StatusOK, report)
	})(w, r)
}

func (h *handler) readDataForSEOKeywordVolumes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	siteID, ok := shared.PathUUID(w, r, "id", "Invalid site ID")
	if !ok {
		return
	}
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeDataForSEOError(r.Context(), w, errDataForSEORequest)
		return
	}
	var locationCode, limit int
	var languageCode string
	for key, values := range params {
		if len(values) != 1 || values[0] == "" {
			writeDataForSEOError(r.Context(), w, errDataForSEORequest)
			return
		}
		switch key {
		case "language_code":
			languageCode = values[0]
		case "location_code", "limit":
			n, err := strconv.ParseUint(values[0], 10, 31)
			if err != nil || n == 0 {
				writeDataForSEOError(r.Context(), w, errDataForSEORequest)
				return
			}
			if key == "limit" {
				limit = int(n)
			} else {
				locationCode = int(n)
			}
		default:
			writeDataForSEOError(r.Context(), w, errDataForSEORequest)
			return
		}
	}
	report, err := h.ctx.Store.GetDataForSEOKeywordVolumes(r.Context(), database.DataForSEOKeywordVolumeQuery{
		SiteID: siteID, LocationCode: locationCode, LanguageCode: languageCode, Limit: limit,
	})
	if errors.Is(err, database.ErrInvalidDataForSEOCitationQuery) {
		writeDataForSEOError(r.Context(), w, errDataForSEORequest)
		return
	}
	if err != nil {
		writeDataForSEOError(r.Context(), w, errDataForSEONode)
		return
	}
	h.ctx.RecheckSiteView(func(w http.ResponseWriter, r *http.Request) {
		shared.WriteJSON(r.Context(), w, http.StatusOK, report)
	})(w, r)
}
