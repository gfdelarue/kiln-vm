package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gfdelarue/kiln-vm/internal/store"
)

const imageID = "91c127a0-ea29-4863-ad7b-1abcee00775b"
const machineID = "1c8f4459-4784-4c53-8373-b61e7c2aadc0"

func source(t *testing.T, update string) options {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	o := options{from: filepath.Join(parent, "kiln"), to: filepath.Join(parent, "kiln-vm")}
	db, err := store.Open(o.from)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
        ALTER TABLE machines RENAME COLUMN network_index TO public_network_index;
        ALTER TABLE machines RENAME COLUMN network_cidr TO public_network_cidr;
        ALTER TABLE machines RENAME COLUMN netmask TO public_netmask;
        ALTER TABLE machines RENAME COLUMN guest_mac TO public_guest_mac;
        ALTER TABLE machines ADD COLUMN network_id TEXT;
        ALTER TABLE machines ADD COLUMN legacy_public_network_migration_pending INTEGER DEFAULT 0;
        INSERT INTO images(id,name,rootfs_path,created_at) VALUES ('` + imageID + `','base','legacy',CURRENT_TIMESTAMP);
        INSERT INTO machines(id,name,backend,guest_os,image_id,slice,state,vcpus,cpu_kind,cpu_millis,memory_mb,vsock_cid,
            ip,gateway_ip,tap_device,public_network_cidr,public_network_index,public_guest_mac,public_netmask,created_at,updated_at)
          VALUES ('` + machineID + `','ci','firecracker','linux','` + imageID + `','ci.slice','stopped',2,'weighted',2000,512,3,
            '172.16.0.6','172.16.0.5','kiln1','172.16.0.0/16',1,'02:FC:00:00:00:01','255.255.255.252',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
        INSERT INTO vms(id,name,profile,machine_id,image_id,disk_size_mb,power_mode,created_at,updated_at)
          VALUES ('vm','ci','ubuntu','` + machineID + `','` + imageID + `',2048,'always',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
        INSERT INTO tokens(id,name,hash,created_at) VALUES ('id','test','hash',CURRENT_TIMESTAMP);
    ` + update)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(o.from, "kiln-vm.db"), filepath.Join(o.from, "kiln.db")); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"images/" + imageID, "machines/" + machineID} {
		dir := filepath.Join(o.from, rel)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "rootfs.ext4"), []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return o
}

func TestImportKeepsSourceAndPublishesOnlyCompleteCopies(t *testing.T) {
	for _, access := range []bool{false, true} {
		o := source(t, "")
		o.access = access
		calls := 0
		install := func(path, _ string) error {
			calls++
			if _, err := os.Stat(o.to); !os.IsNotExist(err) {
				t.Fatal("published before disks were ready")
			}
			return os.WriteFile(path, []byte("updated"), 0600)
		}
		o.check = true
		if n, err := o.run(t.Context(), install); err != nil || n != 1 || calls != 0 {
			t.Fatalf("check: %d VMs, %d copies, %v", n, calls, err)
		}
		o.check = false
		if n, err := o.run(t.Context(), install); err != nil || n != 1 || calls != 2 {
			t.Fatalf("import: %d VMs, %d copies, %v", n, calls, err)
		}
		if _, err := o.run(t.Context(), install); err == nil {
			t.Fatal("overwrote destination")
		}
		db, err := store.Open(o.to)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		m, err := db.GetMachine(machineID)
		if err != nil || m.TAPDevice != "kv1" || m.IP != "172.16.0.6" || m.CPU.Kind != "weighted" || m.Slice != "ci.slice" {
			t.Fatalf("machine: %+v %v", m, err)
		}
		v, err := db.GetVM("ci")
		if err != nil || v.ID != "vm" || v.Power.Policy.Mode != "always" {
			t.Fatalf("VM: %+v %v", v, err)
		}
		img, err := db.GetImage(imageID)
		if err != nil || img.RootfsPath != filepath.Join(o.to, "images", imageID, "rootfs.ext4") {
			t.Fatalf("image: %+v %v", img, err)
		}
		if n, err := db.TokenCount(); err != nil || (n == 1) != access {
			t.Fatalf("access %v: %d tokens, %v", access, n, err)
		}
		for dir, want := range map[string]string{o.from: "original", o.to: "updated"} {
			data, err := os.ReadFile(filepath.Join(dir, "machines", machineID, "rootfs.ext4"))
			if err != nil || string(data) != want {
				t.Fatalf("%s: expected %s, %v", dir, want, err)
			}
		}
	}
}

func TestImportChecksAndPreservesGuestIdentity(t *testing.T) {
	o := source(t, "")
	key := filepath.Join("machines", machineID, "id_ed25519")
	src := filepath.Join(o.from, key)
	if err := os.Symlink("missing", src); err != nil {
		t.Fatal(err)
	}
	o.check = true
	if _, err := o.run(t.Context(), nil); err == nil {
		t.Fatal("accepted a dangling SSH identity symlink")
	}
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	o.check = false
	if _, err := o.run(t.Context(), func(string, string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(o.to, key)
	if data, err := os.ReadFile(dst); err != nil || string(data) != "fixture" {
		t.Fatalf("identity was not copied: %v", err)
	}
	if info, err := os.Stat(dst); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("expected a private identity file: %v", err)
	}
}

func TestRejectIncompatibleSourceBeforeCopy(t *testing.T) {
	for _, update := range []string{"state='running'", "network_id='private'", "tap_device='other'", "ip='172.16.1.1'", "backend='libvirt'", "legacy_public_network_migration_pending=1"} {
		o := source(t, "UPDATE machines SET "+update)
		if _, err := o.run(t.Context(), func(string, string) error { t.Fatal("copied unsafe source"); return nil }); err == nil {
			t.Errorf("accepted %s", update)
		}
	}
}

func TestImportCleansUpAfterPartialFailure(t *testing.T) {
	o := source(t, "")
	calls := 0
	fail := errors.New("disk full")
	_, err := o.run(t.Context(), func(string, string) error {
		calls++
		if calls == 2 {
			return fail
		}
		return nil
	})
	if !errors.Is(err, fail) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(o.to))
	if err != nil || len(entries) != 1 || entries[0].Name() != "kiln" {
		t.Fatalf("partial import: %v, %v", entries, err)
	}
}
