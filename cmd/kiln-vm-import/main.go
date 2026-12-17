package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/gfdelarue/kiln-vm/internal/image"
)

func main() {
	bin, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defaultAgent := filepath.Join(filepath.Dir(bin), "kiln-vm-agent")
	if bin == "/usr/bin/kiln-vm-import" {
		defaultAgent = "/usr/lib/kiln-vm/kiln-vm-agent"
	}
	var opts options
	flag.StringVar(&opts.from, "from", "", "offline Kiln data directory with stopped Linux VMs")
	flag.StringVar(&opts.to, "to", "", "new kiln-vm data directory on the same host")
	flag.StringVar(&opts.agent, "agent", defaultAgent, "Linux guest agent binary")
	flag.BoolVar(&opts.access, "preserve-access", false, "carry over Kiln admin token hashes and expiration dates")
	flag.BoolVar(&opts.check, "check", false, "validate records and paths without copying disks or publishing a directory")
	flag.Parse()
	if flag.NArg() != 0 || opts.from == "" || opts.to == "" {
		flag.Usage()
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	count, err := opts.run(ctx, image.InstallRuntime)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Import failed:", err)
		os.Exit(1)
	}
	if opts.check {
		fmt.Printf("Validated %d stopped VM(s). No disks copied.\n", count)
		return
	}
	fmt.Printf("Imported %d stopped VM(s) into %s. Keep Kiln stopped while kiln-vmd runs.\n", count, opts.to)
}
