package vm

import (
	"fmt"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

type machineCPUSetter interface {
	SetVCPUs(string, int) (models.CPUConfig, error)
}

func (s *Service) SetVCPUs(ref string, count int) (models.CPUConfig, error) {
	record, err := s.getRecord(ref)
	if err != nil {
		return models.CPUConfig{}, err
	}
	setter, ok := s.machines.(machineCPUSetter)
	if !ok {
		return models.CPUConfig{}, fmt.Errorf("machine service does not support vCPU changes")
	}
	cpu, err := setter.SetVCPUs(record.MachineID, count)
	if err != nil {
		return models.CPUConfig{}, fmt.Errorf("resize VM CPU: %w", err)
	}
	return cpu, nil
}
