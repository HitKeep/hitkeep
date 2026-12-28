package imports

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	authcore "hitkeep/auth"
	"hitkeep/database"
	"hitkeep/importables"
	"hitkeep/importables/ga4"
	json "hitkeep/jsonapi"
	"hitkeep/realtime"
	"hitkeep/server/shared"
	"hitkeep/webhooks"
)

const defaultImportChunkSize = 8 << 20

type handler struct {
	ctx       *shared.Context
	registry  *importables.Registry
	runner    *importRunner
	ga4Client *ga4.OAuthClient

	// Validation, deletion and startup recovery must not share a stage.
	stageOwners sync.Map // importRequest -> struct{}
}

func Register(mux *http.ServeMux, ctx *shared.Context) func(context.Context) error {
	h := &handler{
		ctx: ctx,
		registry: importables.NewRegistry(
			importables.NewGA4Provider(),
			importables.NewPlausibleProvider(),
			importables.NewSimpleAnalyticsProvider(),
		),
	}
	h.runner = newImportRunner(h)
	h.runner.Start(context.Background())

	requireImportAccess := ctx.RequireSiteOrInstancePermission(authcore.PermSiteManageData, authcore.PermInstanceManageImports)
	mux.HandleFunc("GET /api/sites/{id}/importers", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleListImporters())))
	mux.HandleFunc("POST /api/sites/{id}/imports/{provider}/uploads", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleCreateUpload())))
	mux.HandleFunc("PUT /api/sites/{id}/imports/uploads/{importID}/files/{fileID}/chunks", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleUploadChunk())))
	mux.HandleFunc("POST /api/sites/{id}/imports/uploads/{importID}/validate", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleValidateUpload())))
	mux.HandleFunc("GET /api/sites/{id}/imports/{importID}", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleGetImport())))
	mux.HandleFunc("GET /api/sites/{id}/imports/{importID}/ga4-views", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleGA4Views())))
	mux.HandleFunc("POST /api/sites/{id}/imports/{importID}/start", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleStartImport())))
	mux.HandleFunc("GET /api/sites/{id}/imports", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleListImports())))
	mux.HandleFunc("DELETE /api/sites/{id}/imports/{importID}", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleDeleteImport())))

	h.registerGA4OAuth(mux, requireImportAccess)
	return h.runner.Stop
}

func (h *handler) appendImportAudit(ctx context.Context, r *http.Request, siteID, importID, actorID uuid.UUID, provider, action, outcome, details string) {
	if h.ctx == nil || h.ctx.Store == nil {
		return
	}
	if ctx == nil {
		if r != nil {
			ctx = r.Context()
		} else {
			ctx = context.Background()
		}
	}
	teamID, err := h.ctx.Store.GetSiteTenantID(ctx, siteID)
	if err != nil {
		shared.LoggerFromContext(ctx).Warn("Failed to resolve team for import audit", "error", err, "site_id", siteID, "import_id", importID, "action", action)
		return
	}
	siteLabel := siteID.String()
	if site, err := h.ctx.Store.GetSiteByID(ctx, siteID); err == nil && site != nil && strings.TrimSpace(site.Domain) != "" {
		siteLabel = site.Domain
	}
	if strings.TrimSpace(details) == "" {
		details = fmt.Sprintf("Import %s for %s", importID, siteLabel)
	}
	label := siteLabel
	if strings.TrimSpace(provider) != "" {
		label = fmt.Sprintf("%s import for %s", provider, siteLabel)
	}
	h.ctx.AppendAuditEvent(ctx, r, shared.AuditEvent{
		ActorID:     actorID,
		TeamID:      teamID,
		Action:      action,
		TargetType:  "import",
		TargetID:    importID.String(),
		TargetLabel: label,
		Outcome:     outcome,
		Details:     details,
	})
}

func importActorID(job *api.ImportJob) uuid.UUID {
	if job != nil && job.CreatedBy != nil {
		return *job.CreatedBy
	}
	return uuid.Nil
}

func (h *handler) handleListImporters() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		shared.WriteJSON(r.Context(), w, http.StatusOK, h.registry.Descriptors())
	}
}

