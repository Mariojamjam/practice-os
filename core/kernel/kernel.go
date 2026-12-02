// Package kernel wires the simulator's subsystems together from a
// configuration. Interfaces (shell, TUI) talk to the kernel, never to a
// half-assembled set of packages.
package kernel

import (
	"fmt"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/fs"
	"github.com/Mariojamjam/practice-os/core/fs/diag"
	"github.com/Mariojamjam/practice-os/core/memory"
	"github.com/Mariojamjam/practice-os/core/process"
	"github.com/Mariojamjam/practice-os/core/security"
	"github.com/Mariojamjam/practice-os/core/storage/blockio"
	"github.com/Mariojamjam/practice-os/core/storage/device"
	"github.com/Mariojamjam/practice-os/core/storage/disk"
	"github.com/Mariojamjam/practice-os/core/storage/hdd"
	"github.com/Mariojamjam/practice-os/core/storage/raid"
	"github.com/Mariojamjam/practice-os/core/storage/sched"
	"github.com/Mariojamjam/practice-os/core/storage/ssd"
)

// Kernel owns every simulated subsystem.
type Kernel struct {
	Config config.Config
	FS     *fs.FS
	// Device is the storage under the file system: an HDD, an SSD or a
	// RAID array of either.
	Device device.Device
	// Defer keeps I/O requests queued across commands until Flush.
	Defer bool
	// Trace asks interfaces to show each command's I/O.
	Trace bool
	// Security manages privileges, accounts, ACL, encryption and integrity.
	Security *security.Manager
	// Memory manages reserved contiguous RAM and virtual paged memory.
	Memory *memory.Manager
	// Process manages process lifecycles, syscalls, mutexes and scheduling.
	Process *process.Manager
}

// New builds a kernel: the configured storage device, formatted with a
// fresh file system. The I/O of formatting is discarded; queues start
// empty.
func New(cfg config.Config) (*Kernel, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	dev, err := buildDevice(cfg)
	if err != nil {
		return nil, err
	}
	sec := security.New(cfg.Seed)
	f, err := fs.New(sec.Track(dev), cfg.FS.Alloc)
	if err != nil {
		return nil, err
	}
	mem, err := memory.New(memory.Config{
		ReservedSize: int64(cfg.Memory.ReservedSize),
		KernelSize:   int64(cfg.Memory.KernelSize),
		DynamicSize:  int64(cfg.Memory.DynamicSize),
		PageSize:     int64(cfg.Memory.PageSize),
		Algorithm:    memory.PageAlgorithm(cfg.Memory.Algorithm),
	})
	if err != nil {
		return nil, err
	}
	proc := process.New(mem, process.Config{
		Scheduler:   cfg.Process.Scheduler,
		QuantumMs:   cfg.Process.QuantumMs,
		DefaultSize: int64(cfg.Process.DefaultSize),
	}, cfg.Seed)
	k := &Kernel{Config: cfg, Device: dev, Defer: cfg.IO.Defer, Trace: cfg.IO.Trace, Security: sec, Memory: mem, Process: proc}
	if err := k.Mount(f); err != nil {
		return nil, err
	}
	proc.SetIOHandler(k.syscallIO)
	k.Discard()
	return k, nil
}

// Mount makes f, built on TrackedDevice, the kernel's file system: its
// operations run with the security session's credentials and the accounts
// are read from its /etc without simulated I/O.
func (k *Kernel) Mount(f *fs.FS) error {
	k.FS = f
	k.Security.Mount(f)
	if err := k.Inspect(k.Security.Load); err != nil {
		return fmt.Errorf("reading the account database: %w", err)
	}
	return nil
}

// TrackedDevice returns Device wrapped so that writes through it update the
// integrity record. File systems are built on it; Device itself is the raw
// hardware that tampering writes to.
func (k *Kernel) TrackedDevice() device.Device { return k.Security.Track(k.Device) }

// Compact packs the file system's blocks (see diag.Compact) without
// laundering tampering: blocks that differed from their official content
// keep their official hash wherever compaction moves them, so the
// antivirus still reports them.
func (k *Kernel) Compact() (diag.CompactResult, error) {
	var tampered map[int64]string
	err := k.Inspect(func() error {
		var err error
		tampered, err = k.Security.Tampered()
		return err
	})
	if err != nil {
		return diag.CompactResult{}, err
	}
	res, err := diag.Compact(k.FS)
	k.Security.KeepEvidence(tampered, res.Moves)
	return res, err
}

