package machine

import (
	"errors"
	"testing"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/models"
)

func TestSetVCPUsPreservesSchedulingPolicy(t *testing.T) {
	for _, tc := range []struct {
		kind, slice   string
		before, after int
	}{
		{"weighted", "ci.slice", 24000, 14000},
		{"pooled", "", 24000, 14000},
		{"shared", "ci.slice", 1500, 1500},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			guest := canonicalLifecycleMachine(t, "cpu-machine", models.MachineStateStopped)
			guest.Slice = tc.slice
			guest.CPU = models.CPUConfig{Kind: tc.kind, VCPUs: 24, Millis: tc.before}
			guest.VCPUs = 24
			db := newLifecycleContractStore(guest)
			mgr := newLifecycleContractManager(t, db, nil)
			mgr.limits = ResourceLimits{HostCPUs: 24, PooledCPUs: 24}
			got, err := mgr.SetVCPUs(guest.ID, 14)
			want := models.CPUConfig{Kind: tc.kind, VCPUs: 14, Millis: tc.after}
			if err != nil || got != want {
				t.Fatalf("resize = %+v, %v, want %+v", got, err, want)
			}
			stored, err := db.GetMachine(guest.ID)
			if err != nil || stored.Slice != tc.slice || stored.CPU != want || stored.VCPUs != 14 || stored.State != models.MachineStateStopped {
				t.Fatalf("stored machine = %+v, %v", stored, err)
			}
		})
	}
}

func TestSetVCPUsRejectsInvalidChanges(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		count      int
		state      models.MachineState
		want       error
	}{
		{"running", "shared", 2, models.MachineStateRunning, apierr.ErrConflict},
		{"starting", "shared", 2, models.MachineStateCreating, apierr.ErrConflict},
		{"stopping", "shared", 2, models.MachineStateStopping, apierr.ErrConflict},
		{"zero", "shared", 0, models.MachineStateStopped, apierr.ErrValidation},
		{"oversize", "shared", 33, models.MachineStateStopped, apierr.ErrValidation},
		{"pool limit", "pooled", 3, models.MachineStateStopped, apierr.ErrValidation},
		{"host limit", "weighted", 5, models.MachineStateStopped, apierr.ErrValidation},
		{"libvirt", "shared", 2, models.MachineStateStopped, apierr.ErrValidation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guest := canonicalLifecycleMachine(t, "cpu-machine", tc.state)
			guest.CPU.Kind = tc.kind
			if tc.kind == "weighted" {
				guest.Slice = "ci.slice"
			}
			if tc.name == "libvirt" {
				guest.Backend = libvirtBackend
			}
			before := guest.CPU
			db := newLifecycleContractStore(guest)
			mgr := newLifecycleContractManager(t, db, nil)
			mgr.limits = ResourceLimits{HostCPUs: 4, PooledCPUs: 2}
			if _, err := mgr.SetVCPUs(guest.ID, tc.count); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			stored, err := db.GetMachine(guest.ID)
			if err != nil || stored.CPU != before || stored.VCPUs != 1 || stored.State != tc.state {
				t.Fatalf("unexpected machine change: %+v, %v", stored, err)
			}
		})
	}
}
