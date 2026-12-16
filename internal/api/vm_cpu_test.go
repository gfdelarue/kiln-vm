package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func (m *recordingVMMachineService) SetVCPUs(id string, count int) (models.CPUConfig, error) {
	if id != m.machine.ID {
		panic("wrong machine ID")
	}
	m.machine.CPU.VCPUs = count
	return m.machine.CPU, nil
}

func TestVMCPUResolvesNameAndRejectsInvalidRequests(t *testing.T) {
	svc, machines := setupVMUploadTestService(t)
	machines.machine.State = models.MachineStateStopped
	router := setupVMRouter(svc)
	router.Patch("/vms/{ref}/cpu", NewVMHandler(svc).UpdateCPU)
	for _, body := range []string{`{"vcpus":1.5}`, `{"vcpus":2,"kind":"pooled"}`, `{}`} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/vms/ready/cpu", strings.NewReader(body)))
		if rec.Code != 400 || machines.machine.CPU.VCPUs != 1 {
			t.Fatalf("bad update %s: status %d, cpu %+v", body, rec.Code, machines.machine.CPU)
		}
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/vms/ready/cpu", strings.NewReader(`{"vcpus":14}`)))
	var cpu models.CPUConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &cpu); err != nil || rec.Code != 200 || cpu.VCPUs != 14 || machines.machine.State != models.MachineStateStopped {
		t.Fatalf("resize = %d %s, %v", rec.Code, rec.Body.String(), err)
	}
}