func (h *handler) handleCreateUpload() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		providerKey := strings.TrimSpace(r.PathValue("provider"))
		if _, ok := h.registry.Provider(providerKey); !ok {
			http.Error(w, "Unknown importer", http.StatusBadRequest)
			return
		}

		isGA4 := providerKey == importables.ProviderGA4
		decode := json.UnmarshalRead
		if isGA4 {
			decode = json.UnmarshalReadStrict
		}
		var req api.ImportUploadCreateRequest
		if err := decode(http.MaxBytesReader(w, r.Body, 1<<20), &req); err != nil {
			http.Error(w, "Invalid request", http.StatusBadRequest)
			return
		}
		if len(req.Files) == 0 {
			http.Error(w, "At least one file is required", http.StatusBadRequest)
			return
		}

		if isGA4 && (len(req.Files) != 1 || req.Files[0].Filename != ga4.ExportName) {
			http.Error(w, "Upload only ga4-views-v1.json", http.StatusBadRequest)
			return
		}

		maxBytes := int64(h.ctx.Config.ImportMaxStageBytes)
		if maxBytes <= 0 {
			maxBytes = 100 * 1024 * 1024 * 1024
		}
		if isGA4 {
			maxBytes = min(maxBytes, ga4.MaxSnapshotBytes)
		}
		files := make([]database.ImportFileCreate, 0, len(req.Files))
		var total int64
		for _, input := range req.Files {
			filename := sanitizeUploadFilename(input.Filename)
			if filename == "" {
				http.Error(w, "Invalid filename", http.StatusBadRequest)
				return
			}
			ext := strings.ToLower(filepath.Ext(filename))
			if !isGA4 && ext != ".zip" && ext != ".csv" {
				http.Error(w, "Only .zip and .csv files are supported", http.StatusBadRequest)
				return
			}
			if input.SizeBytes <= 0 {
				http.Error(w, "File size must be greater than zero", http.StatusBadRequest)
				return
			}
			sha256Sum := strings.ToLower(strings.TrimSpace(input.SHA256))
			if sha256Sum != "" && !sha256HexPattern.MatchString(sha256Sum) {
				http.Error(w, "Invalid sha256 checksum", http.StatusBadRequest)
				return
			}
			if input.SizeBytes > maxBytes-total {
				http.Error(w, "Import exceeds maximum staged size", http.StatusRequestEntityTooLarge)
				return
			}
			total += input.SizeBytes
			fileID := uuid.New()
			files = append(files, database.ImportFileCreate{
				ID:           fileID,
				Filename:     filename,
				RelativePath: filepath.Join("imports", siteID.String(), fileID.String()+"-"+filename),
				SizeBytes:    input.SizeBytes,
				SHA256:       sha256Sum,
			})
		}

		actorID := shared.GetUserIDFromContext(r)
		job, err := h.ctx.Store.CreateSiteImportUpload(r.Context(), siteID, actorID, providerKey, files)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to create import upload", "error", err, "site_id", siteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		// #nosec G703 -- siteID is parsed as a UUID and this path stays under HitKeep's configured data directory.
		if err := os.MkdirAll(filepath.Join(h.ctx.Config.DataPath, "imports", siteID.String()), 0755); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to create import staging directory", "error", err, "site_id", siteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		h.appendImportAudit(r.Context(), r, siteID, job.ID, actorID, job.Provider, "import.upload_created", "success", fmt.Sprintf("%s import upload created with %d file(s)", job.Provider, len(job.Files)))

		shared.WriteJSON(r.Context(), w, http.StatusOK, api.ImportUploadCreateResponse{
			ImportID:  job.ID,
			Provider:  job.Provider,
			Status:    job.Status,
			ChunkSize: defaultImportChunkSize,
			Files:     job.Files,
		})
	}
}

