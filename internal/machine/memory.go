package machine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/models"
)

func (m *Manager) Memory(ctx context.Context, id string, update *models.UpdateVMMemoryRequest) (*models.VMMemory, error) {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	machine, err := m.getMachine(id)
	if err != nil {
		return nil, err
	}
	if machine.Backend != firecrackerBackend {
		return nil, &apierr.ValidationError{Field: "memory", Message: "live memory control supports Firecracker only"}
	}
	if update != nil && update.MaximumMB != nil {
		if update.TargetMB != nil {
			return nil, &apierr.ValidationError{Field: "memory", Message: "change maximum and target separately"}
		}
		maximum := *update.MaximumMB
		if maximum < 128 || maximum > 32768 {
			return nil, &apierr.ValidationError{Field: "maximum_mb", Message: "must be between 128 and 32768"}
		}
		if machine.State != models.MachineStateStopped {
			return nil, fmt.Errorf("machine must be stopped to resize memory: %w", apierr.ErrConflict)
		}
		if m.limits.MaxTotalMemoryMB > 0 && maximum > m.limits.MaxTotalMemoryMB {
			return nil, &apierr.ValidationError{Field: "maximum_mb", Message: "exceeds host memory limit"}
		}
		if err := m.db.UpdateMachineMemory(machine.ID, maximum); err != nil {
			return nil, fmt.Errorf("update machine memory: %w", err)
		}
		return &models.VMMemory{MaximumMB: maximum, TargetMB: maximum}, nil
	}
	if machine.State != models.MachineStateRunning {
		return nil, fmt.Errorf("memory control requires a running machine: %w", apierr.ErrConflict)
	}
	if update != nil {
		if update.TargetMB == nil || *update.TargetMB < 128 || *update.TargetMB > machine.MemoryMB {
			return nil, &apierr.ValidationError{Field: "target_mb", Message: "must be between 128 and the configured maximum"}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	socket := filepath.Join(m.cfg.DataDir, "machines", machine.ID, "firecracker.sock")
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	var stats struct {
		Target    *int    `json:"target_mib"`
		Actual    *int    `json:"actual_mib"`
		Available *uint64 `json:"available_memory"`
	}
	if err := balloonRequest(ctx, client, http.MethodGet, "/balloon/statistics", nil, &stats); err != nil {
		return nil, fmt.Errorf("read balloon statistics: %w", err)
	}
	if stats.Target == nil || stats.Actual == nil || *stats.Target < 0 || *stats.Target > machine.MemoryMB || *stats.Actual < 0 || *stats.Actual > machine.MemoryMB {
		return nil, fmt.Errorf("invalid balloon statistics")
	}
	target := machine.MemoryMB - *stats.Target
	if update != nil {
		payload, err := json.Marshal(map[string]int{"amount_mib": machine.MemoryMB - *update.TargetMB})
		if err != nil {
			return nil, fmt.Errorf("encode balloon target: %w", err)
		}
		if err := balloonRequest(ctx, client, http.MethodPatch, "/balloon", payload, nil); err != nil {
			return nil, fmt.Errorf("set balloon target: %w", err)
		}
		target = *update.TargetMB
	}
	result := &models.VMMemory{MaximumMB: machine.MemoryMB, TargetMB: target, ActualMB: machine.MemoryMB - *stats.Actual}
	if stats.Available != nil {
		available := int(*stats.Available / (1024 * 1024))
		result.AvailableMB = &available
	}
	return result, nil
}

func balloonRequest(ctx context.Context, client *http.Client, method, path string, payload []byte, result any) error {
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("create balloon request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("balloon request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		var fault struct {
			Message string `json:"fault_message"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&fault) == nil && fault.Message != "" {
			return fmt.Errorf("firecracker returned HTTP %d: %s", resp.StatusCode, fault.Message)
		}
		return fmt.Errorf("firecracker returned HTTP %d", resp.StatusCode)
	}
	if result != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(result); err != nil {
			return fmt.Errorf("decode balloon response: %w", err)
		}
	}
	return nil
}
