package cli

import (
	"encoding/json"
	"fmt"
	"github.com/gfdelarue/kiln-vm/internal/models"
	"github.com/spf13/cobra"
	"os"
)

var vmMemoryCmd = &cobra.Command{
	Use:   "memory <name-or-id>",
	Short: "Inspect or adjust Firecracker memory without waking the VM",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := NewClientFromConfig()
		if err != nil {
			return err
		}
		var result models.VMMemory
		var update models.UpdateVMMemoryRequest
		if cmd.Flags().Changed("maximum-mb") {
			value, _ := cmd.Flags().GetInt("maximum-mb")
			update.MaximumMB = &value
		}
		if cmd.Flags().Changed("target-mb") {
			value, _ := cmd.Flags().GetInt("target-mb")
			update.TargetMB = &value
		}
		path := "/vms/" + args[0] + "/memory"
		if update.MaximumMB != nil || update.TargetMB != nil {
			err = c.Patch(path, &update, &result)
		} else {
			err = c.Get(path, &result)
		}
		if err != nil {
			return err
		}
		output, _ := cmd.Flags().GetBool("json")
		if output {
			return json.NewEncoder(os.Stdout).Encode(result)
		}
		fmt.Printf("Maximum: %d MiB, target: %d MiB, actual: %d MiB\n", result.MaximumMB, result.TargetMB, result.ActualMB)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(vmMemoryCmd)
	vmMemoryCmd.Flags().Int("maximum-mb", 0, "Change the boot memory ceiling of a stopped VM, in MiB")
	vmMemoryCmd.Flags().Int("target-mb", 0, "Request usable guest memory through the balloon, in MiB")
	vmMemoryCmd.Flags().Bool("json", false, "Print JSON output")
}