func (h *handler) handleUploadChunk() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		importID, ok := shared.PathUUID(w, r, "importID", "Invalid import_id")
		if !ok {
			return
		}
		fileID, ok := shared.PathUUID(w, r, "fileID", "Invalid file_id")
		if !ok {
			return
		}
		job, err := h.ctx.Store.GetSiteImport(r.Context(), siteID, importID)
		if err != nil || job == nil {
			writeImportLookupError(w, r, err, "Import not found")
			return
		}
		var body io.Reader = r.Body
		if job.Provider == importables.ProviderGA4 {
			// Never hold the lifecycle lock across a client read. A concurrent
			// deletion must not leave a newly created file without an owner.
			data, err := io.ReadAll(io.LimitReader(r.Body, ga4.MaxSnapshotBytes+1))
			if err != nil || len(data) > ga4.MaxSnapshotBytes {
				http.Error(w, "Invalid GA4 upload chunk", http.StatusBadRequest)
				return
			}
			body = bytes.NewReader(data)
			var release func()
			job, release, err = h.ctx.Store.SiteImportForMutation(r.Context(), siteID, importID)
			defer release()
			if err != nil || job == nil {
				writeImportLookupError(w, r, err, "Import not found")
				return
			}
		}
		if job.Status != database.ImportStatusUploading {
			writeStateConflict(w, r, "Import is not accepting uploads")
			return
		}
		file, err := h.ctx.Store.GetImportFile(r.Context(), importID, fileID)
		if err != nil {
			writeImportLookupError(w, r, err, "Import file not found")
			return
		}
		offset, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("offset")), 10, 64)
		if err != nil || offset < 0 || offset > file.SizeBytes {
			http.Error(w, "Invalid offset", http.StatusBadRequest)
			return
		}
		if offset > file.BytesReceived {
			writeStateConflict(w, r, "Chunk offset is beyond uploaded range")
			return
		}
		if offset < file.BytesReceived {
			replayLimit := file.BytesReceived - offset
			limited := &io.LimitedReader{R: body, N: replayLimit + 1}
			read, err := io.Copy(io.Discard, limited)
			if err != nil {
				shared.LoggerFromContext(r.Context()).Error("Failed to read duplicate import chunk", "error", err, "import_id", importID, "file_id", fileID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
			if read > replayLimit {
				writeStateConflict(w, r, "Chunk overlaps uploaded boundary")
				return
			}
			shared.WriteJSON(r.Context(), w, http.StatusOK, api.ImportChunkResponse{ImportID: importID, FileID: fileID, BytesReceived: file.BytesReceived, Complete: file.BytesReceived >= file.SizeBytes})
			return
		}
		remaining := file.SizeBytes - offset
		if remaining <= 0 {
			shared.WriteJSON(r.Context(), w, http.StatusOK, api.ImportChunkResponse{ImportID: importID, FileID: fileID, BytesReceived: file.BytesReceived, Complete: true})
			return
		}

		path := h.stagedPath(file.RelativePath)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to create import file directory", "error", err, "path", path)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to open staged import file", "error", err, "path", path)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		defer out.Close()
		if _, err := out.Seek(offset, io.SeekStart); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to seek staged import file", "error", err, "path", path)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		limited := &io.LimitedReader{R: body, N: remaining + 1}
		written, err := io.Copy(out, limited)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to write import chunk", "error", err, "path", path)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if written > remaining {
			_ = out.Truncate(file.SizeBytes)
			http.Error(w, "Chunk exceeds declared file size", http.StatusRequestEntityTooLarge)
			return
		}

		bytesReceived := offset + written
		if err := h.ctx.Store.UpdateImportFileProgress(r.Context(), importID, fileID, bytesReceived, ""); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to update import upload progress", "error", err, "import_id", importID, "file_id", fileID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if bytesReceived >= file.SizeBytes && file.Status != database.ImportFileStatusUploaded {
			actorID := shared.GetUserIDFromContext(r)
			if actorID == uuid.Nil {
				actorID = importActorID(job)
			}
			h.appendImportAudit(r.Context(), r, siteID, importID, actorID, job.Provider, "import.file_uploaded", "success", fmt.Sprintf("Import file %s uploaded", file.Filename))
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, api.ImportChunkResponse{ImportID: importID, FileID: fileID, BytesReceived: bytesReceived, Complete: bytesReceived >= file.SizeBytes})
	}
}

