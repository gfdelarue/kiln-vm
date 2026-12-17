package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func vmDiskSize(vm models.VM) string {
	if vm.AdoptedUUID != "" {
		return "external"
	}
	return fmt.Sprintf("%dMB", vm.DiskSizeMB)
}

func newAdoptCommand() *cobra.Command {
	var req models.AdoptVMRequest
	var output bool
	cmd := &cobra.Command{
		Use:   "adopt <domain-name>",
		Short: "Manage power for an existing stopped libvirt domain",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req.Name = args[0]
			c, err := NewClientFromConfig()
			if err != nil {
				return err
			}
			var vm models.VM
			if err := c.Post("/vms/adopt", req, &vm); err != nil {
				return err
			}
			if output {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(vm)
			}
			action := "Adopted"
			if req.Check {
				action = "Can adopt"
			}
			cmd.Printf("%s %s (%s, %s, vCPUs %d, %d MiB). Disks stay in libvirt.\n",
				action, vm.Name, vm.AdoptedUUID, vm.GuestOS, vm.CPU.VCPUs, vm.MemoryMB)
			return nil
		},
	}
	cmd.Flags().StringVar(&req.UUID, "uuid", "", "Full libvirt domain UUID")
	cmd.Flags().StringVar(&req.GuestOS, "os", "", "Installed guest OS (linux or windows)")
	cmd.Flags().BoolVar(&req.Check, "check", false, "Check eligibility without registering the VM")
	cmd.Flags().BoolVar(&output, "json", false, "Print JSON output")
	_ = cmd.MarkFlagRequired("uuid")
	_ = cmd.MarkFlagRequired("os")
	return cmd
}

func newReleaseCommand() *cobra.Command {
	var req models.ReleaseVMRequest
	cmd := &cobra.Command{
		Use:   "release <domain-name>",
		Short: "Forget a stopped adopted domain and keep its libvirt definition and disks",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req.Name = args[0]
			c, err := NewClientFromConfig()
			if err != nil {
				return err
			}
			if err := c.Post("/vms/release", req, nil); err != nil {
				return err
			}
			cmd.Printf("Released %s. The libvirt definition and disks are intact.\n", req.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&req.UUID, "uuid", "", "Full libvirt domain UUID")
	_ = cmd.MarkFlagRequired("uuid")
	return cmd
}

func init() { rootCmd.AddCommand(newAdoptCommand(), newReleaseCommand()) }
