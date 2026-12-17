package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/gfdelarue/kiln-vm/internal/hostfs"
	"github.com/gfdelarue/kiln-vm/internal/machine"
	"github.com/gfdelarue/kiln-vm/internal/models"
	"github.com/gfdelarue/kiln-vm/internal/store"
)

type options struct {
	from, to, agent string
	access, check   bool
}

func (o options) run(ctx context.Context, install func(string, string) error) (int, error) {
	if !filepath.IsAbs(o.from) || !filepath.IsAbs(o.to) {
		return 0, errors.New("--from and --to must be absolute paths")
	}
	var err error
	if o.from, err = filepath.EvalSymlinks(o.from); err != nil {
		return 0, fmt.Errorf("resolve Kiln directory: %w", err)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(o.to))
	if err != nil {
		return 0, fmt.Errorf("resolve destination parent: %w", err)
	}
	o.to = filepath.Join(parent, filepath.Base(o.to))
	if rel, err := filepath.Rel(o.from, o.to); err != nil || filepath.IsLocal(rel) {
		return 0, errors.New("choose a destination outside the Kiln data directory")
	}
	if _, err := os.Lstat(o.to); !os.IsNotExist(err) {
		return 0, fmt.Errorf("destination must not exist: %s", o.to)
	}
	if err := o.offline(); err != nil {
		return 0, err
	}
	stage, err := os.MkdirTemp(parent, ".kiln-vm-import-*")
	if err != nil {
		return 0, fmt.Errorf("create staging directory: %w", err)
	}
	defer os.RemoveAll(stage)
	db, err := store.Open(stage)
	if err != nil {
		return 0, fmt.Errorf("create destination database: %w", err)
	}
	count, err := o.populate(ctx, db, stage, install)
	if err = errors.Join(err, db.Close()); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, fmt.Errorf("finish import: %w", err)
	}
	if !o.check {
		if err := o.offline(); err != nil {
			return 0, err
		}
		if err := unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, o.to, unix.RENAME_NOREPLACE); err != nil {
			return 0, fmt.Errorf("publish %s: %w", o.to, err)
		}
	}
	return count, nil
}

func regular(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("expected a non-empty regular file: %s", path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("resolve file: %w", err)
	}
	if path != resolved {
		return fmt.Errorf("unexpected symlink in path: %s", path)
	}
	return nil
}

func (o options) offline() error {
	path := filepath.Join(o.from, "kiln.db")
	if err := regular(path); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			return fmt.Errorf("found %s%s, stop kilnd cleanly before importing", path, suffix)
		}
	}
	return nil
}

func (o options) populate(ctx context.Context, db *store.DB, stage string, install func(string, string) error) (int, error) {
	source := url.URL{Scheme: "file", Path: filepath.Join(o.from, "kiln.db"), RawQuery: "mode=ro&immutable=1"}
	if _, err := db.ExecContext(ctx, "ATTACH DATABASE ? AS old", source.String()); err != nil {
		return 0, fmt.Errorf("open Kiln database: %w", err)
	}
	if err := o.records(ctx, db); err != nil {
		return 0, fmt.Errorf("read Kiln records: %w", err)
	}
	machines, err := db.ListMachines()
	if err != nil {
		return 0, fmt.Errorf("list imported machines: %w", err)
	}
	if len(machines) == 0 {
		return 0, errors.New("no stopped VMs to import")
	}
	images, err := db.ListImages()
	if err != nil {
		return 0, fmt.Errorf("list base images: %w", err)
	}
	var disks []string
	for _, img := range images {
		if !canonicalID(img.ID) {
			return 0, fmt.Errorf("invalid image ID %q", img.ID)
		}
		disks = append(disks, filepath.Join("images", img.ID, "rootfs.ext4"))
	}
	indexes := make(map[uint32]bool)
	var identities []string
	for _, m := range machines {
		if err := validateMachine(m); err != nil {
			return 0, fmt.Errorf("VM %q: %w", m.Name, err)
		}
		if indexes[m.NetworkIndex] || m.NetworkCIDR != machines[0].NetworkCIDR {
			return 0, errors.New("VM addresses must use unique indexes on a single bridge CIDR")
		}
		indexes[m.NetworkIndex] = true
		disks = append(disks, filepath.Join("machines", m.ID, "rootfs.ext4"))
		key := filepath.Join("machines", m.ID, "id_ed25519")
		if err := regular(filepath.Join(o.from, key)); err == nil {
			identities = append(identities, key)
		} else if !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
	}
	for _, rel := range disks {
		if err := regular(filepath.Join(o.from, rel)); err != nil {
			return 0, err
		}
	}
	if o.check {
		return len(machines), nil
	}
	for _, rel := range disks {
		if err := ctx.Err(); err != nil {
			return 0, fmt.Errorf("copy disks: %w", err)
		}
		dst := filepath.Join(stage, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0750); err != nil {
			return 0, fmt.Errorf("create disk directory: %w", err)
		}
		if err := hostfs.CopyFilePreserveSparse(ctx, filepath.Join(o.from, rel), dst, 0600); err != nil {
			return 0, fmt.Errorf("copy %s: %w", rel, err)
		}
		if err := install(dst, o.agent); err != nil {
			return 0, fmt.Errorf("install guest runtime in %s: %w", rel, err)
		}
	}
	for _, rel := range identities {
		if err := hostfs.CopyFilePreserveSparse(ctx, filepath.Join(o.from, rel), filepath.Join(stage, rel), 0600); err != nil {
			return 0, fmt.Errorf("copy guest SSH identity: %w", err)
		}
	}
	return len(machines), nil
}

