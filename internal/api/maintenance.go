package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/maintenance"
	"github.com/gfdelarue/kiln-vm/internal/middleware"
	"github.com/gfdelarue/kiln-vm/internal/models"
)

type MaintenanceHandler struct{ Service *maintenance.Service }

func (h MaintenanceHandler) Acquire(w http.ResponseWriter, r *http.Request) {
	var req models.AcquireMaintenanceLeaseRequest
	if err := decodeJSONStrict(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid maintenance request")
		return
	}
	owner := middleware.TokenID(r.Context())
	if owner == "" {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	lease, err := h.Service.Acquire(r.Context(), owner, req)
	switch {
	case errors.Is(err, maintenance.ErrActive):
		writeJSON(w, http.StatusConflict, models.MaintenanceFenceProblem{Error: "maintenance_lease_conflict", Code: "maintenance_lease_conflict", Detail: "another maintenance lease is active"})
	case errors.Is(err, apierr.ErrValidation):
		writeServiceError(w, err)
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "maintenance lease unavailable")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusCreated, lease)
	}
}

func (h MaintenanceHandler) Release(w http.ResponseWriter, r *http.Request) {
	err := h.Service.Release(r.Context(), r.Header.Get(maintenance.LeaseHeader))
	switch {
	case errors.Is(err, maintenance.ErrInvalid):
		writeError(w, http.StatusForbidden, err.Error())
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "maintenance lease unavailable")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h MaintenanceHandler) Fence(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active, err := h.Service.Run(r.Context(), r.Header.Get(maintenance.LeaseHeader), func(ctx context.Context) {
			next.ServeHTTP(w, r.WithContext(ctx))
		})
		if errors.Is(err, maintenance.ErrActive) {
			writeJSON(w, http.StatusLocked, models.MaintenanceFenceProblem{
				Error: "maintenance_fence_active", Code: "maintenance_fence_active", LeaseID: active.ID, ExpiresAt: &active.ExpiresAt,
				Detail: "maintenance in progress until " + active.ExpiresAt.Format(time.RFC3339),
			})
			return
		}
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "cannot verify maintenance status")
			return
		}
	})
}
