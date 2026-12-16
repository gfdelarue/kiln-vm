package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gfdelarue/kiln-vm/internal/version"
)

func TestRootVersionFlagPrintsTheVersion(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	rootCmd.SetArgs([]string{"--version"})
	rootCmd.SetOut(&stdout)
	rootCmd.SetErr(&stderr)
	t.Cleanup(func() {
		rootCmd.SetArgs(nil)
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
	})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute --version: %v", err)
	}

	output := stdout.String()
	if stderr.String() != "" {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
	if !strings.Contains(output, "kiln-vm version "+version.Version) {
		t.Fatalf("version output = %q, want kiln-vm version %s", output, version.Version)
	}
}

func TestKilnCompatibility(t *testing.T) {
	isolateCLIConfig(t)
	original := os.Args
	t.Cleanup(func() { os.Args = original })
	t.Setenv("KILN_API_URL", "http://127.0.0.1:1234")
	t.Setenv("KILN_TOKEN", "legacy")
	t.Setenv("KILN_VM_TOKEN", "native")
	unsetEnvForTest(t, "KILN_ALLOW_INSECURE_HTTP")
	os.Args = []string{"/bin/kiln"}
	cfg, err := LoadConfig()
	if err != nil || cfg.Token != "legacy" || cfg.APIURL != "http://127.0.0.1:1234" || filepath.Base(configDir()) != "kiln" {
		t.Fatalf("legacy configuration was not selected: %v", err)
	}
	for input, want := range map[string]string{
		"vm open dev": "shell dev", "vm exec dev -- id": "exec dev -- id",
		"host doctor --json": "doctor --json", "node health --json": "node health --json",
	} {
		if got := strings.Join(legacyArgs(strings.Fields(input)), " "); got != want {
			t.Errorf("%q became %q, want %q", input, got, want)
		}
	}
	os.Args = []string{"/bin/kiln-vm"}
	cfg, err = LoadConfig()
	if err != nil || cfg.Token != "native" || cfg.APIURL != "" || filepath.Base(configDir()) != "kiln-vm" {
		t.Fatalf("native configuration was not isolated: %v", err)
	}
}

func TestGuestCommandSeparator(t *testing.T) {
	for input, want := range map[string]string{
		"-- id": "id", "sh -c -- id": "sh -c -- id", "-- --": "--", "-- cat -- -": "cat -- -",
	} {
		got, err := execArgs(strings.Fields(input))
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%q became %q: %v", input, got, err)
		}
	}
	if _, err := execArgs([]string{"--"}); err == nil {
		t.Fatal("accepted a separator without a command")
	}
}
