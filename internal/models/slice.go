package models

import (
	"fmt"
	"regexp"
)

var sliceNamePattern = regexp.MustCompile(`^[A-Za-z0-9_]+(-[A-Za-z0-9_]+)*\.slice$`)

func ValidateSlice(slice, backend, cpuKind string) error {
	if slice == "" {
		if cpuKind == "weighted" {
			return fmt.Errorf("weighted CPU requires a slice")
		}
		return nil
	}
	if len(slice) > 255 || !sliceNamePattern.MatchString(slice) {
		return fmt.Errorf("%q is not a systemd slice name such as ci.slice", slice)
	}
	if backend != "firecracker" {
		return fmt.Errorf("a slice requires the Firecracker backend")
	}
	if cpuKind != "" && cpuKind != "shared" && cpuKind != "weighted" {
		return fmt.Errorf("a slice requires shared or weighted CPU, not %s", cpuKind)
	}
	return nil
}
