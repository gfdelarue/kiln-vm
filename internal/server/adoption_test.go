package server

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/auth"
	"github.com/gfdelarue/kiln-vm/internal/config"
	"github.com/gfdelarue/kiln-vm/internal/machine"
	"github.com/gfdelarue/kiln-vm/internal/maintenance"
	"github.com/gfdelarue/kiln-vm/internal/models"
	"github.com/gfdelarue/kiln-vm/internal/store"
	"github.com/gfdelarue/kiln-vm/internal/vm"
)

func TestAdoptLibvirtDomain(t *testing.T) {
	const id = "14852238-d817-40b1-afa6-5f040ef78a66"
	const adopt = `{"name":"work","uuid":"` + id + `","guest_os":"linux"}`
	const release = `{"name":"work","uuid":"` + id + `"}`
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("DOMAIN_DIR", dir)
	t.Setenv("DOMAIN_UUID", id)
	script := `#!/bin/sh
set -eu
cd "$DOMAIN_DIR"
[ "$LC_ALL" = C ] && [ "$1" = -c ] && [ "$2" = qemu:///system ] && [ "$4" = "$DOMAIN_UUID" ] || exit 1
case "$3" in
dominfo)
    echo "Name: ${DOMAIN_NAME-work}"
    echo "UUID: ${RETURNED_UUID-$DOMAIN_UUID}"
    echo "Persistent: ${PERSISTENT-yes}"
    echo "Autostart: ${AUTOSTART-disable}"
    echo "Autostart Once: ${ONCE-disable}"
    echo "Managed save: ${SAVED-no}"
    echo "CPU(s): ${CPUS-4}"
    echo "Max memory: 1048577 KiB"
    echo "State: $(cat state)"
    ;;
domstate) cat state ;;
start) echo start >>actions; echo running >state ;;
shutdown)
    [ "$5" = --mode ] && [ "$6" = agent,acpi ] || exit 1
    echo shutdown >>actions
    [ -z "${FAIL_SHUTDOWN-}" ] || exit 1
    echo 'shut off' >state
    ;;
*) echo "$3" >>actions; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "virsh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	setState := func(state string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "state"), []byte(state), 0600); err != nil {
			t.Fatal(err)
		}
	}
	setState("shut off")
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := &config.Config{DataDir: dir, LibvirtConnectURI: "qemu:///system", MaxTotalVCPUs: 4}
	mgr := machine.NewManager(cfg, db)
	authService := auth.NewService(db)
	var token string
	if err := authService.Bootstrap(func(value string) error { token = value; return nil }); err != nil {
		t.Fatal(err)
	}
	service := vm.NewService(db, nil, mgr)
	router := chi.NewRouter()
	registerRoutes(router, authService, maintenance.NewService(db), service, nil, nil)
	request := func(method, path, body string, status int) models.VM {
		t.Helper()
		req := httptest.NewRequest(method, "/vms/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s got %d, want %d: %s", method, path, rec.Code, status, rec.Body)
		}
		var response models.VM
		if status == 200 || status == 201 {
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
		}
		return response
	}
	noRecords := func() {
		t.Helper()
		if vms, err := db.ListVMs(); err != nil || len(vms) != 0 {
			t.Fatalf("VMs=%v, err=%v", vms, err)
		}
		if machines, err := db.ListMachines(); err != nil || len(machines) != 0 {
			t.Fatalf("machines=%v, err=%v", machines, err)
		}
	}
	request("POST", "adopt", adopt, 409)
	if _, err := os.Stat(filepath.Join(dir, "actions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected virsh mutation")
	}
	cfg.LibvirtAdoptUUIDs = []string{id}
	for _, bad := range []string{
		strings.Replace(adopt, "work", "kiln-vm-owned", 1),
		strings.Replace(adopt, id, "--help", 1),
		strings.Replace(adopt, "linux", "other", 1),
		strings.Replace(adopt, "}", `,"force":true}`, 1),
	} {
		request("POST", "adopt", bad, 400)
	}
	for key, value := range map[string]string{"DOMAIN_NAME": "other", "RETURNED_UUID": "other", "PERSISTENT": "no", "SAVED": "yes", "AUTOSTART": "enable", "ONCE": "enable", "CPUS": "0"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			request("POST", "adopt", adopt, 409)
		})
	}
	t.Setenv("CPUS", "5")
	request("POST", "adopt", adopt, 409)
	t.Setenv("CPUS", "4")
	setState("running")
	request("POST", "adopt", adopt, 409)
	setState("shut off")
	preview := request("POST", "adopt", strings.Replace(adopt, "}", `,"check":true}`, 1), 200)
	if preview.ID != "" || preview.AdoptedUUID != id || preview.CPU.VCPUs != 4 || preview.MemoryMB != 1025 {
		t.Fatalf("preview=%+v", preview)
	}
	noRecords()
	if _, err := db.Exec(`CREATE TRIGGER fail_registration BEFORE INSERT ON vms BEGIN SELECT RAISE(ABORT, 'test rollback'); END`); err != nil {
		t.Fatal(err)
	}
	request("POST", "adopt", adopt, 500)
	noRecords()
	if _, err := db.Exec("DROP TRIGGER fail_registration"); err != nil {
		t.Fatal(err)
	}
	guest := request("POST", "adopt", adopt, 201)
	if guest.ID == "" || guest.MachineID == "" || guest.AdoptedUUID != id || guest.ImageID != "" || guest.Power.Policy.Mode != "manual" || guest.Backend != "libvirt-qemu" {
		t.Fatalf("guest=%+v", guest)
	}
	request("POST", "adopt", adopt, 409)
	request("POST", "release", strings.Replace(release, id, "wrong", 1), 409)
	request("POST", "release", strings.Replace(release, "work", guest.ID, 1), 409)
	request("DELETE", "work", "", 409)
	request("POST", "work/verify", "{}", 400)
	if err := mgr.Delete(guest.MachineID); !errors.Is(err, apierr.ErrConflict) {
		t.Fatalf("delete=%v", err)
	}
	request("PATCH", "work/power", `{"policy":{"mode":"warm"}}`, 400)
	if _, err := service.Exec(t.Context(), "work", "hostname"); err == nil {
		t.Fatal("adopted VM allowed guest exec")
	}
	t.Setenv("CPUS", "5")
	request("POST", "work/start", "", 409)
	t.Setenv("CPUS", "4")
	t.Setenv("DOMAIN_NAME", "replaced")
	request("POST", "work/start", "", 409)
	if got := request("GET", "work", "", 200); got.State != "error" || got.Error == "" {
		t.Fatalf("identity drift=%+v", got)
	}
	t.Setenv("DOMAIN_NAME", "work")
	if started := request("POST", "work/start", "", 200); started.State != "running" {
		t.Fatalf("start=%+v", started)
	}
	mgr.StopAll()
	mgr.RecoverRunning()
	if restarted := request("GET", "work", "", 200); restarted.State != "running" || restarted.AdoptedUUID != id {
		t.Fatalf("recovery=%+v", restarted)
	}
	request("POST", "release", release, 409)
	t.Setenv("AUTOSTART", "enable")
	request("POST", "work/stop", "", 409)
	t.Setenv("AUTOSTART", "disable")
	t.Setenv("FAIL_SHUTDOWN", "1")
	request("POST", "work/stop", "", 500)
	t.Setenv("FAIL_SHUTDOWN", "")
	request("POST", "work/stop", "", 200)
	request("POST", "release", release, 204)
	noRecords()
	windows := request("POST", "adopt", strings.Replace(adopt, "linux", "windows", 1), 201)
	if windows.GuestOS != "windows" || windows.MachineID == guest.MachineID {
		t.Fatal("re-adoption reused stale identity")
	}
	request("POST", "release", release, 204)
	actions, err := os.ReadFile(filepath.Join(dir, "actions"))
	if err != nil || string(actions) != "start\nshutdown\nshutdown\n" {
		t.Fatalf("virsh actions=%q, err=%v", actions, err)
	}
}