// syscallIO turns a process's disk syscall into a request on the file
// system's device: read_disk and disk_io read a block, write_disk rewrites
// one with its own content. The block is chosen by PID, so runs repeat.
// Other syscalls (network, ...) use no disk.
func (k *Kernel) syscallIO(pid int, syscall string) (string, error) {
	dev := k.FS.Device()
	b := int64(pid) % dev.BlockCount()
	switch syscall {
	case "read_disk", "disk_io":
		_, err := dev.Read(b)
		return fmt.Sprintf("read of disk block %d", b), err
	case "write_disk":
		data, err := dev.Read(b)
		if err == nil {
			err = dev.Write(b, data)
		}
		return fmt.Sprintf("write of disk block %d", b), err
	default:
		return "", nil
	}
}

// Flush serves every queued I/O request and reports how.
func (k *Kernel) Flush() []blockio.Flush {
	if f, ok := k.Device.(blockio.Flusher); ok {
		return f.Flush()
	}
	return nil
}

// Pending reports the queued I/O requests without serving them.
func (k *Kernel) Pending() []blockio.Flush {
	if f, ok := k.Device.(blockio.Flusher); ok {
		return f.Pending()
	}
	return nil
}

// Discard drops queued I/O requests.
func (k *Kernel) Discard() {
	if f, ok := k.Device.(blockio.Flusher); ok {
		f.Discard()
	}
}

// Inspect runs fn with I/O recording muted and superuser credentials, so
// interfaces can read the whole file system (to draw a tree or a block
// map) without queueing simulated requests, moving heads or raising RAID
// events. Data reads still work, including reconstruction from a failed
// RAID disk.
func (k *Kernel) Inspect(fn func() error) error {
	if m, ok := k.Device.(blockio.Muter); ok {
		m.SetMuted(true)
		defer m.SetMuted(false)
	}
	if k.FS == nil {
		return fn()
	}
	return k.FS.AsRoot(fn)
}

// RAID returns the disk array, if the device is one.
func (k *Kernel) RAID() (*raid.RAID, bool) {
	r, ok := k.Device.(*raid.RAID)
	return r, ok
}

// SSDs returns the SSDs in use: the device itself, or the array's members.
func (k *Kernel) SSDs() []*ssd.SSD {
	var out []*ssd.SSD
	devs := []device.Device{k.Device}
	if r, ok := k.RAID(); ok {
		devs = r.Disks()
	}
	for _, d := range devs {
		if s, ok := d.(*ssd.SSD); ok {
			out = append(out, s)
		}
	}
	return out
}

func buildDevice(cfg config.Config) (device.Device, error) {
	switch cfg.IO.Device {
	case config.DeviceHDD:
		return buildDisk(cfg, config.DeviceHDD, "HDD")
	case config.DeviceSSD:
		return buildDisk(cfg, config.DeviceSSD, "SSD")
	case config.DeviceRAID:
		members := make([]device.Device, cfg.RAID.Disks)
		for i := range members {
			d, err := buildDisk(cfg, cfg.RAID.Member, fmt.Sprintf("Disk %d", i+1))
			if err != nil {
				return nil, err
			}
			members[i] = d
		}
		return raid.New(cfg.RAID.Level, members)
	}
	return nil, fmt.Errorf("%w: io.device %q", config.ErrInvalidConfig, cfg.IO.Device)
}

func buildDisk(cfg config.Config, kind, name string) (device.Device, error) {
	bs, blocks := int(cfg.Disk.BlockSize), int64(cfg.Disk.Blocks)
	if kind == config.DeviceSSD {
		return ssd.New(name, bs, blocks), nil
	}
	dir, err := sched.ParseDirection(cfg.IO.Direction)
	if err != nil {
		return nil, err
	}
	return hdd.New(disk.New(bs, blocks), hdd.Config{
		Name:           name,
		Tracks:         cfg.Disk.TrackCount(),
		BlocksPerTrack: cfg.Disk.BlocksPerTrack,
		Scheduler:      sched.Algorithm(cfg.IO.Scheduler),
		Head:           cfg.IO.Head,
		Direction:      dir,
	})
}
