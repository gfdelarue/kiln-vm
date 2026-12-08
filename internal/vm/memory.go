package vm

import (
	"context"
	"fmt"
	"github.com/gfdelarue/kiln-vm/internal/models"
)

type machineMemoryController interface {
	Memory(context.Context, string, *models.UpdateVMMemoryRequest) (*models.VMMemory, error)
}

func (s *Service) Memory(ctx context.Context, ref string, update *models.UpdateVMMemoryRequest) (*models.VMMemory, error) {
	record, err := s.getRecord(ref)
	if err != nil {
		return nil, err
	}
	controller, ok := s.machines.(machineMemoryController)
	if !ok {
		return nil, fmt.Errorf("machine service does not support memory control")
	}
	result, err := controller.Memory(ctx, record.MachineID, update)
	if err != nil {
		return nil, fmt.Errorf("vm memory: %w", err)
	}
	return result, nil
}
