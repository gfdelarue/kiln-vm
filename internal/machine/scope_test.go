package machine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/models"
)

func TestFirecrackerCommandRunsInScopeOnlyWithSlice(t *testing.T) {
	machine := &models.Machine{ID: "m-1", VCPUs: 2, CPU: models.CPUConfig{Kind: "shared", Millis: 1500, VCPUs: 2}}
	cmd := firecrackerCommand(context.Background(), machine, "kiln-vm-m-1.scope", "/bin/firecracker", "--api-sock", "/run/fc.sock")
	if !slices.Equal(cmd.Args, []string{"/bin/firecracker", "--api-sock", "/run/fc.sock"}) {
		t.Fatalf("args without slice = %q", cmd.Args)
	}

	machine.Slice = "ci.slice"
	cmd = firecrackerCommand(context.Background(), machine, "kiln-vm-m-1.scope", "/bin/firecracker", "--api-sock", "/run/fc.sock")
	want := []string{
		"systemd-run", "--scope", "--quiet", "--collect", "--expand-environment=no",
		"--slice=ci.slice", "--unit=kiln-vm-m-1.scope", "--property=CPUQuota=150.0%",
		"--property=MemoryAccounting=yes", "--property=IOAccounting=yes",
		"--", "/bin/firecracker", "--api-sock", "/run/fc.sock",
	}
	if !slices.Equal(cmd.Args, want) {
		t.Fatalf("args with slice = %q, want %q", cmd.Args, want)
	}

	machine.CPU.Millis = 0
	cmd = firecrackerCommand(context.Background(), machine, "kiln-vm-m-1.scope", "/bin/firecracker")
	if !slices.Contains(cmd.Args, "--property=CPUQuota=200.0%") {
		t.Fatalf("args without CPU millis = %q, want the vCPU count as quota", cmd.Args)
	}
}

func TestFirecrackerCommandGivesWeightedScopeNoQuota(t *testing.T) {
	machine := &models.Machine{ID: "m-1", Slice: "ci.slice", VCPUs: 24, CPU: models.CPUConfig{Kind: "weighted", Millis: 24000, VCPUs: 24}}
	cmd := firecrackerCommand(context.Background(), machine, "kiln-vm-m-1.scope", "/bin/firecracker")
	want := []string{
		"systemd-run", "--scope", "--quiet", "--collect", "--expand-environment=no",
		"--slice=ci.slice", "--unit=kiln-vm-m-1.scope", "--property=CPUWeight=100",
		"--property=MemoryAccounting=yes", "--property=IOAccounting=yes",
		"--", "/bin/firecracker",
	}
	if !slices.Equal(cmd.Args, want) {
		t.Fatalf("args = %q, want %q", cmd.Args, want)
	}
}

func TestSetSliceKeepsWeightedMachineInASlice(t *testing.T) {
	machine := canonicalLifecycleMachine(t, "weighted-machine", models.MachineStateStopped)
	machine.VCPUs = 2
	machine.CPU = models.CPUConfig{Kind: "weighted", Millis: 2000, VCPUs: 2}
	store := newLifecycleContractStore(machine)
	manager := newLifecycleContractManager(t, store, nil)

	got, err := manager.SetSlice(machine.ID, "ci.slice")
	if err != nil {
		t.Fatalf("SetSlice: %v", err)
	}
	if got.Slice != "ci.slice" {
		t.Fatalf("slice = %q, want ci.slice", got.Slice)
	}
	_, err = manager.SetSlice(machine.ID, "")
	if !errors.Is(err, apierr.ErrValidation) || !strings.Contains(err.Error(), "weighted CPU requires a slice") {
		t.Fatalf("SetSlice clear error = %v, want weighted slice requirement", err)
	}
}

func TestSetSliceValidatesAndPersists(t *testing.T) {
	machine := canonicalLifecycleMachine(t, "slice-machine", models.MachineStateStopped)
	store := newLifecycleContractStore(machine)
	manager := newLifecycleContractManager(t, store, nil)

	got, err := manager.SetSlice(machine.ID, "ci.slice")
	if err != nil {
		t.Fatalf("SetSlice: %v", err)
	}
	if got.Slice != "ci.slice" {
		t.Fatalf("slice = %q, want ci.slice", got.Slice)
	}

	_, err = manager.SetSlice(machine.ID, "ci")
	if !errors.Is(err, apierr.ErrValidation) || !strings.Contains(err.Error(), "slice") {
		t.Fatalf("SetSlice(ci) error = %v, want slice validation", err)
	}

	got, err = manager.SetSlice(machine.ID, "")
	if err != nil {
		t.Fatalf("SetSlice clear: %v", err)
	}
	if got.Slice != "" {
		t.Fatalf("slice after clear = %q", got.Slice)
	}
}