func (h *handler) handleValidateUpload() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		importID, ok := shared.PathUUID(w, r, "importID", "Invalid import_id")
		if !ok {
			return
		}
		job, release, err := h.ctx.Store.SiteImportForMutation(r.Context(), siteID, importID)
		defer release()
		if err != nil || job == nil {
			writeImportLookupError(w, r, err, "Import not found")
			return
		}
		if job.Status != database.ImportStatusUploading && job.Status != database.ImportStatusValidationFailed {
			writeStateConflict(w, r, "Import cannot be validated")
			return
		}
		key := importRequest{siteID: siteID, importID: importID}
		if _, busy := h.stageOwners.LoadOrStore(key, struct{}{}); busy {
			writeStateConflict(w, r, "Import is busy")
			return
		}
		defer h.stageOwners.Delete(key)
		provider, ok := h.registry.Provider(job.Provider)
		if !ok {
			http.Error(w, "Unknown importer", http.StatusBadRequest)
			return
		}
		actorID := shared.GetUserIDFromContext(r)
		if actorID == uuid.Nil {
			actorID = importActorID(job)
		}
		if err := h.ctx.Store.MarkImportValidating(r.Context(), siteID, importID); err != nil {
			if errors.Is(err, database.ErrImportValidationState) {
				writeStateConflict(w, r, "Import cannot be validated")
				return
			}
			// A canceled write can have committed before the driver returned.
			h.failValidation(r.Context(), r, job, "", true)
			shared.LoggerFromContext(r.Context()).Error("Failed to mark import validating", "error", err, "import_id", importID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		// No success transition means an interruption unless we recorded
		// a specific validation error. Run before releasing the stage.
		var failure string
		var validated, discard bool
		defer func() {
			if !validated {
				h.failValidation(r.Context(), r, job, failure, discard)
			}
		}()
		h.appendImportAudit(r.Context(), r, siteID, importID, actorID, job.Provider, "import.validation_started", "success", fmt.Sprintf("%s import validation started", job.Provider))

		sourceSet, err := h.sourceSet(r.Context(), siteID, importID, true)
		if err != nil {
			if job.Provider == importables.ProviderGA4 {
				discard = true
			}
			failure = err.Error()
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		duplicate, err := h.ctx.Store.CompletedImportForSourceHash(r.Context(), siteID, job.Provider, sourceSet.SourceHash, importID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to check duplicate import source", "error", err, "import_id", importID)
			failure = "could not check duplicate imports"
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if duplicate != uuid.Nil {
			errMsg := "this source has already been imported"
			failure = errMsg
			shared.WriteJSON(r.Context(), w, http.StatusConflict, importConflict{
				Code: "import_duplicate_source", Message: errMsg, ConflictingImportID: duplicate,
			})
			return
		}
		manifest, err := provider.Validate(r.Context(), sourceSet)
		if err != nil {
			if job.Provider == importables.ProviderGA4 {
				// A wrong JSON file may contain credentials. Never keep it for replay.
				discard = true
			}
			failure = err.Error()
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		manifest.SourceHash = sourceSet.SourceHash
		analyticsStore, err := h.ctx.AnalyticsStore(r.Context(), siteID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to resolve analytics store", "error", err, "site_id", siteID)
			failure = "could not resolve analytics store"
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if _, err := analyticsStore.AnnotateImportManifestOverlap(r.Context(), siteID, manifest); err != nil {
			if conflict, ok := errors.AsType[*database.GA4DateConflictError](err); ok {
				message := database.ErrGA4DateConflict.Error()
				failure = message
				shared.WriteJSON(r.Context(), w, http.StatusConflict, importConflict{
					Code: "ga4_date_conflict", Message: message, ConflictingImportID: conflict.ImportID,
					ConflictingDate: conflict.Date.Format(time.DateOnly),
				})
				return
			}
			shared.LoggerFromContext(r.Context()).Error("Failed to calculate import overlap", "error", err, "site_id", siteID, "import_id", importID)
			failure = "could not calculate native overlap"
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if err := h.ctx.Store.MarkImportValidated(r.Context(), siteID, importID, sourceSet.SourceHash, manifest); err != nil {
			if errors.Is(err, database.ErrImportValidationState) {
				writeStateConflict(w, r, "Import cannot be validated")
				return
			}
			shared.LoggerFromContext(r.Context()).Error("Failed to save import validation", "error", err, "import_id", importID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		validated = true
		h.appendImportAudit(r.Context(), r, siteID, importID, actorID, job.Provider, "import.validated", "success", fmt.Sprintf("%s import validated with %d accepted row(s)", job.Provider, manifest.RowsAccepted))
		job, err = h.ctx.Store.GetSiteImport(r.Context(), siteID, importID)
		if err != nil {
			writeImportLookupError(w, r, err, "Import not found")
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, job)
	}
}

func (h *handler) handleGetImport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		importID, ok := shared.PathUUID(w, r, "importID", "Invalid import_id")
		if !ok {
			return
		}
		job, err := h.ctx.Store.GetSiteImport(r.Context(), siteID, importID)
		if err != nil || job == nil {
			writeImportLookupError(w, r, err, "Import not found")
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, job)
	}
}

func (h *handler) handleListImports() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		imports, err := h.ctx.Store.ListSiteImports(r.Context(), siteID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to list imports", "error", err, "site_id", siteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, api.ImportListResponse{Imports: imports})
	}
}

func (h *handler) handleStartImport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		importID, ok := shared.PathUUID(w, r, "importID", "Invalid import_id")
		if !ok {
			return
		}
		job, release, err := h.ctx.Store.SiteImportForMutation(r.Context(), siteID, importID)
		defer release()
		if err != nil || job == nil {
			writeImportLookupError(w, r, err, "Import not found")
			return
		}
		if job.Status != database.ImportStatusValidated {
			writeStateConflict(w, r, "Import must be validated before it can start")
			return
		}
		if _, ok := h.registry.Provider(job.Provider); !ok {
			http.Error(w, "Unknown importer", http.StatusBadRequest)
			return
		}
		if h.runner == nil {
			http.Error(w, "Import runner is not available", http.StatusServiceUnavailable)
			return
		}
		if err := h.ctx.Store.MarkImportQueued(r.Context(), siteID, importID); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to queue import", "error", err, "import_id", importID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		actorID := shared.GetUserIDFromContext(r)
		if actorID == uuid.Nil {
			actorID = importActorID(job)
		}
		h.appendImportAudit(r.Context(), r, siteID, importID, actorID, job.Provider, "import.queued", "success", fmt.Sprintf("%s import queued", job.Provider))

		if err := h.runner.TryEnqueue(siteID, importID); err != nil {
			failureMessage := "import queue is unavailable"
			if errors.Is(err, errImportQueueFull) {
				failureMessage = "import queue is full"
			}
			h.failImport(r.Context(), job, failureMessage)
			http.Error(w, "Import queue is unavailable", http.StatusServiceUnavailable)
			return
		}

		job, err = h.ctx.Store.GetSiteImport(r.Context(), siteID, importID)
		if err != nil {
			writeImportLookupError(w, r, err, "Import not found")
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, job)
	}
}

func (h *handler) handleDeleteImport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		importID, ok := shared.PathUUID(w, r, "importID", "Invalid import_id")
		if !ok {
			return
		}
		job, release, err := h.ctx.Store.SiteImportForMutation(r.Context(), siteID, importID)
		defer release()
		if err != nil || job == nil {
			writeImportLookupError(w, r, err, "Import not found")
			return
		}
		if job.Status == database.ImportStatusRunning || job.Status == database.ImportStatusQueued || job.Status == database.ImportStatusValidating {
			writeStateConflict(w, r, "Import is still running")
			return
		}
		key := importRequest{siteID: siteID, importID: importID}
		if _, busy := h.stageOwners.LoadOrStore(key, struct{}{}); busy {
			writeStateConflict(w, r, "Import is busy")
			return
		}
		defer h.stageOwners.Delete(key)
		analyticsStore, err := h.ctx.AnalyticsStore(r.Context(), siteID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to resolve analytics store", "error", err, "site_id", siteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		deletedRows, err := analyticsStore.DeleteImportedDataForImport(r.Context(), siteID, importID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to delete imported analytics", "error", err, "site_id", siteID, "import_id", importID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		actorID := shared.GetUserIDFromContext(r)
		if actorID == uuid.Nil {
			actorID = importActorID(job)
		}
		if deletedRows > 0 {
			h.appendImportAudit(r.Context(), r, siteID, importID, actorID, job.Provider, "import.data_cleared", "success", fmt.Sprintf("Cleared %d imported row(s)", deletedRows))
		}
		if err := h.ctx.Store.MarkImportDeleted(r.Context(), siteID, importID); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to mark import deleted", "error", err, "import_id", importID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		h.appendImportAudit(r.Context(), r, siteID, importID, actorID, job.Provider, "import.deleted", "success", fmt.Sprintf("%s import deleted", job.Provider))
		if deletedRows > 0 {
			h.publishJobChange(job, deletedRows)
		}
		h.cleanupStagedFiles(context.WithoutCancel(r.Context()), siteID, importID)
		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]string{"status": "deleted"})
	}
}

