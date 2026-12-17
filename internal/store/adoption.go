package store

import (
	"fmt"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/models"
)

func (db *DB) RegisterAdoption(vm *models.VMRecord, m *models.Machine, check bool) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin adoption: %w", err)
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRow(`
		SELECT EXISTS(SELECT 1 FROM vms WHERE name = ? OR id = ?)
		    OR EXISTS(SELECT 1 FROM machines WHERE adopted_uuid = ? OR name = ?)`,
		vm.Name, vm.Name, m.AdoptedUUID, vm.Name).Scan(&exists); err != nil {
		return fmt.Errorf("check adoption: %w", err)
	}
	if exists {
		return fmt.Errorf("VM name or domain UUID already registered: %w", apierr.ErrConflict)
	}
	if check {
		return nil
	}
	_, err = tx.Exec(`
		INSERT INTO machines (
			id, name, backend, guest_os, adopted_uuid, image_id, state, vcpus,
			cpu_kind, cpu_millis, memory_mb, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.Name, m.Backend, m.GuestOS, m.AdoptedUUID, m.State, m.VCPUs,
		m.CPU.Kind, m.CPU.Millis, m.MemoryMB, m.CreatedAt, m.UpdatedAt)
	if err != nil {
		return fmt.Errorf("register adopted machine: %w", err)
	}
	_, err = tx.Exec(`
		INSERT INTO vms (id, name, profile, machine_id, image_id, disk_size_mb, created_at, updated_at)
		VALUES (?, ?, ?, ?, NULL, 0, ?, ?)`,
		vm.ID, vm.Name, vm.Profile, m.ID, vm.CreatedAt, vm.UpdatedAt)
	if err != nil {
		return fmt.Errorf("register adopted VM: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit adoption: %w", err)
	}
	return nil
}
