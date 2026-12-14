package takeout

import (
	"net/http"

	"github.com/google/uuid"

	authcore "hitkeep/auth"
	"hitkeep/exportfmt"
	"hitkeep/server/shared"
	takeoutsvc "hitkeep/takeout"
)

type TakeoutHandler struct {
	service *takeoutsvc.TakeoutService
}

func NewTakeoutHandler(service *takeoutsvc.TakeoutService) *TakeoutHandler {
	return &TakeoutHandler{
		service: service,
	}
}

func Register(mux *http.ServeMux, ctx *shared.Context) {
	handler := NewTakeoutHandler(ctx.Takeout)
	mux.HandleFunc("GET /api/user/takeout", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, handler.handleUserTakeout()))
	mux.HandleFunc("GET /api/sites/{id}/takeout", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, handler.handleSiteTakeout(ctx)))
	mux.HandleFunc("GET /api/sites/{id}/takeout/duckdb", ctx.Handler(shared.HandlerConfig{
		HumanOnly:   true,
		SitePerm:    authcore.PermSiteManageData,
		RateLimiter: ctx.ApiLimiter,
	}, handler.handleSiteDuckDB(ctx)))
}

func (h *TakeoutHandler) handleUserTakeout() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		if h.service == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}
		q := shared.ExportQuery(w, r, exportfmt.FormatXLSX)
		if q == nil {
			return
		}
		format := q.Get("format")

		filename, err := h.service.ExportUserData(r.Context(), userID, format)
		if err != nil {
			http.Error(w, "Failed to export user data", http.StatusInternalServerError)
			return
		}

		defer h.service.CleanupExportFile(filename)
		h.serveTakeoutFile(w, r, filename)
	}
}

func (h *TakeoutHandler) handleSiteTakeout(ctx *shared.Context) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		siteIDStr := r.PathValue("id")
		siteID, err := uuid.Parse(siteIDStr)
		if err != nil {
			http.Error(w, "Invalid site ID", http.StatusBadRequest)
			return
		}

		if h.service == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}
		q := shared.ExportQuery(w, r, exportfmt.FormatXLSX)
		if q == nil {
			return
		}
		format := q.Get("format")

		filename, err := h.service.ExportSiteData(r.Context(), siteID, format)
		if err != nil {
			http.Error(w, "Failed to export site data", http.StatusInternalServerError)
			return
		}

		h.deliverSiteExport(ctx, w, r, filename)
	}
}

func (h *TakeoutHandler) handleSiteDuckDB(ctx *shared.Context) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site ID")
		if !ok {
			return
		}
		if r.URL.RawQuery != "" {
			http.Error(w, "DuckDB downloads do not accept query parameters", http.StatusBadRequest)
			return
		}
		if h.service == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}
		filename, err := h.service.ExportSiteDuckDB(r.Context(), siteID)
		if err != nil {
			http.Error(w, "Failed to export site analytics", http.StatusInternalServerError)
			return
		}
		defer h.service.CleanupExportFile(filename)
		ctx.RequirePermission(authcore.PermSiteManageData)(func(w http.ResponseWriter, r *http.Request) {
			h.serveTakeoutFile(w, r, filename)
		})(w, r)
	}
}

func (h *TakeoutHandler) deliverSiteExport(ctx *shared.Context, w http.ResponseWriter, r *http.Request, filename string) {
	defer h.service.CleanupExportFile(filename)
	ctx.RecheckSiteView(func(w http.ResponseWriter, r *http.Request) {
		h.serveTakeoutFile(w, r, filename)
	})(w, r)
}

func (h *TakeoutHandler) serveTakeoutFile(w http.ResponseWriter, r *http.Request, filename string) {
	exportFile, err := h.service.OpenExportFile(filename)
	if err != nil {
		http.Error(w, "Failed to export file", http.StatusInternalServerError)
		return
	}
	defer func() {
		_ = exportFile.File.Close()
	}()

	downloadName := exportFile.Name
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Disposition", "attachment; filename="+downloadName)
	w.Header().Set("Content-Type", exportfmt.ContentTypeForFilename(downloadName))
	http.ServeContent(w, r, downloadName, exportFile.Info.ModTime(), exportFile.File)
}
