# Adopt an existing libvirt domain

Use `kiln-vm adopt` to manage power for a persistent Linux or Windows domain
on the same host. Libvirt keeps the XML, disks, firmware, TPM, MAC addresses
and network attachments. Keep the host services that provide those resources.
For Kiln Firecracker VMs, [run the offline importer](import.md) first.

## Hand over one domain

1. Record the current power and autostart settings. Back up the domain XML,
   disks, NVRAM and TPM state. Check the exact name and UUID with
   `sudo virsh -c qemu:///system dominfo work`. Use the daemon's libvirt URI
   if it differs. Names starting with `kiln-vm-` belong to provisioned guests.
2. Disable the previous controller's start, stop and recreation jobs. Keep
   the domain defined. Shut the guest down fully and disable persistent
   and one-time libvirt autostart. If a managed save exists, resume it and
   shut down cleanly to preserve the session's work.
3. Add the lowercase UUID to `KILN_VM_LIBVIRT_ADOPT_UUIDS` on the daemon.
   Separate multiple UUIDs with commas. On NixOS use
   `services.kiln-vmd.libvirtAdoptUUIDs = [ "14852238-d817-40b1-afa6-5f040ef78a66" ];`.
   An empty list disables adoption. Anyone with an API token can manage
   the listed guests. Apply the configuration during the maintenance window.
4. Check the guest type and allocation, then register and start the guest.
   Use `--os windows` for a Windows installation. The OS label comes from
   the operator. The daemon never mounts or inspects the guest disk.

```sh
id=$(sudo virsh -c qemu:///system domuuid work)
kiln-vm adopt work --uuid "$id" --os linux --check
kiln-vm adopt work --uuid "$id" --os linux
kiln-vm start work
kiln-vm get work
```

The check leaves no registration. It tests whether the domain alone fits
the configured limits. Every start also checks the other running VMs.
Budget the full vCPU count and maximum memory of each concurrent guest in
`KILN_VM_MAX_TOTAL_VCPUS` and `KILN_VM_MAX_TOTAL_MEMORY_MB`.

Verify login and workloads through the guest's existing console, SSH or RDP.
A running state means libvirt started the domain. Guest commands, uploads,
forwards, image capture and hardware changes are unavailable through kiln-vm.
The default power mode is `manual`. To start the domain with the daemon,
run `kiln-vm power work --mode always`. Daemon restarts leave running domains
alone. Keep the name, UUID and allowlist entry stable until release.

## Hand control back

```sh
kiln-vm power work --mode manual
kiln-vm stop work
kiln-vm release work --uuid "$id"
sudo virsh -c qemu:///system dominfo "$id"
```

Stop requests a graceful shutdown through the guest agent or ACPI. If it
times out, shut down inside the guest and verify its state before release.
Release removes only the kiln-vm registration. Remove the UUID from the
daemon configuration, then restore the previous owner and autostart settings.