func (h *handler) runImportContext(ctx context.Context, siteID, importID uuid.UUID) {
	ctx = shared.WithLogger(ctx, h.ctx.Logger)
	job, release, err := h.ctx.Store.SiteImportForMutation(ctx, siteID, importID)
	defer release()
	if err != nil || job == nil {
		shared.LoggerFromContext(ctx).Error("Cannot start missing import", "error", err, "site_id", siteID, "import_id", importID)
		return
	}
	if job.Status != database.ImportStatusValidated &&
		job.Status != database.ImportStatusQueued &&
		job.Status != database.ImportStatusRunning {
		return
	}
	actorID := importActorID(job)
	markFailed := func(message string) {
		h.failImport(ctx, job, message)
	}
	provider, ok := h.registry.Provider(job.Provider)
	if !ok {
		markFailed("unknown importer")
		return
	}
	if err := h.ctx.Store.MarkImportRunning(ctx, siteID, importID); err != nil {
		shared.LoggerFromContext(ctx).Error("Failed to mark import running", "error", err, "import_id", importID)
		return
	}
	if job.Status == database.ImportStatusRunning {
		h.appendImportAudit(ctx, nil, siteID, importID, actorID, job.Provider, "import.requeued", "success", "Interrupted import requeued")
	}
	h.appendImportAudit(ctx, nil, siteID, importID, actorID, job.Provider, "import.started", "success", fmt.Sprintf("%s import started", job.Provider))
	if job.SourceHash == "" {
		markFailed("import must be validated before it can start")
		return
	}
	sourceSet, err := h.sourceSet(ctx, siteID, importID, true)
	if err != nil {
		shared.LoggerFromContext(ctx).Error("Import failed", "error", err, "import_id", importID)
		markFailed(importSourceMessage(err))
		return
	}
	if sourceSet.SourceHash != job.SourceHash {
		markFailed("staged files changed after validation")
		return
	}
	// Recovery may have committed earlier batches. Retain them if the new
	// parser would load files outside the reviewed dates and overlap plan.
	if job.Provider == importables.ProviderPlausible {
		sourceSet, ok = importables.ReviewedPlausibleSources(ctx, sourceSet, job.Manifest)
		if ctx.Err() != nil {
			// Shutdown during the header check leaves the running job for recovery.
			return
		}
		if !ok {
			if job.Status == database.ImportStatusRunning {
				markFailed("Plausible files could not be matched to the preview. Rows from the interrupted import may remain. Deleting this import removes those rows.")
			} else {
				markFailed("Plausible files could not be matched to the preview. Upload and validate the export again.")
			}
			return
		}
	}
	duplicate, err := h.ctx.Store.CompletedImportExistsForSourceHash(ctx, siteID, job.Provider, sourceSet.SourceHash, importID)
	if err != nil {
		markFailed("could not check duplicate imports")
		return
	}
	if duplicate {
		markFailed("this source has already been imported")
		return
	}
	analyticsStore, err := h.ctx.AnalyticsStore(ctx, siteID)
	if err != nil {
		markFailed("could not resolve analytics store")
		return
	}
	deletedRows, err := analyticsStore.DeleteImportedDataForImport(ctx, siteID, importID)
	if err != nil {
		markFailed("could not clear previous imported rows")
		return
	}
	if deletedRows > 0 {
		h.appendImportAudit(ctx, nil, siteID, importID, actorID, job.Provider, "import.data_cleared", "success", fmt.Sprintf("Cleared %d imported row(s)", deletedRows))
	}
	var overlap *database.ImportOverlapPlan
	if job.Manifest != nil {
		overlap, err = analyticsStore.AnnotateImportManifestOverlap(ctx, siteID, job.Manifest)
		if err != nil {
			if errors.Is(err, database.ErrGA4DateConflict) {
				markFailed(database.ErrGA4DateConflict.Error())
				return
			}
			markFailed("could not calculate native overlap")
			return
		}
	}
	sink, err := database.NewImportedDataSinkWithOptions(ctx, analyticsStore, siteID, importID, database.ImportedDataSinkOptions{Overlap: overlap})
	if err != nil {
		shared.LoggerFromContext(ctx).Error("Import failed", "error", err, "import_id", importID)
		markFailed("could not open analytics import")
		return
	}
	manifest, err := provider.Import(ctx, sourceSet, sink)
	// Providers commit in batches. Once input stops, a runner shutdown must
	// still allow committed batches to be removed or recorded as complete.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err != nil {
		sink.Abort()
		deletedRows, cleanupErr := analyticsStore.DeleteImportedDataForImport(ctx, siteID, importID)
		if cleanupErr != nil {
			shared.LoggerFromContext(ctx).Error("Failed to remove partial import", "error", cleanupErr, "site_id", siteID, "import_id", importID)
			markFailed("partial data may remain after import failure. Delete this import to retry cleanup")
			return
		}
		if deletedRows > 0 {
			h.appendImportAudit(ctx, nil, siteID, importID, actorID, job.Provider, "import.data_cleared", "success", fmt.Sprintf("Cleared %d imported row(s) after failed import", deletedRows))
			h.publishImportChange(siteID, deletedRows)
		}
		shared.LoggerFromContext(ctx).Error("Import failed", "error", err, "import_id", importID)
		markFailed("could not import the supplied data")
		return
	}
	manifest.SourceHash = sourceSet.SourceHash
	if overlap != nil {
		overlap.Annotate(manifest)
	} else if _, err := analyticsStore.AnnotateImportManifestOverlap(ctx, siteID, manifest); err != nil {
		shared.LoggerFromContext(ctx).Error("Failed to annotate completed import overlap", "error", err, "site_id", siteID, "import_id", importID)
	}
	if err := h.ctx.Store.MarkImportCompleted(ctx, siteID, importID, sink.Rows(), manifest); err != nil {
		// Keep the staged files intact. Startup can replay a still-running job.
		shared.LoggerFromContext(ctx).Error("Failed to mark import completed", "error", err, "import_id", importID)
		return
	}
	if sink.Rows() > 0 {
		h.appendImportAudit(ctx, nil, siteID, importID, actorID, job.Provider, "import.data_written", "success", fmt.Sprintf("Wrote %d imported row(s)", sink.Rows()))
	}
	h.appendImportAudit(ctx, nil, siteID, importID, actorID, job.Provider, "import.completed", "success", fmt.Sprintf("%s import completed with %d imported row(s)", job.Provider, sink.Rows()))
	h.emitImportEvent(ctx, siteID, importID)
	h.publishJobChange(job, sink.Rows())
	h.cleanupStagedFiles(context.WithoutCancel(ctx), siteID, importID)
}

