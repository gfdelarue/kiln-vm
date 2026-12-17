package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gfdelarue/kiln-vm/internal/models"
)

func TestAdoptAndReleaseCommands(t *testing.T) {
	const id = "012c16ca-44d9-414e-901b-d4e4280f59a4"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /vms/adopt":
			var req models.AdoptVMRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name != "work" || req.UUID != id || req.GuestOS != "windows" || !req.Check {
				t.Errorf("adopt=%+v, %v", req, err)
			}
			_, _ = w.Write([]byte(`{"name":"work","adopted_uuid":"` + id + `","guest_os":"windows","cpu":{"vcpus":2}}`))
		case "POST /vms/release":
			var req models.ReleaseVMRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name != "work" || req.UUID != id {
				t.Errorf("release=%+v, %v", req, err)
			}
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	t.Setenv("KILN_VM_API_URL", server.URL)
	t.Setenv("KILN_VM_TOKEN", "test")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var output bytes.Buffer
	check := newAdoptCommand()
	check.SetArgs([]string{"work", "--uuid", id, "--os", "windows", "--check"})
	check.SetOut(&output)
	if err := check.Execute(); err != nil || !strings.Contains(output.String(), "Can adopt work ("+id) {
		t.Fatalf("check=%q, %v", output.String(), err)
	}
	output.Reset()
	release := newReleaseCommand()
	release.SetArgs([]string{"work", "--uuid", id})
	release.SetOut(&output)
	if err := release.Execute(); err != nil || !strings.Contains(output.String(), "Released work") {
		t.Fatalf("release=%q, %v", output.String(), err)
	}
}
