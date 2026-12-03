package shell

import (
	"github.com/Mariojamjam/practice-os/core/fs"
	"github.com/Mariojamjam/practice-os/core/fs/diag"
	"github.com/Mariojamjam/practice-os/core/kernel"
	"github.com/Mariojamjam/practice-os/core/memory"
	"github.com/Mariojamjam/practice-os/core/process"
	"github.com/Mariojamjam/practice-os/core/security"
	"github.com/Mariojamjam/practice-os/core/storage/blockio"
	"github.com/Mariojamjam/practice-os/core/storage/raid"
	"github.com/Mariojamjam/practice-os/core/storage/sched"
	"github.com/Mariojamjam/practice-os/core/storage/ssd"
)

// Result is the typed outcome of a command. Interfaces decide how to show
// it: package render turns it into text, the TUI draws it.
type Result interface {
	result()
}

// PathResult is a path, e.g. from pwd.
type PathResult struct {
	Path string
}

// ListResult is the content of a directory (or a single file) from ls.
type ListResult struct {
	Path    string
	Entries []fs.Node
}

// TreeNode is a node of a TreeResult.
type TreeNode struct {
	Name     string
	Kind     fs.Kind
	Size     int64
	Children []TreeNode
	// Denied is true for a directory the session may not list.
	Denied bool
}

// TreeResult is a directory tree from tree.
type TreeResult struct {
	Root TreeNode
}

// FileResult is the content of a file from read_file.
type FileResult struct {
	Path string
	Data []byte
}

// StatusResult is a disk analysis from fs_status.
type StatusResult struct {
	Report  diag.Report
	Details bool
}

// CompactResult is the outcome of compact.
type CompactResult struct {
	diag.CompactResult
}

// MessageResult is a plain informational message.
type MessageResult struct {
	Text string
}

// SchedResult is a standalone disk-arm schedule from sched.
type SchedResult struct {
	sched.Result
	// Tracks is the number of tracks on the disk.
	Tracks int
}

// IOResult reports I/O requests from io_flush (served) or io_queue
// (Pending: still queued).
type IOResult struct {
	Pending bool
	Flushes []blockio.Flush
}

// DiskState is the health of one disk in an array.
type DiskState struct {
	Name   string
	Failed bool
}

// RAIDStatusResult describes a disk array and the stripes in use.
type RAIDStatusResult struct {
	Name      string
	Level     int
	Disks     []DiskState
	BlockSize int
	// Capacity is the array's usable size, in blocks.
	Capacity int64
	// Path limits Stripes to the stripes of one file or directory ("" for all).
	Path    string
	Stripes [][]raid.Slot
	// Report tells who owns each logical block.
	Report diag.Report
	// Unreadable explains why the file system on the array could not be
	// read ("" when it could); Stripes and Report are then empty.
	Unreadable string
}

// FailResult reports a simulated disk failure.
type FailResult struct {
	Array string
	Level int
	// Disk is the 1-based disk number.
	Disk int
	// FailedDisks counts the failed disks, this one included.
	FailedDisks int
	TotalDisks  int
}

// RebuildResult reports the disks restored by rebuild.
type RebuildResult struct {
	Array   string
	Rebuilt []raid.Rebuilt
}

// WearResult reports SSD wear.
type WearResult struct {
	Wear []ssd.Wear
}

// LoginResult is the outcome of a user login.
type LoginResult struct {
	User  string
	Group string
	Mode  string
}

// WhoamiResult reports the current active identity and mode.
type WhoamiResult struct {
	User  string
	Group string
	Mode  string
}

// EncryptResult reports file encryption.
type EncryptResult struct {
	Path      string
	CipherHex string
}

// DecryptResult reports file decryption.
type DecryptResult struct {
	Path string
}

// ScanResult reports an integrity and antivirus audit scan.
type ScanResult struct {
	FilesAnalyzed int
	Entries       []security.ScanFileEntry
}

// SecurityStatusResult reports the session, the accounts and the integrity
// record. The audit log is shown in kernel mode only.
type SecurityStatusResult struct {
	CurrentUser   string
	CurrentGroup  string
	Mode          security.Mode
	Users         []security.User
	Groups        []security.Group
	TrackedBlocks int
	AuditLog      []string
}

// CreateProcessResult reports creation of a reserved or virtual-memory process.
type CreateProcessResult struct {
	memory.CreateProcessResult
}