// File paths, database errors and raw provider responses are not public job errors.
func importSourceMessage(err error) string {
	if strings.HasPrefix(err.Error(), "checksum mismatch") {
		return "checksum mismatch for staged import"
	}
	return "staged import files are missing or incomplete"
}

func (h *handler) failImport(ctx context.Context, job *api.ImportJob, message string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := h.ctx.Store.MarkImportFailed(ctx, job.SiteID, job.ID, message); err != nil {
		shared.LoggerFromContext(ctx).Error("Failed to record import failure", "error", err, "import_id", job.ID)
		return
	}
	h.appendImportAudit(ctx, nil, job.SiteID, job.ID, importActorID(job), job.Provider, "import.failed", "failure", message)
	h.emitImportEvent(ctx, job.SiteID, job.ID)
}

func (h *handler) emitImportEvent(ctx context.Context, siteID, importID uuid.UUID) {
	if h.ctx.Webhooks == nil {
		return
	}
	job, err := h.ctx.Store.GetSiteImport(ctx, siteID, importID)
	if err != nil || job == nil {
		shared.LoggerFromContext(ctx).Warn("Failed to load import for webhook", "error", err, "import_id", importID)
		return
	}
	eventType := webhooks.EventImportCompleted
	if job.Status == database.ImportStatusFailed {
		eventType = webhooks.EventImportFailed
	}
	h.ctx.EmitWebhookEvent(ctx, webhooks.Event{
		Type: eventType, SiteID: &siteID,
		Data: webhooks.ImportData{Site: webhooks.Reference{ID: siteID}, Import: webhooks.Import{
			ID: job.ID, Provider: job.Provider, Status: job.Status, RowsImported: job.RowsImported,
			CreatedAt: job.CreatedAt, StartedAt: job.StartedAt, FinishedAt: job.FinishedAt, Error: job.Error,
		}},
	})
}

