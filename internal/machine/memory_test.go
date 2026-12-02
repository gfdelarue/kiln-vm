package machine

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func TestMemoryControlsBalloonThroughCanonicalSocket(t *testing.T) {
	machine := canonicalLifecycleMachine(t, "memory-machine", models.MachineStateRunning)
	machine.MemoryMB = 32768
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
	target := 0
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	usable := 8192
	got, err := manager.Memory(context.Background(), machine.ID, &models.UpdateVMMemoryRequest{TargetMB: &usable})
	if err != nil {
		t.Fatal(err)
	}
	if got.MaximumMB != 32768 || got.TargetMB != 8192 || got.ActualMB != 24576 || got.AvailableMB == nil || *got.AvailableMB != 1024 {
		t.Fatalf("memory = %+v", got)
	}
	for _, value := range []int{0, 127, 32769} {
		if _, err := manager.Memory(context.Background(), machine.ID, &models.UpdateVMMemoryRequest{TargetMB: &value}); err == nil {
			t.Fatalf("accepted target %d", value)
		}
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
	for _, backend := range []string{"firecracker", "libvirt"} {
		machine := canonicalLifecycleMachine(t, "reject-machine", models.MachineStateRunning)
		machine.Backend = backend
		manager := newLifecycleContractManager(t, newLifecycleContractStore(machine), nil)
		value := 32768
		if _, err := manager.Memory(context.Background(), machine.ID, &models.UpdateVMMemoryRequest{MaximumMB: &value}); err == nil {
			t.Fatalf("accepted running resize for %s", backend)
		}
	}
}
