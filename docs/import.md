# Move stopped Kiln VMs to kiln-vm

`kiln-vm-import` copies persistent Linux VMs from a Kiln data directory
into a **new** kiln-vm data directory. Run it as root on the same host.
It mounts the copies to install the new guest runtime. Only import trusted
guest disks and keep the source offline until you finish or roll back.

The importer supports the public IPv4 network with one /30 per Firecracker
guest. It rejects running guests, private networks, incomplete network
migrations, libvirt guests, machines without a VM and active maintenance
leases. [Adopt external libvirt domains](adoption.md) after the import.
The importer leaves
unused base images, build caches, logs and runtime sockets behind.

## Prepare the host

1. Back up the source. Record `kiln vm list --json`, the host bridge CIDR,
   VM resource limits, slice settings, and any firewall or relay rules tied
   to guest interfaces. Have enough space for the VM disks and their base
   images. The copy uses reflinks where available and preserves sparse files.
2. Prepare the new service with a separate data path. Use the same bridge
   CIDR, CPU pool, resource limits and API address if clients will keep their
   URLs. Change the daemon environment prefix from `KILN_` to `KILN_VM_`.
   Remove Kiln deployment and private-network settings. For NixOS, use
   `nixosModules.kiln-vmd`, `services.kiln-vmd` and `kiln-vm.firecracker.enable`.
   The daemon package includes the importer and guest agent.
3. Pause schedulers, drain work, release maintenance leases and stop the VMs.
   Confirm that every guest is stopped, then stop `kilnd.service`. Keep both
   services disabled during the copy. If SQLite has left a journal or WAL,
   recover the source with its original daemon and shut it down cleanly.
   Never delete a journal to force an import.

## Check and copy

The destination must be absent. Run the check before enabling the new
service or creating its state directory. The check validates the database
and disk paths. It does not mount the disks or test available disk space.

```sh
sudo kiln-vm-import --from /var/lib/kiln --to /var/lib/kiln-vm --check
sudo kiln-vm-import --from /var/lib/kiln --to /var/lib/kiln-vm
```

The second command installs a fresh runtime in each copy, then publishes the
directory in one rename. Use `--agent /path/to/kiln-vm-agent` when running
from a custom build. The agent must be a static Linux binary for the guest
architecture.

By default, kiln-vmd creates a new bootstrap credential. Add
`--preserve-access` to the copy command only when every existing Kiln
administrator should keep access. This copies the token hashes and expiration
dates. Keep a working admin credential available because a database with
token records suppresses bootstrap.

## Switch and verify

The new daemon preserves VM and machine IDs, addresses, MACs, CPU and memory
settings, systemd slices and power modes. Change host rules for each TAP
from `kiln<N>` to `kv<N>`. The network index stays the same. Change cgroup
monitoring paths to `/sys/fs/cgroup/kiln-vm`. Review service dependencies,
unit restart policies and environment files before switching.

Start only `kiln-vmd.service`. Expect `always` and `warm` guests to start
automatically. Compare the inventory, inspect the CPU and memory settings,
and check a file or service specific to each guest before resuming jobs.

```sh
kiln-vm node health --json
kiln-vm list --json
kiln-vm cpu runner --json
kiln-vm memory runner --json
kiln-vm exec runner -- 'grep -c ^processor /proc/cpuinfo'
```

A guest runs `/etc/kiln-vm/boot.sh` when executable. If that path is absent,
it can run the original executable `/etc/kiln/boot.sh`. Update provisioning
scripts to use the new path for fresh guests.

For existing CLI automation, the optional Nix package `kiln` provides
`kiln vm ...`, `kiln vm open` and `kiln host doctor`. It reads the original
`kiln/config.json` and `KILN_API_URL`, `KILN_TOKEN`, `KILN_HTTP_TIMEOUT` and
`KILN_ALLOW_INSECURE_HTTP`. The native `kiln-vm` command keeps its separate
configuration. Only the VM operations provided by kiln-vm are available.

## Roll back

Drain work, stop the new guests and daemon, and restore the old unit, TAP
rules and client configuration. Start Kiln from its untouched directory and
verify the inventory again. Writes made after the switch exist only on the
new disks. Save those changes separately before returning to the original
disks. Never boot both copies at once.
