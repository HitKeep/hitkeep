package imports

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/server/shared"
)

// Startup recovery runs alongside HTTP requests. A validating row may already
// belong to a live request, or have changed state since the recovery query.
func (h *handler) recoverValidation(ctx context.Context, siteID, importID uuid.UUID) {
	key := importRequest{siteID: siteID, importID: importID}
	if _, busy := h.stageOwners.LoadOrStore(key, struct{}{}); busy {
		return
	}
	defer h.stageOwners.Delete(key)
	job, release, err := h.ctx.Store.SiteImportForMutation(ctx, siteID, importID)
	defer release()
	if err != nil {
		if !errors.Is(err, database.ErrImportNotFound) {
			shared.LoggerFromContext(ctx).Error("Failed to recover import validation", "error", err, "import_id", importID)
		}
		return
	}
	if job.Status == database.ImportStatusValidating {
		h.failValidation(ctx, nil, job, "", true)
	}
}

// A missing validation result or canceled request makes the stage unusable.
// Finish independently of the client. The guarded status update must succeed
// before touching files, even when the last save returned an error.
func (h *handler) failValidation(ctx context.Context, r *http.Request, job *api.ImportJob, message string, discard bool) {
	interrupted := ctx.Err() != nil || message == ""
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	var err error
	if interrupted {
		message = database.ImportValidationInterruptedMessage
		err = h.ctx.Store.InterruptImportValidation(ctx, job.SiteID, job.ID)
	} else {
		err = h.ctx.Store.MarkImportValidationFailed(ctx, job.SiteID, job.ID, message)
	}
	if err != nil {
		if !errors.Is(err, database.ErrImportValidationState) {
			shared.LoggerFromContext(ctx).Error("Failed to finish import validation", "error", err, "import_id", job.ID)
		}
		return
	}
	if interrupted || discard {
		h.cleanupStagedFiles(ctx, job.SiteID, job.ID)
	}
	actor := importActorID(job)
	if r != nil {
		if user := shared.GetUserIDFromContext(r); user != uuid.Nil {
			actor = user
		}
	}
	h.appendImportAudit(ctx, r, job.SiteID, job.ID, actor, job.Provider, "import.validation_failed", "failure", message)
}
