package events

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/exportfmt"
	"hitkeep/server/shared"
)

func (h *handler) handleExportEvents() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if shared.GetUserIDFromContext(r) == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		p, ok := h.parseEventQueryParams(w, r)
		if !ok {
			return
		}
		q := shared.ExportQuery(w, r, exportfmt.FormatCSV, "from", "to", "event_name", "property_key", "property_value", "dimension_key", "dimension_value", "filter", "dataset")
		if q == nil {
			return
		}
		if (q.Has("dataset") && q.Get("dataset") != "records") || (q.Get("property_key") == "") != (q.Get("property_value") == "") || p.End.Before(p.Start) {
			http.Error(w, "Invalid event export parameters", http.StatusBadRequest)
			return
		}
		store, err := h.ctx.AnalyticsStore(r.Context(), p.SiteID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to resolve analytics store", "error", err, "site_id", p.SiteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		params := api.EventTimeseriesParams(p)
		if r.Method == http.MethodHead {
			count, err := store.CountEventRecords(r.Context(), params)
			if err != nil {
				http.Error(w, "Failed to count event records", http.StatusInternalServerError)
				return
			}
			w.Header().Set("X-Total-Count", strconv.FormatInt(count, 10))
			return
		}

		format := q.Get("format")
		filename, err := store.ExportEventRecords(r.Context(), params, format)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to export event records", "site_id", p.SiteID)
			http.Error(w, "Failed to export event records", http.StatusInternalServerError)
			return
		}
		downloadName := fmt.Sprintf("events_%s_%d%s", p.SiteID, time.Now().Unix(), exportfmt.Suffix(format))
		h.ctx.ServeSiteExport(w, r, filename, downloadName, format, database.EventExportPrefix)
	}
}
