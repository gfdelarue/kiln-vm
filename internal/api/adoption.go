package api

import (
	"net/http"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func (h *VMHandler) Adopt(w http.ResponseWriter, r *http.Request) {
	var req models.AdoptVMRequest
	if err := decodeJSONStrict(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid adoption request")
		return
	}
	vm, err := h.service.Adopt(r.Context(), req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	status := http.StatusCreated
	if req.Check {
		status = http.StatusOK
	}
	writeJSON(w, status, vm)
}

func (h *VMHandler) Release(w http.ResponseWriter, r *http.Request) {
	var req models.ReleaseVMRequest
	if err := decodeJSONStrict(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid release request")
		return
	}
	if err := h.service.Release(r.Context(), req); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
