package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/gfdelarue/kiln-vm/internal/api"
	"github.com/gfdelarue/kiln-vm/internal/auth"
	"github.com/gfdelarue/kiln-vm/internal/disk"
	"github.com/gfdelarue/kiln-vm/internal/execwire"
	"github.com/gfdelarue/kiln-vm/internal/maintenance"
	"github.com/gfdelarue/kiln-vm/internal/metrics"
	mw "github.com/gfdelarue/kiln-vm/internal/middleware"
	"github.com/gfdelarue/kiln-vm/internal/version"
	vmservice "github.com/gfdelarue/kiln-vm/internal/vm"
)

func registerRoutes(r chi.Router, authService *auth.Service, leases *maintenance.Service, vmService *vmservice.Service, diskService *disk.Service, metricsService *metrics.Service) {
	authHandler := api.NewAuthHandler(authService)
	vmHandler := api.NewVMHandler(vmService)
	diskHandler := api.NewDiskHandler(diskService)
	metricsHandler := api.NewMetricsHandler(metricsService)

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  "ok",
			"version": version.Version,
		})
	})

	r.Group(func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.ProtoMajor == 1 && r.Method == http.MethodPost && strings.TrimSpace(r.Header.Get("Content-Type")) == execwire.MediaType {
					// The CLI keeps stdin open until the response, including on auth and maintenance errors.
					_ = http.NewResponseController(w).EnableFullDuplex()
				}
				next.ServeHTTP(w, r)
			})
		})
		r.Use(mw.BearerAuth(authService))
		admin := api.MaintenanceHandler{Service: leases}
		r.Post("/admin/maintenance-lease", admin.Acquire)
		r.Delete("/admin/maintenance-lease", admin.Release)
		mutate := r.With(admin.Fence)

		mutate.Post("/tokens", authHandler.CreateToken)
		r.Get("/tokens", authHandler.ListTokens)
		mutate.Delete("/tokens/{id}", authHandler.DeleteToken)

		r.Get("/vm-profiles", vmHandler.Profiles)
		mutate.Post("/vm-profiles/{profile}/prepare", vmHandler.PrepareProfile)
		r.Get("/vm-profile-images", vmHandler.ListProfileImages)
		mutate.Post("/vm-profile-images/ensure", vmHandler.EnsureProfileImage)
		mutate.Delete("/vm-profile-images/{id}", vmHandler.DeleteProfileImage)
		mutate.Delete("/vm-profile-images/profile/{profile}", vmHandler.DeleteProfileImagesByProfile)
		mutate.Post("/vm-images", vmHandler.CreateImage)
		r.Get("/vm-images", vmHandler.ListImages)
		r.Get("/vm-images/{ref}", vmHandler.GetImage)
		mutate.Delete("/vm-images/{ref}", vmHandler.DeleteImage)

		mutate.Post("/vms/plan", vmHandler.PlanCreate)
		mutate.Post("/vms/adopt", vmHandler.Adopt)
		mutate.Post("/vms/release", vmHandler.Release)
		mutate.Post("/vms", vmHandler.Create)
		r.Get("/vms", vmHandler.List)
		r.Get("/vms/{ref}", vmHandler.Get)
		r.Get("/vms/{ref}/metrics", metricsHandler.VM)
		mutate.Post("/vms/{ref}/start", vmHandler.Start)
		mutate.Post("/vms/{ref}/stop", vmHandler.Stop)
		mutate.Patch("/vms/{ref}/power", vmHandler.UpdatePower)
		mutate.Patch("/vms/{ref}/slice", vmHandler.UpdateSlice)
		r.Get("/vms/{ref}/memory", vmHandler.Memory)
		mutate.Patch("/vms/{ref}/cpu", vmHandler.UpdateCPU)
		mutate.Patch("/vms/{ref}/memory", vmHandler.Memory)
		mutate.Post("/vms/{ref}/verify", vmHandler.VerifyCapabilities)
		mutate.Delete("/vms/{ref}", vmHandler.Delete)
		mutate.Post("/vms/{ref}/exec", vmHandler.Exec)
		mutate.Put("/vms/{ref}/files", vmHandler.UploadFile)
		mutate.Get("/vms/{ref}/shell", vmHandler.Shell)
		mutate.Get("/vms/{ref}/forward/{port}", vmHandler.Forward)

		r.Get("/disk/usage", diskHandler.Usage)
		mutate.Post("/cleanup", diskHandler.Cleanup)

		r.Get("/metrics/summary", metricsHandler.Summary)
		r.Get("/node/capacity", metricsHandler.NodeCapacity)
		r.Get("/node/health", metricsHandler.NodeHealth)
	})
}
