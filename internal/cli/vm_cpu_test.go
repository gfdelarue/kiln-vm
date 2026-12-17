package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func TestVMCPUCommand(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "PATCH /vms/ci/cpu":
			var update models.UpdateVMCPURequest
			if err := json.NewDecoder(r.Body).Decode(&update); err != nil || update.VCPUs != 14 {
				t.Errorf("request = %+v, %v", update, err)
			}
			_, _ = w.Write([]byte(`{"kind":"weighted","vcpus":14,"millis":14000}`))
		case "GET /vms/ci":
			_, _ = w.Write([]byte(`{"cpu":{"kind":"weighted","vcpus":24,"millis":24000}}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	t.Setenv("KILN_VM_API_URL", server.URL)
	t.Setenv("KILN_VM_TOKEN", "test")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"ci", "--json"}, 24},
		{[]string{"ci", "--vcpus", "14", "--json"}, 14},
	} {
		cmd := newVMCPUCommand()
		cmd.SetArgs(tc.args)
		var out bytes.Buffer
		cmd.SetOut(&out)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		var cpu models.CPUConfig
		if err := json.Unmarshal(out.Bytes(), &cpu); err != nil || cpu.Kind != "weighted" || cpu.VCPUs != tc.want || cpu.Millis != tc.want*1000 {
			t.Fatalf("output = %q, %v", out.String(), err)
		}
	}
}
