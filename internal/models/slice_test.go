package models

import (
	"strings"
	"testing"
)

func TestValidateSlice(t *testing.T) {
	for _, tc := range []struct {
		slice, backend, cpuKind string
		wantErr                 string
	}{
		{slice: "", backend: "libvirt-qemu", cpuKind: "pooled"},
		{slice: "ci.slice", backend: "firecracker", cpuKind: "shared"},
		{slice: "ci.slice", backend: "firecracker", cpuKind: ""},
		{slice: "t3-windows.slice", backend: "firecracker", cpuKind: "shared"},
		{slice: "ci.slice", backend: "firecracker", cpuKind: "weighted"},
		{slice: "", backend: "firecracker", cpuKind: "weighted", wantErr: "weighted CPU requires a slice"},
		{slice: "ci.slice", backend: "libvirt-qemu", cpuKind: "weighted", wantErr: "Firecracker backend"},
		{slice: "ci", backend: "firecracker", wantErr: "not a systemd slice name"},
		{slice: "-.slice", backend: "firecracker", wantErr: "not a systemd slice name"},
		{slice: "ci-.slice", backend: "firecracker", wantErr: "not a systemd slice name"},
		{slice: "../ci.slice", backend: "firecracker", wantErr: "not a systemd slice name"},
		{slice: "ci.slice", backend: "libvirt-qemu", wantErr: "Firecracker backend"},
		{slice: "ci.slice", backend: "firecracker", cpuKind: "pooled", wantErr: "shared or weighted CPU, not pooled"},
		{slice: "ci.slice", backend: "firecracker", cpuKind: "dedicated", wantErr: "shared or weighted CPU, not dedicated"},
	} {
		err := ValidateSlice(tc.slice, tc.backend, tc.cpuKind)
		if tc.wantErr == "" && err != nil {
			t.Errorf("ValidateSlice(%q, %q, %q) = %v, want nil", tc.slice, tc.backend, tc.cpuKind, err)
		}
		if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("ValidateSlice(%q, %q, %q) = %v, want error containing %q", tc.slice, tc.backend, tc.cpuKind, err, tc.wantErr)
		}
	}
}
