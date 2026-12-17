package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func newVMCPUCommand() *cobra.Command {
	var count int
	var output bool
	cmd := &cobra.Command{
		Use:   "cpu <name-or-id>",
		Short: "Inspect CPU settings or change a stopped Firecracker VM's vCPU count",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			update := cmd.Flags().Changed("vcpus")
			if update && (count < 1 || count > 32) {
				return fmt.Errorf("--vcpus must be between 1 and 32")
			}
			c, err := NewClientFromConfig()
			if err != nil {
				return err
			}
			path := "/vms/" + args[0]
			var cpu models.CPUConfig
			if update {
				if err := c.Patch(path+"/cpu", models.UpdateVMCPURequest{VCPUs: count}, &cpu); err != nil {
					return err
				}
			} else {
				var vm models.VM
				if err := c.Get(path, &vm); err != nil {
					return err
				}
				cpu = vm.CPU
			}
			if output {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(cpu)
			}
			cmd.Printf("%s: %d vCPUs (%s)", args[0], cpu.VCPUs, cpu.Kind)
			if cpu.Kind == "shared" {
				cmd.Printf(", quota %dm", cpu.Millis)
			}
			if update {
				cmd.Print(" on next start")
			}
			cmd.Println()
			return nil
		},
	}
	cmd.Flags().IntVar(&count, "vcpus", 0, "Set the guest CPU count for the next boot (1 to 32)")
	cmd.Flags().BoolVar(&output, "json", false, "Print JSON output")
	return cmd
}

func init() { rootCmd.AddCommand(newVMCPUCommand()) }
