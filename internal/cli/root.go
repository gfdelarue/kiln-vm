package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/gfdelarue/kiln-vm/internal/version"
)

var rootCmd = &cobra.Command{
	Use:     "kiln-vm",
	Short:   "Run persistent microVMs on your own Linux host",
	Version: version.Version,

	SilenceErrors: true,
	SilenceUsage:  true,
}

func legacyCLI() bool {
	return filepath.Base(os.Args[0]) == "kiln"
}

func legacyArgs(args []string) []string {
	if len(args) >= 2 && args[0] == "vm" {
		if args[1] == "open" {
			return append([]string{"shell"}, args[2:]...)
		}
		return args[1:]
	}
	if len(args) >= 2 && args[0] == "host" && args[1] == "doctor" {
		return args[1:]
	}
	return args
}

func Execute() int {
	if legacyCLI() {
		rootCmd.Use = "kiln"
		rootCmd.SetArgs(legacyArgs(os.Args[1:]))
	}
	err := rootCmd.Execute()
	if err == nil {
		return 0
	}
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		return exitErr.Code
	}
	fmt.Fprintln(os.Stderr, "Error:", err)
	return 1
}

func init() {
	rootCmd.AddCommand(loginCmd, tokensCmd, diskCmd, cleanupCmd, doctorCmd)
}
