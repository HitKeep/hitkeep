package sites

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
	"hitkeep/exportfmt"
	"hitkeep/server/shared"
)

func (h *handler) handleExportTransactions() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if shared.GetUserIDFromContext(r) == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		params, ok := h.parseEcommerceParams(w, r, 0)
		if !ok {
			return
		}
		q := shared.ExportQuery(w, r, exportfmt.FormatCSV, "from", "to", "filter", "filter_type", "filter_value", "item_id", "item_name")
		if q == nil {
			return
		}
		format := q.Get("format")
		if (format != exportfmt.FormatCSV && format != exportfmt.FormatTSV && format != exportfmt.FormatCSVGzip) || params.End.Before(params.Start) {
			http.Error(w, "Invalid transaction export parameters", http.StatusBadRequest)
			return
		}
		store, err := h.ctx.AnalyticsStore(r.Context(), params.SiteID)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		rows, err := store.GetEcommerceTransactions(r.Context(), params)
		if errors.Is(err, database.ErrMixedEcommerceCurrencies) {
			http.Error(w, "Ecommerce reporting requires one currency per site", http.StatusUnprocessableEntity)
			return
		}
		if err != nil {
			http.Error(w, "Failed to export transactions", http.StatusInternalServerError)
			return
		}

		name := fmt.Sprintf("transactions_%s_%d%s", params.SiteID, time.Now().Unix(), exportfmt.Suffix(format))
		delimiter := ','
		if format == exportfmt.FormatTSV {
			delimiter = '\t'
		}
		h.ctx.RecheckSiteView(func(w http.ResponseWriter, r *http.Request) {
			if err := shared.StreamCSV(w, name, format, func(dst io.Writer) error {
				return rows.WriteDelimited(r.Context(), dst, delimiter)
			}); err != nil {
				shared.LoggerFromContext(r.Context()).Error("Failed to write transaction records", "site_id", params.SiteID)
			}
		})(w, r)
	}
}
