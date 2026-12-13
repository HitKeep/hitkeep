package imports

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"hitkeep/database"
	"hitkeep/server/shared"
)

type importConflict struct {
	Code                string    `json:"code"`
	Message             string    `json:"message"`
	ConflictingImportID uuid.UUID `json:"conflicting_import_id,omitzero"`
	ConflictingDate     string    `json:"conflicting_date,omitzero"`
}

func writeStateConflict(w http.ResponseWriter, r *http.Request, message string) {
	shared.WriteJSON(r.Context(), w, http.StatusConflict, importConflict{Code: "import_state_conflict", Message: message})
}

func writeImportLookupError(w http.ResponseWriter, r *http.Request, err error, missing string) {
	if errors.Is(err, database.ErrImportNotFound) {
		http.Error(w, missing, http.StatusNotFound)
		return
	}
	shared.LoggerFromContext(r.Context()).Error("Failed to look up import", "error", err)
	http.Error(w, "Internal server error", http.StatusInternalServerError)
}
