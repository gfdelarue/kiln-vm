//go:build system

package systemtest

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func TestVMMemoryBalloonAndStoppedResize(t *testing.T) {
	client := requireClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	imagesBefore := snapshotVMProfileImages(t, client, ctx)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cleanupNewVMProfileImages(t, client, cleanup, imagesBefore)
	})
	name := uniqueName("memory")
	vm, err := client.createVM(ctx, models.CreateVMRequest{Name: name, Profile: "alpine", MemoryMB: 4096, VCPUs: 1, DiskSizeMB: 2048})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := client.deleteVM(cleanup, name); err != nil {
			t.Errorf("delete memory VM: %v", err)
		}
	})
	if _, err := client.waitForVMState(ctx, name, models.MachineStateRunning); err != nil {
		t.Fatal(err)
	}
	waitMemory := func(target int) models.VMMemory {
		t.Helper()
		deadline := time.Now().Add(45 * time.Second)
		var memory models.VMMemory
		for time.Now().Before(deadline) {
			if err := client.do(ctx, http.MethodGet, "/vms/"+name+"/memory", nil, &memory); err != nil {
				t.Fatal(err)
			}
			if memory.TargetMB == target && memory.ActualMB == target && memory.AvailableMB != nil {
				return memory
			}
			time.Sleep(time.Second)
		}
		t.Fatalf("balloon did not reach %d MiB: %+v", target, memory)
		return memory
	}
	waitMemory(4096)
	result, err := client.execVM(ctx, name, "printf memory-preserved >/root/memory-marker; dd if=/dev/zero of=/root/memory-cache bs=1M count=768; sync")
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("warm memory cache: %v %+v", err, result)
	}
	target := 512
	var memory models.VMMemory
	if err := client.do(ctx, http.MethodPatch, "/vms/"+name+"/memory", models.UpdateVMMemoryRequest{TargetMB: &target}, &memory); err != nil {
		t.Fatal(err)
	}
	waitMemory(target)
	result, err = client.execVM(ctx, name, "cat /root/memory-marker; head -n 3 /proc/meminfo")
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("guest after balloon inflation: %v %+v", err, result)
	}
	t.Logf("ballooned guest: %s", result.Stdout)
	target = 3072
	if err := client.do(ctx, http.MethodPatch, "/vms/"+name+"/memory", models.UpdateVMMemoryRequest{TargetMB: &target}, &memory); err != nil {
		t.Fatal(err)
	}
	waitMemory(target)
	if err := client.stopVM(ctx, name); err != nil {
		t.Fatal(err)
	}
	if _, err := client.waitForVMState(ctx, name, models.MachineStateStopped); err != nil {
		t.Fatal(err)
	}
	maximum := 32768
	if err := client.do(ctx, http.MethodPatch, "/vms/"+name+"/memory", models.UpdateVMMemoryRequest{MaximumMB: &maximum}, &memory); err != nil {
		t.Fatal(err)
	}
	var stopped models.VM
	if err := client.do(ctx, http.MethodGet, "/vms/"+name, nil, &stopped); err != nil {
		t.Fatal(err)
	}
	if stopped.State != models.MachineStateStopped || stopped.MemoryMB != 32768 || stopped.MachineID != vm.MachineID || stopped.ImageID != vm.ImageID {
		t.Fatalf("resize changed VM identity or power: %+v", stopped)
	}
	if _, err := client.startVM(ctx, name); err != nil {
		t.Fatal(err)
	}
	if _, err := client.waitForVMState(ctx, name, models.MachineStateRunning); err != nil {
		t.Fatal(err)
	}
	if got := waitMemory(maximum); got.MaximumMB != maximum {
		t.Fatalf("memory ceiling: %+v", got)
	}
	result, err = client.execVM(ctx, name, "cat /root/memory-marker")
	if err != nil || result.ExitCode != 0 || result.Stdout != "memory-preserved" {
		t.Fatalf("resize lost persistent disk: %v %+v", err, result)
	}
	result, err = client.execVM(ctx, name, "awk '/^MemTotal:/ {print $2}' /proc/meminfo")
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("read guest MemTotal: %v %+v", err, result)
	}
	memTotalKB, err := strconv.Atoi(strings.TrimSpace(result.Stdout))
	if err != nil || memTotalKB < 30*1024*1024 {
		t.Fatalf("guest MemTotal after resize = %q kB, want the 32768 MiB ceiling less kernel overhead", result.Stdout)
	}
	t.Logf("live shrink/grow, 32 GiB ceiling, stopped resize and persistent disk verified for %s", name)
}