func (h *handler) publishImportChange(siteID uuid.UUID, rows int64) {
	if h == nil || h.ctx == nil || h.ctx.Realtime == nil {
		return
	}
	now := time.Now().UTC()
	h.ctx.Realtime.Publish(realtime.Event{
		Name:        realtime.EventAnalyticsChanged,
		SiteID:      siteID,
		Kinds:       []string{realtime.KindImports, realtime.KindHits, realtime.KindEvents},
		ChangedAt:   now,
		BucketStart: now.Truncate(time.Minute),
		Counts: map[string]int{
			realtime.KindImports: 1,
			realtime.KindHits:    int(rows),
			realtime.KindEvents:  int(rows),
		},
	})
}

func (h *handler) sourceSet(ctx context.Context, siteID, importID uuid.UUID, hashFiles bool) (importables.SourceSet, error) {
	files, err := h.ctx.Store.ListImportFiles(ctx, importID)
	if err != nil {
		return importables.SourceSet{}, err
	}
	if len(files) == 0 {
		return importables.SourceSet{}, fmt.Errorf("no upload files found")
	}
	sourceFiles := make([]importables.SourceFile, 0, len(files))
	for _, file := range files {
		if file.BytesReceived < file.SizeBytes {
			return importables.SourceSet{}, fmt.Errorf("file %s is not fully uploaded", file.Filename)
		}
		path := h.stagedPath(file.RelativePath)
		stat, err := os.Lstat(path)
		if err != nil || !stat.Mode().IsRegular() {
			return importables.SourceSet{}, fmt.Errorf("staged file %s is missing", file.Filename)
		}
		if stat.Size() != file.SizeBytes {
			return importables.SourceSet{}, fmt.Errorf("staged file %s size does not match upload metadata", file.Filename)
		}
		sourceFiles = append(sourceFiles, importables.SourceFile{
			ID:        file.ID,
			Name:      file.Filename,
			Path:      path,
			SizeBytes: file.SizeBytes,
			SHA256:    file.SHA256,
		})
	}
	slices.SortFunc(sourceFiles, func(left, right importables.SourceFile) int {
		if left.Name == right.Name {
			return cmp.Compare(left.ID.String(), right.ID.String())
		}
		return cmp.Compare(left.Name, right.Name)
	})
	var sourceHash string
	if hashFiles {
		sourceHash, err = h.hashSourceSet(ctx, importID, sourceFiles)
		if err != nil {
			return importables.SourceSet{}, err
		}
	} else {
		sourceHash = combinedSourceHash(sourceFiles)
	}
	return importables.SourceSet{Files: sourceFiles, SourceHash: sourceHash, SiteDomain: h.siteDomain(ctx, siteID)}, nil
}

