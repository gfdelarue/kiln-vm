package api

import (
	"github.com/go-chi/chi/v5"
	"github.com/gfdelarue/kiln-vm/internal/models"
	"net/http"
)

func (h *VMHandler) Memory(w http.ResponseWriter, r *http.Request) {
	var update *models.UpdateVMMemoryRequest
	if r.Method == http.MethodPatch {
		update = &models.UpdateVMMemoryRequest{}
		if err := decodeJSON(r, update); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}
	memory, err := h.service.Memory(r.Context(), chi.URLParam(r, "ref"), update)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, memory)
}
