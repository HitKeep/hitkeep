package user

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"hitkeep/database"
	"hitkeep/server/shared"
)

func (h *handler) readDataForSEOCitations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	siteID, ok := shared.PathUUID(w, r, "id", "Invalid site ID")
	if !ok {
		return
	}
	q, ok := parseDataForSEOCitationQuery(r.URL.RawQuery)
	if !ok {
		writeDataForSEOError(r.Context(), w, errDataForSEORequest)
		return
	}
	q.SiteID = siteID
	report, err := h.ctx.Store.GetDataForSEOCitations(r.Context(), q)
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

func parseDataForSEOCitationQuery(raw string) (database.DataForSEOCitationQuery, bool) {
	var q database.DataForSEOCitationQuery
	params, err := url.ParseQuery(raw)
	if err != nil {
		return q, false
	}
	for key, values := range params {
		if len(values) != 1 || values[0] == "" {
			return q, false
		}
		value := values[0]
		switch key {
		case "from":
			q.From, err = time.Parse(time.RFC3339, value)
		case "to":
			q.To, err = time.Parse(time.RFC3339, value)
		case "platform":
			q.Platform = value
		case "language_code":
			q.LanguageCode = value
		case "location_code", "limit":
			n, err := strconv.ParseUint(value, 10, 31)
			if err != nil || n == 0 {
				return q, false
			}
			if key == "limit" {
				q.Limit = int(n)
			} else {
				q.LocationCode = int(n)
			}
		default:
			return q, false
		}
		if err != nil {
			return q, false
		}
	}
	return q, !q.From.IsZero() && !q.To.IsZero()
}
