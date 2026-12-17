package vm

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/models"
)

type domainAdopter interface {
	InspectAdoption(context.Context, models.AdoptVMRequest) (*models.Machine, error)
	ReleaseAdoption(context.Context, string, models.ReleaseVMRequest) error
}

func (s *Service) Adopt(ctx context.Context, req models.AdoptVMRequest) (*models.VM, error) {
	adopter, ok := s.machines.(domainAdopter)
	if !ok {
		return nil, fmt.Errorf("machine service does not support adoption")
	}
	guest, err := adopter.InspectAdoption(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("check adoption: %w", err)
	}
	record := &models.VMRecord{Name: guest.Name, Profile: models.AdoptedProfile}
	record.Power.Policy = defaultPowerPolicy()
	if !req.Check {
		now := time.Now().UTC()
		guest.ID, guest.CreatedAt, guest.UpdatedAt = uuid.NewString(), now, now
		record.ID, record.CreatedAt, record.UpdatedAt = uuid.NewString(), now, now
		record.MachineID = guest.ID
	}
	if err := s.db.RegisterAdoption(record, guest, req.Check); err != nil {
		return nil, fmt.Errorf("adopt VM: %w", err)
	}
	return composeVM(record, guest), nil
}

func (s *Service) Release(ctx context.Context, req models.ReleaseVMRequest) error {
	if req.Name == "" || req.UUID == "" {
		return &apierr.ValidationError{Field: "release", Message: "name and uuid are required"}
	}
	record, err := s.getRecord(req.Name)
	if err != nil {
		return err
	}
	if record.Name != req.Name || record.Profile != models.AdoptedProfile {
		return fmt.Errorf("expected exact name of an adopted VM: %w", apierr.ErrConflict)
	}
	adopter, ok := s.machines.(domainAdopter)
	if !ok {
		return fmt.Errorf("machine service does not support adoption")
	}
	if err := adopter.ReleaseAdoption(ctx, record.MachineID, req); err != nil {
		return fmt.Errorf("release VM: %w", err)
	}
	return nil
}

func adoptedAccessError() error {
	return &apierr.ValidationError{Field: "profile.access", Message: "adopted domains use their existing guest access"}
}
