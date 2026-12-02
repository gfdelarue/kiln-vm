package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func TestVMMemoryCommandSendsUsableTarget(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != "PATCH" || r.URL.Path != "/vms/ci/memory" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		var update models.UpdateVMMemoryRequest
		if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
			t.Error(err)
		}
		if update.TargetMB == nil || *update.TargetMB != 8192 || update.MaximumMB != nil {
			t.Errorf("request %+v", update)
		}
		_ = json.NewEncoder(w).Encode(models.VMMemory{MaximumMB: 32768, TargetMB: 8192, ActualMB: 16384})
	}))
	defer server.Close()
	t.Setenv("KILN_VM_API_URL", server.URL)
	t.Setenv("KILN_VM_TOKEN", "kiln_vm_test_token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	old := vmMemoryCmd.Flags().Lookup("target-mb")
	oldValue, oldChanged := old.Value.String(), old.Changed
	t.Cleanup(func() { _ = old.Value.Set(oldValue); old.Changed = oldChanged })
	if err := vmMemoryCmd.Flags().Set("target-mb", "8192"); err != nil {
		t.Fatal(err)
	}
	if err := vmMemoryCmd.RunE(vmMemoryCmd, []string{"ci"}); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("memory endpoint was not called")
	}
}