func (h *handler) siteDomain(ctx context.Context, siteID uuid.UUID) string {
	site, err := h.ctx.Store.GetSiteByID(ctx, siteID)
	if err != nil || site == nil {
		return ""
	}
	return strings.TrimSpace(site.Domain)
}

func (h *handler) hashSourceSet(ctx context.Context, importID uuid.UUID, files []importables.SourceFile) (string, error) {
	for i := range files {
		hash, err := hashFile(files[i].Path)
		if err != nil {
			return "", err
		}
		expected := strings.ToLower(strings.TrimSpace(files[i].SHA256))
		if expected != "" && expected != hash {
			return "", fmt.Errorf("checksum mismatch for %s", files[i].Name)
		}
		files[i].SHA256 = hash
		if err := h.ctx.Store.UpdateImportFileProgress(ctx, importID, files[i].ID, files[i].SizeBytes, hash); err != nil {
			return "", err
		}
	}
	return combinedSourceHash(files), nil
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot open staged file for hashing")
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", errors.New("cannot hash staged file")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func combinedSourceHash(files []importables.SourceFile) string {
	files = append([]importables.SourceFile(nil), files...)
	slices.SortFunc(files, func(left, right importables.SourceFile) int {
		if left.SHA256 == right.SHA256 {
			return cmp.Compare(left.SizeBytes, right.SizeBytes)
		}
		return cmp.Compare(left.SHA256, right.SHA256)
	})
	hash := sha256.New()
	for _, file := range files {
		_, _ = hash.Write([]byte(strconv.FormatInt(file.SizeBytes, 10)))
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write([]byte(file.SHA256))
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func (h *handler) stagedPath(relativePath string) string {
	clean := filepath.Clean(relativePath)
	return filepath.Join(h.ctx.Config.DataPath, clean)
}

func (h *handler) cleanupStagedFiles(ctx context.Context, siteID, importID uuid.UUID) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	files, err := h.ctx.Store.ListImportFiles(ctx, importID)
	if err != nil {
		shared.LoggerFromContext(ctx).Error("Failed to list staged files for cleanup", "error", err, "import_id", importID)
		return
	}
	cleanedAt := time.Now().UTC()
	for _, file := range files {
		if ctx.Err() != nil {
			return
		}
		// Only remove the path generated for this upload and site.
		path := filepath.Join("imports", siteID.String(), file.ID.String()+"-"+sanitizeUploadFilename(file.Filename))
		if file.RelativePath != path {
			shared.LoggerFromContext(ctx).Error("Invalid import stage path", "import_id", importID, "file_id", file.ID)
			continue
		}
		if err := os.Remove(h.stagedPath(path)); err != nil && !os.IsNotExist(err) {
			shared.LoggerFromContext(ctx).Error("Failed to remove staged file", "import_id", importID, "file_id", file.ID)
			continue
		}
		if err := h.ctx.Store.MarkImportFileCleaned(ctx, importID, file.ID, cleanedAt); err != nil {
			shared.LoggerFromContext(ctx).Error("Failed to record staged file cleanup", "error", err, "import_id", importID, "file_id", file.ID)
		}
	}
}

var (
	unsafeFilenameChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	sha256HexPattern    = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

func sanitizeUploadFilename(filename string) string {
	base := filepath.Base(strings.TrimSpace(filename))
	base = unsafeFilenameChars.ReplaceAllString(base, "_")
	base = strings.Trim(base, "._-")
	if base == "" {
		return ""
	}
	return base
}
