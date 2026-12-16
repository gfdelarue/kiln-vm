package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func (h *VMHandler) UpdateCPU(w http.ResponseWriter, r *http.Request) {
	var update models.UpdateVMCPURequest
	if err := decodeJSONStrict(r, &update); err != nil || update.VCPUs < 1 || update.VCPUs > 32 {
		writeError(w, http.StatusBadRequest, "vcpus must be an integer between 1 and 32")
		return
	}
	cpu, err := h.service.SetVCPUs(chi.URLParam(r, "ref"), update.VCPUs)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cpu)
}
