package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func (m *recordingVMMachineService) Memory(_ context.Context, id string, update *models.UpdateVMMemoryRequest) (*models.VMMemory, error) {
	if id != m.machine.ID {
		panic("VM reference was not resolved to its machine")
	}
	target := 16384
	if update != nil && update.TargetMB != nil {
		target = *update.TargetMB
	}
	return &models.VMMemory{MaximumMB: 32768, TargetMB: target, ActualMB: 16384}, nil
}

func TestVMMemoryResolvesReferenceWithoutStartingGuest(t *testing.T) {
	svc, machines := setupVMUploadTestService(t)
	machines.machine.State = models.MachineStateStopped
	router := setupVMRouter(svc)
	h := NewVMHandler(svc)
	router.Get("/vms/{ref}/memory", h.Memory)
	router.Patch("/vms/{ref}/memory", h.Memory)
	for _, test := range []struct {
		method, body   string
		status, target int
	}{
		{"GET", "", 200, 16384},
		{"PATCH", `{"target_mb":8192}`, 200, 8192},
		{"PATCH", `{"target_mb":"invalid"}`, 400, 0},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(test.method, "/vms/ready/memory", strings.NewReader(test.body)))
		if w.Code != test.status {
			t.Fatalf("%s: %d %s", test.method, w.Code, w.Body.String())
		}
		if w.Code == http.StatusOK {
			var memory models.VMMemory
			if err := json.NewDecoder(w.Body).Decode(&memory); err != nil {
				t.Fatal(err)
			}
			if memory.TargetMB != test.target {
				t.Fatalf("memory %+v", memory)
			}
		}
	}
	if machines.machine.State != models.MachineStateStopped {
		t.Fatal("memory query started guest")
	}
}
