//go:build system

package systemtest

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func TestVMWeightedCPUResizePreservesDisk(t *testing.T) {
	client := requireClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	imagesBefore := snapshotVMProfileImages(t, client, ctx)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cleanupNewVMProfileImages(t, client, cleanup, imagesBefore)
	})
	name := uniqueName("cpu")
	vm, err := client.createVM(ctx, models.CreateVMRequest{Name: name, Profile: "alpine", MemoryMB: 512, CPU: &models.CPUConfig{Kind: "weighted", Millis: 2000}, Slice: "kilnvmtest.slice", DiskSizeMB: 2048})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := client.deleteVM(cleanup, name); err != nil {
			t.Errorf("delete CPU VM: %v", err)
		}
	})
	if _, err := client.waitForVMState(ctx, name, models.MachineStateRunning); err != nil {
		t.Fatal(err)
	}

	check := func(command, want string) {
		t.Helper()
		result, err := client.execVM(ctx, name, command)
		if err != nil || result.ExitCode != 0 || result.Stdout != want {
			t.Fatalf("guest command %q = %+v, %v, want %q", command, result, err, want)
		}
	}
	check("printf saved > /root/cpu-marker && sync && grep -c ^processor /proc/cpuinfo", "2\n")
	if err := client.stopVM(ctx, name); err != nil {
		t.Fatal(err)
	}
	if _, err := client.waitForVMState(ctx, name, models.MachineStateStopped); err != nil {
		t.Fatal(err)
	}
	var cpu models.CPUConfig
	if err := client.do(ctx, http.MethodPatch, "/vms/"+name+"/cpu", models.UpdateVMCPURequest{VCPUs: 1}, &cpu); err != nil {
		t.Fatal(err)
	}
	if cpu != (models.CPUConfig{Kind: "weighted", VCPUs: 1, Millis: 1000}) {
		t.Fatalf("updated CPU = %+v", cpu)
	}
	var stopped models.VM
	if err := client.do(ctx, http.MethodGet, "/vms/"+name, nil, &stopped); err != nil {
		t.Fatal(err)
	}
	if stopped.State != models.MachineStateStopped || stopped.CPU != cpu || stopped.Slice != vm.Slice || stopped.ID != vm.ID || stopped.MachineID != vm.MachineID || stopped.ImageID != vm.ImageID || stopped.IP != vm.IP {
		t.Fatalf("unexpected VM after resize: %+v", stopped)
	}
	if _, err := client.startVM(ctx, name); err != nil {
		t.Fatal(err)
	}
	if _, err := client.waitForVMState(ctx, name, models.MachineStateRunning); err != nil {
		t.Fatal(err)
	}
	check("grep -c ^processor /proc/cpuinfo && cat /root/cpu-marker", "1\nsaved")
}
