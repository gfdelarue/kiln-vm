package machine

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/gfdelarue/kiln-vm/internal/apierr"
	"github.com/gfdelarue/kiln-vm/internal/models"
)

var adoptableName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

func (m *Manager) InspectAdoption(ctx context.Context, req models.AdoptVMRequest) (*models.Machine, error) {
	if !adoptableName.MatchString(req.Name) || strings.HasPrefix(req.Name, "kiln-vm-") || uuid.Validate(req.Name) == nil {
		return nil, &apierr.ValidationError{Field: "name", Message: "expected a non-reserved libvirt domain name"}
	}
	if req.GuestOS != "linux" && req.GuestOS != "windows" {
		return nil, &apierr.ValidationError{Field: "guest_os", Message: "expected linux or windows"}
	}
	guest := &models.Machine{Name: req.Name, AdoptedUUID: req.UUID, GuestOS: req.GuestOS, Backend: libvirtBackend}
	if err := m.inspectDomain(ctx, guest); err != nil {
		return nil, err
	}
	if guest.State != models.MachineStateStopped {
		return nil, fmt.Errorf("shut down %q before adoption: %w", guest.Name, apierr.ErrConflict)
	}
	if err := checkResourceAdmission(nil, "", domainResources(guest), m.limits); err != nil {
		return nil, fmt.Errorf("domain exceeds host limits: %w", err)
	}
	return guest, nil
}

func domainResources(guest *models.Machine) *models.CreateMachineRequest {
	return &models.CreateMachineRequest{
		Name:     guest.Name,
		CPU:      &guest.CPU,
		VCPUs:    guest.VCPUs,
		MemoryMB: guest.MemoryMB,
	}
}

func (m *Manager) inspectDomain(ctx context.Context, guest *models.Machine) error {
	id, err := uuid.Parse(guest.AdoptedUUID)
	if err != nil || id == uuid.Nil || id.String() != guest.AdoptedUUID {
		return &apierr.ValidationError{Field: "uuid", Message: "expected a full lowercase domain UUID"}
	}
	if !slices.Contains(m.cfg.LibvirtAdoptUUIDs, guest.AdoptedUUID) {
		return fmt.Errorf("domain UUID is not in KILN_VM_LIBVIRT_ADOPT_UUIDS: %w", apierr.ErrConflict)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := libvirtOutput(ctx, m.cfg.LibvirtConnectURI, "dominfo", guest.AdoptedUUID)
	if err != nil {
		return fmt.Errorf("cannot inspect libvirt domain %s: %w", guest.AdoptedUUID, apierr.ErrConflict)
	}
	fields := map[string]string{}
	for line := range strings.SplitSeq(out, "\n") {
		if key, value, ok := strings.Cut(line, ":"); ok {
			fields[key] = strings.TrimSpace(value)
		}
	}
	if fields["Name"] != guest.Name || fields["UUID"] != guest.AdoptedUUID {
		return fmt.Errorf("libvirt name and UUID do not match: %w", apierr.ErrConflict)
	}
	once := fields["Autostart Once"]
	if fields["Persistent"] != "yes" || fields["Managed save"] != "no" ||
		fields["Autostart"] != "disable" || (once != "" && once != "disable") {
		return fmt.Errorf("domain must be persistent without autostart or a managed save: %w", apierr.ErrConflict)
	}
	switch fields["State"] {
	case "shut off":
		guest.State = models.MachineStateStopped
	case "running":
		guest.State = models.MachineStateRunning
	default:
		return fmt.Errorf("unsupported libvirt state %q: %w", fields["State"], apierr.ErrConflict)
	}
	cpus, cpuErr := strconv.ParseUint(fields["CPU(s)"], 10, 16)
	mem, ok := strings.CutSuffix(fields["Max memory"], " KiB")
	kib, memErr := strconv.ParseUint(mem, 10, 48)
	if cpuErr != nil || cpus == 0 || !ok || memErr != nil || kib == 0 {
		return fmt.Errorf("cannot determine libvirt CPU or memory allocation: %w", apierr.ErrConflict)
	}
	guest.VCPUs = int(cpus)
	guest.CPU = models.CPUConfig{Kind: "libvirt", VCPUs: int(cpus), Millis: int(cpus) * 1000}
	guest.MemoryMB = int((kib + 1023) / 1024)
	guest.Error = ""
	return nil
}

func (m *Manager) refreshAdopted(guest *models.Machine) {
	if guest.AdoptedUUID == "" {
		return
	}
	if err := m.inspectDomain(context.Background(), guest); err != nil {
		guest.State = models.MachineStateError
		guest.Error = err.Error()
	}
}

func (m *Manager) startAdopted(ctx context.Context, guest *models.Machine) (*models.Machine, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := m.inspectDomain(ctx, guest); err != nil {
		return nil, err
	}
	if guest.State == models.MachineStateRunning {
		return guest, nil
	}
	if err := m.checkResourceAdmission(guest.ID, domainResources(guest)); err != nil {
		return nil, err
	}
	if err := libvirt(ctx, m.cfg.LibvirtConnectURI, "start", guest.AdoptedUUID); err != nil {
		return nil, err
	}
	if err := m.inspectDomain(ctx, guest); err != nil {
		return nil, err
	}
	if guest.State != models.MachineStateRunning {
		return nil, fmt.Errorf("domain did not remain running: %w", apierr.ErrConflict)
	}
	if err := m.db.UpdateMachineState(guest.ID, guest.State, ""); err != nil {
		return nil, fmt.Errorf("record adopted start: %w", err)
	}
	m.runStartHooks(guest.ID)
	return guest, nil
}

func (m *Manager) stopAdopted(guest *models.Machine) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := m.inspectDomain(ctx, guest); err != nil {
		return err
	}
	if guest.State == models.MachineStateStopped {
		return nil
	}
	if err := libvirt(ctx, m.cfg.LibvirtConnectURI, "shutdown", guest.AdoptedUUID, "--mode", "agent,acpi"); err != nil {
		return err
	}
	if err := waitLibvirtState(ctx, m.cfg.LibvirtConnectURI, guest.AdoptedUUID, []string{"shut off"}, 40*time.Second); err != nil {
		return fmt.Errorf("graceful shutdown of %q timed out, check the guest before retrying: %w", guest.Name, apierr.ErrConflict)
	}
	m.runStopHooks(guest.ID)
	if err := m.db.UpdateMachineState(guest.ID, models.MachineStateStopped, ""); err != nil {
		return fmt.Errorf("record adopted stop: %w", err)
	}
	return nil
}

func (m *Manager) ReleaseAdoption(ctx context.Context, id string, req models.ReleaseVMRequest) error {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	guest, err := m.db.GetMachine(id)
	if err != nil {
		return fmt.Errorf("get adopted machine: %w", err)
	}
	if guest.AdoptedUUID == "" || guest.AdoptedUUID != req.UUID || guest.Name != req.Name || !isLibvirtMachine(guest) {
		return fmt.Errorf("expected exact adopted name and UUID: %w", apierr.ErrConflict)
	}
	if err := m.inspectDomain(ctx, guest); err != nil {
		return err
	}
	if guest.State != models.MachineStateStopped {
		return fmt.Errorf("stop %q before release: %w", guest.Name, apierr.ErrConflict)
	}
	if err := m.db.DeleteMachine(id); err != nil {
		return fmt.Errorf("release adopted machine: %w", err)
	}
	return nil
}