// TerminateProcessResult reports process termination and freed memory.
type TerminateProcessResult struct {
	memory.TerminateResult
}

// MemoryStatusResult reports reserved and/or virtual memory occupancy.
type MemoryStatusResult struct {
	ShowReserved bool
	ShowVirtual  bool
	Reserved     memory.ReservedStatusReport
	Virtual      memory.VirtualStatusReport
}

// MemoryCompactResult reports reserved memory compaction.
type MemoryCompactResult struct {
	memory.CompactReport
}

// TranslateAddressResult reports a logical-page to physical-frame translation.
type TranslateAddressResult struct {
	memory.TranslateResult
}

// ExecuteStepResult reports a simulated CPU memory access and paging outcome.
type ExecuteStepResult struct {
	memory.StepResult
}

// PageTableResult reports a process's virtual page table.
type PageTableResult struct {
	memory.PageTableReport
}

// ProcessCreateResult reports a Stage 5 process created with burst, priority, and syscall profile.
type ProcessCreateResult struct {
	process.CreateResult
}

// SimulationResult reports dynamic page accesses and syscall triggers from run_simulation.
type SimulationResult struct {
	process.SimulationResult
}

// MutexResult reports one thread mutex lock or unlock transition.
type MutexResult struct {
	process.MutexEvent
}

// MutexStatusResult reports all mutexes and wait queues.
type MutexStatusResult struct {
	Mutexes []process.Mutex
}

// ScheduleResult reports the full CPU timeline and scheduler metrics.
type ScheduleResult struct {
	process.ScheduleReport
}

// ProcessListResult reports active PCBs and threads.
type ProcessListResult struct {
	ClockMs   int64
	Processes []*process.PCB
	Threads   []process.Thread
}

func (PathResult) result()             {}
func (SchedResult) result()            {}
func (IOResult) result()               {}
func (RAIDStatusResult) result()       {}
func (FailResult) result()             {}
func (RebuildResult) result()          {}
func (WearResult) result()             {}
func (ListResult) result()             {}
func (TreeResult) result()             {}
func (FileResult) result()             {}
func (StatusResult) result()           {}
func (CompactResult) result()          {}
func (MessageResult) result()          {}
func (LoginResult) result()            {}
func (WhoamiResult) result()           {}
func (EncryptResult) result()          {}
func (DecryptResult) result()          {}
func (ScanResult) result()             {}
func (SecurityStatusResult) result()   {}
func (CreateProcessResult) result()    {}
func (TerminateProcessResult) result() {}
func (MemoryStatusResult) result()     {}
func (MemoryCompactResult) result()    {}
func (TranslateAddressResult) result() {}
func (ExecuteStepResult) result()      {}
func (PageTableResult) result()        {}
func (ProcessCreateResult) result()    {}
func (SimulationResult) result()       {}
func (MutexResult) result()            {}
func (MutexStatusResult) result()      {}
func (ScheduleResult) result()         {}
func (ProcessListResult) result()      {}

// SecurityStatus reports the session, the accounts and the integrity
// record of k; the audit log only in kernel mode.
func SecurityStatus(k *kernel.Kernel) SecurityStatusResult {
	u := k.Security.CurrentUser()
	res := SecurityStatusResult{
		CurrentUser:   u.Name,
		CurrentGroup:  u.Group,
		Mode:          k.Security.CurrentMode(),
		Users:         k.Security.Users(),
		Groups:        k.Security.Groups(),
		TrackedBlocks: k.Security.BlockHashesCount(),
	}
	if res.Mode == security.ModeKernel {
		res.AuditLog = k.Security.AuditLog()
	}
	return res
}

// MemoryStatus reports both memory areas of k.
func MemoryStatus(k *kernel.Kernel) MemoryStatusResult {
	return MemoryStatusResult{
		ShowReserved: true,
		ShowVirtual:  true,
		Reserved:     k.Memory.ReservedStatus(),
		Virtual:      k.Memory.VirtualStatus(),
	}
}

// ProcessList reports the PCBs and threads of k.
func ProcessList(k *kernel.Kernel) ProcessListResult {
	return ProcessListResult{
		ClockMs:   k.Process.ClockMs(),
		Processes: k.Process.Processes(),
		Threads:   k.Process.Threads(),
	}
}
