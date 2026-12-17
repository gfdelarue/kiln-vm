package machine

import (
	"fmt"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/models"
)

func (m *Manager) SetVCPUs(id string, count int) (models.CPUConfig, error) {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	machine, err := m.getMachine(id)
	if err != nil {
		return models.CPUConfig{}, err
	}
	if machine.Backend != firecrackerBackend {
		return models.CPUConfig{}, &apierr.ValidationError{Field: "vcpus", Message: "resizing requires Firecracker"}
	}
	if machine.State != models.MachineStateStopped {
		return models.CPUConfig{}, fmt.Errorf("stop the VM before changing its vCPU count: %w", apierr.ErrConflict)
	}
	if count < 1 || count > 32 {
		return models.CPUConfig{}, &apierr.ValidationError{Field: "vcpus", Message: "must be between 1 and 32"}
	}
	cpu := machine.CPU
	cpu.VCPUs = count
	if borrowsIdleCPU(cpu.Kind) {
		cpu.Millis = count * 1000
	}
	req := &models.CreateMachineRequest{Backend: machine.Backend, CPU: &cpu}
	if err := normalizeCreateRequestCPU(req); err != nil {
		return models.CPUConfig{}, err
	}
	if err := models.ValidateSlice(machine.Slice, machine.Backend, cpu.Kind); err != nil {
		return models.CPUConfig{}, &apierr.ValidationError{Field: "slice", Message: err.Error(), Cause: err}
	}
	if err := checkCPULimits(req, m.limits); err != nil {
		return models.CPUConfig{}, err
	}
	if err := m.db.UpdateMachineCPU(machine.ID, cpu); err != nil {
		return models.CPUConfig{}, fmt.Errorf("update machine CPU: %w", err)
	}
	return cpu, nil
}