func canonicalID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}

func validateMachine(m models.Machine) error {
	if !canonicalID(m.ID) || m.State != models.MachineStateStopped || m.Backend != "firecracker" || m.GuestOS != "linux" {
		return errors.New("expected a stopped Firecracker Linux VM with a valid machine ID")
	}
	if err := models.ValidateSlice(m.Slice, m.Backend, m.CPU.Kind); err != nil {
		return fmt.Errorf("validate slice: %w", err)
	}
	plan, err := machine.NewNetworkManagerWithDNSDataDir(m.NetworkCIDR, m.NetworkIndex, nil, "").Plan(m.ID)
	if err != nil {
		return fmt.Errorf("plan network: %w", err)
	}
	if plan.TAPDevice != m.TAPDevice || plan.GuestIP != m.IP || plan.GatewayIP != m.GatewayIP || plan.Mask != m.Netmask || !strings.EqualFold(plan.GuestMAC, m.GuestMAC) || plan.BaseCIDR != m.NetworkCIDR {
		return errors.New("inconsistent public network allocation")
	}
	return nil
}

func (o options) records(ctx context.Context, db *store.DB) error {
	var expires time.Time
	err := db.QueryRowContext(ctx, "SELECT expires_at FROM old.maintenance_lease WHERE slot=1").Scan(&expires)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("read maintenance lease: %w", err)
	}
	if time.Now().Before(expires) {
		return errors.New("release the Kiln maintenance lease or wait for expiry")
	}
	var invalid int
	err = db.QueryRowContext(ctx, `SELECT count(*) FROM old.machines m LEFT JOIN old.vms v ON v.machine_id=m.id
        WHERE v.id IS NULL OR v.image_id<>m.image_id OR coalesce(m.network_id,'')<>'' OR m.legacy_public_network_migration_pending<>0
        OR m.tap_device<>('kiln'||m.public_network_index) OR v.power_mode NOT IN ('manual','always','warm','on_demand')`).Scan(&invalid)
	if err != nil {
		return fmt.Errorf("check machine ownership: %w", err)
	}
	if invalid > 0 {
		return fmt.Errorf("%d incompatible machine(s), check VM ownership, network and power policy", invalid)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO main.images (id,name,tag,boot_mode,size_mb,rootfs_path,created_at)
        SELECT id,name,tag,boot_mode,size_mb,?||'/images/'||id||'/rootfs.ext4',created_at FROM old.images
        WHERE id IN (SELECT image_id FROM old.vms)`, o.to); err != nil {
		return fmt.Errorf("import images: %w", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO main.machines
        (id,name,backend,guest_os,image_id,network_policy,slice,state,vcpus,cpu_kind,cpu_millis,memory_mb,vsock_cid,
        ip,gateway_ip,tap_device,network_cidr,network_index,guest_mac,netmask,created_at,updated_at)
        SELECT id,name,backend,guest_os,image_id,network_policy,slice,state,vcpus,cpu_kind,cpu_millis,memory_mb,vsock_cid,
        ip,gateway_ip,'kv'||public_network_index,public_network_cidr,public_network_index,public_guest_mac,public_netmask,created_at,updated_at
        FROM old.machines`); err != nil {
		return fmt.Errorf("import machines: %w", err)
	}
	const fields = `id,name,profile,machine_id,image_id,disk_size_mb,power_mode,power_idle_timeout_seconds,
        power_last_activity_at,power_last_started_at,power_last_stopped_at,power_stop_reason,created_at,updated_at`
	if _, err := db.ExecContext(ctx, "INSERT INTO main.vms ("+fields+") SELECT "+fields+" FROM old.vms"); err != nil {
		return fmt.Errorf("import VMs: %w", err)
	}
	if o.access {
		_, err = db.ExecContext(ctx, `INSERT INTO main.tokens (id,name,hash,created_at,expires_at)
            SELECT id,name,hash,created_at,expires_at FROM old.tokens`)
		if err != nil {
			return fmt.Errorf("import admin tokens: %w", err)
		}
	}
	return nil
}
