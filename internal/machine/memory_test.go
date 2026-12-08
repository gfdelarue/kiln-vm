package machine

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/models"
)

func serveFirecrackerAPI(t *testing.T, machine *models.Machine, handler http.HandlerFunc) *Manager {
	t.Helper()
	manager := newLifecycleContractManager(t, newLifecycleContractStore(machine), nil)
	shortDir, err := os.MkdirTemp("", "km-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortDir) })
	manager.cfg.DataDir = shortDir
	dir := filepath.Join(manager.cfg.DataDir, "machines", machine.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(dir, "firecracker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return manager
}

func TestMemoryControlsBalloonThroughCanonicalSocket(t *testing.T) {
	machine := canonicalLifecycleMachine(t, "memory-machine", models.MachineStateRunning)
	machine.MemoryMB = 32768
	target := 0
	manager := serveFirecrackerAPI(t, machine, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "PATCH /balloon":
			var body struct {
				Amount int `json:"amount_mib"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			target = body.Amount
			w.WriteHeader(http.StatusNoContent)
		case "GET /balloon/statistics":
			_ = json.NewEncoder(w).Encode(map[string]int{"target_mib": target, "actual_mib": 8192, "available_memory": 1073741824})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	})
	usable := 8192
	got, err := manager.Memory(context.Background(), machine.ID, &models.UpdateVMMemoryRequest{TargetMB: &usable})
	if err != nil {
		t.Fatal(err)
	}
	if got.MaximumMB != 32768 || got.TargetMB != 8192 || got.ActualMB != 24576 || got.AvailableMB == nil || *got.AvailableMB != 1024 {
		t.Fatalf("memory = %+v", got)
	}
	if target != 24576 {
		t.Fatalf("balloon amount_mib = %d, want 24576", target)
	}
	for _, value := range []int{0, 127, 32769} {
		if _, err := manager.Memory(context.Background(), machine.ID, &models.UpdateVMMemoryRequest{TargetMB: &value}); err == nil {
			t.Fatalf("accepted target %d", value)
		}
	}
}

func TestMemoryReportsFirecrackerFault(t *testing.T) {
	machine := canonicalLifecycleMachine(t, "fault-machine", models.MachineStateRunning)
	manager := serveFirecrackerAPI(t, machine, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"fault_message": "Statistics are not enabled."})
	})
	_, err := manager.Memory(context.Background(), machine.ID, nil)
	want := "read balloon statistics: firecracker returned HTTP 400: Statistics are not enabled."
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func TestMemoryLeavesBalloonUnchangedWhenStatisticsAreDisabled(t *testing.T) {
	machine := canonicalLifecycleMachine(t, "nostats-machine", models.MachineStateRunning)
	machine.MemoryMB = 1024
	patched := false
	manager := serveFirecrackerAPI(t, machine, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			patched = true
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"fault_message": "Statistics are not enabled."})
	})
	usable := 256
	_, err := manager.Memory(context.Background(), machine.ID, &models.UpdateVMMemoryRequest{TargetMB: &usable})
	want := "read balloon statistics: firecracker returned HTTP 400: Statistics are not enabled."
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
	if patched {
		t.Fatal("changed the balloon target before reading statistics")
	}
}

func TestMemoryResizePreservesStoppedMachine(t *testing.T) {
	machine := canonicalLifecycleMachine(t, "resize-machine", models.MachineStateStopped)
	manager := newLifecycleContractManager(t, newLifecycleContractStore(machine), nil)
	maximum := 32768
	got, err := manager.Memory(context.Background(), machine.ID, &models.UpdateVMMemoryRequest{MaximumMB: &maximum})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := manager.getMachine(machine.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.MaximumMB != maximum || saved.MemoryMB != maximum || saved.State != models.MachineStateStopped {
		t.Fatalf("memory %+v machine %+v", got, saved)
	}
	if _, err := manager.Memory(context.Background(), machine.ID, nil); err == nil {
		t.Fatal("read woke or accepted stopped machine")
	}
	for _, value := range []int{0, 127, 32769} {
		if _, err := manager.Memory(context.Background(), machine.ID, &models.UpdateVMMemoryRequest{MaximumMB: &value}); err == nil {
			t.Fatalf("accepted maximum %d", value)
		}
	}
}

func TestMemoryRejectsRunningResizeAndOtherBackends(t *testing.T) {
	value := 2048
	running := canonicalLifecycleMachine(t, "reject-machine", models.MachineStateRunning)
	manager := newLifecycleContractManager(t, newLifecycleContractStore(running), nil)
	if _, err := manager.Memory(context.Background(), running.ID, &models.UpdateVMMemoryRequest{MaximumMB: &value}); !errors.Is(err, apierr.ErrConflict) {
		t.Fatalf("running resize error = %v, want conflict", err)
	}
	libvirt := canonicalLifecycleMachine(t, "libvirt-machine", models.MachineStateStopped)
	libvirt.Backend = libvirtBackend
	manager = newLifecycleContractManager(t, newLifecycleContractStore(libvirt), nil)
	var validation *apierr.ValidationError
	if _, err := manager.Memory(context.Background(), libvirt.ID, &models.UpdateVMMemoryRequest{MaximumMB: &value}); !errors.As(err, &validation) {
		t.Fatalf("libvirt resize error = %v, want validation error", err)
	}
}
