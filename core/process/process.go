// Package process implements Stage 5 process lifecycle management, embedded
// I/O syscalls, thread mutex synchronization, dynamic virtual-memory paging
// during execution, and combined Priority + Round-Robin CPU scheduling.
package process

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Mariojamjam/practice-os/core/memory"
)

// ProcessState tracks the explicit OS process lifecycle.
type ProcessState string

const (
	StateNew     ProcessState = "NEW"
	StateReady   ProcessState = "READY"
	StateRunning ProcessState = "RUNNING"
	StateBlocked ProcessState = "BLOCKED"
	StateDone    ProcessState = "TERMINATED"
)

// SyscallMode specifies whether a process triggers scheduled, random, or no I/O syscalls.
type SyscallMode string

const (
	SyscallNone      SyscallMode = "none"
	SyscallScheduled SyscallMode = "scheduled"
	SyscallRandom    SyscallMode = "random"
)

// SyscallSpec describes a process's embedded I/O syscall profile.
type SyscallSpec struct {
	Mode        SyscallMode `json:"mode"`
	Name        string      `json:"name,omitempty"`
	TriggerAtMs int64       `json:"trigger_at_ms,omitempty"`
	DurationMs  int64       `json:"duration_ms,omitempty"`
	Triggered   bool        `json:"triggered,omitempty"`
}

// Config configures default process creation and scheduler behavior.
type Config struct {
	Scheduler   string `json:"scheduler"`
	QuantumMs   int64  `json:"quantum_ms"`
	DefaultSize int64  `json:"default_size"`
}

var (
	ErrProcessNotFound = errors.New("process not found")
	ErrInvalidSyscall  = errors.New("invalid syscall specification")
	ErrInvalidDuration = errors.New("invalid duration")
	ErrInvalidState    = errors.New("invalid process state for operation")
	ErrInvalidSchedule = errors.New("invalid scheduling configuration")
	ErrNoProcesses     = errors.New("no runnable processes to schedule")
	ErrMutexNotHeld    = errors.New("mutex is not held by the specified thread")
	ErrMutexOwned      = errors.New("mutex is already held by this thread (mutexes are not recursive)")
	ErrThreadWaiting   = errors.New("thread is blocked waiting for a mutex")
)

// PCB is the Process Control Block for one simulated process.
type PCB struct {
	PID           int                `json:"pid"`
	Name          string             `json:"name"`
	Type          memory.ProcessType `json:"type"`
	Size          int64              `json:"size"`
	Priority      int                `json:"priority"`
	BurstMs       int64              `json:"burst_ms"`
	RemainingMs   int64              `json:"remaining_ms"`
	ExecutedMs    int64              `json:"executed_ms"`
	ArrivalMs     int64              `json:"arrival_ms"`
	State         ProcessState       `json:"state"`
	Syscall       SyscallSpec        `json:"syscall"`
	UnblockAtMs   int64              `json:"unblock_at_ms,omitempty"`
	BlockedReason string             `json:"blocked_reason,omitempty"`
	// WaitingMutex is set while every thread of the process waits for a
	// mutex: the process is BLOCKED until one of them gets it.
	WaitingMutex string   `json:"waiting_mutex,omitempty"`
	BlockedMs    int64    `json:"blocked_ms,omitempty"`
	FinishMs     int64    `json:"finish_ms,omitempty"`
	PageCursor   int      `json:"page_cursor,omitempty"`
	Transitions  []string `json:"transitions,omitempty"`
}

// CreateOptions configures a newly created Stage 5 process.
type CreateOptions struct {
	Name      string
	Type      memory.ProcessType
	Size      int64
	BurstMs   int64
	Priority  int
	ArrivalMs int64
	Syscall   SyscallSpec
}

// CreateResult reports the newly registered process and its memory allocation.
type CreateResult struct {
	PCB          PCB
	MemoryResult memory.CreateProcessResult
}

// State captures the serializable process subsystem state.
type State struct {
	Config  Config             `json:"config"`
	Seed    int64              `json:"seed"`
	ClockMs int64              `json:"clock_ms"`
	Procs   map[string]*PCB    `json:"procs"`
	Threads map[string]*Thread `json:"threads"`
	Mutexes map[string]*Mutex  `json:"mutexes"`
}

// Manager coordinates processes, threads, mutexes, and CPU scheduling on top of memory.
type Manager struct {
	mem     *memory.Manager
	cfg     Config
	seed    int64
	rng     *rand.Rand
	clockMs int64
	procs   map[string]*PCB
	threads map[string]*Thread
	mutexes map[string]*Mutex
	io      IOHandler
}

// IOHandler performs the device I/O of a syscall made by process pid and
// describes it, or returns "" when the syscall uses no disk.
type IOHandler func(pid int, syscall string) (string, error)

// SetIOHandler sets how syscalls reach the storage device.
func (m *Manager) SetIOHandler(h IOHandler) { m.io = h }

// syscallIO issues the device I/O of p's syscall.
func (m *Manager) syscallIO(p *PCB) string {
	if m.io == nil {
		return ""
	}
	detail, err := m.io(p.PID, p.Syscall.Name)
	if err != nil {
		return fmt.Sprintf("I/O failed: %v", err)
	}
	return detail
}

// New constructs a process manager backed by mem.
func New(mem *memory.Manager, cfg Config, seed int64) *Manager {
	if cfg.Scheduler == "" {
		cfg.Scheduler = string(SchedPriorityRR)
	}
	if cfg.QuantumMs <= 0 {
		cfg.QuantumMs = 2
	}
	if cfg.DefaultSize <= 0 {
		cfg.DefaultSize = 32 * 1024
	}
	return &Manager{
		mem:     mem,
		cfg:     cfg,
		seed:    seed,
		rng:     rand.New(rand.NewPCG(uint64(seed), uint64(seed)^0x9e3779b97f4a7c15)),
		procs:   make(map[string]*PCB),
		threads: make(map[string]*Thread),
		mutexes: make(map[string]*Mutex),
	}
}

// Config returns the active process configuration.
func (m *Manager) Config() Config { return m.cfg }

// ClockMs returns the current simulated CPU clock in milliseconds.
func (m *Manager) ClockMs() int64 { return m.clockMs }

// Create allocates memory via mem, creates a PCB, and transitions NEW -> READY.
func (m *Manager) Create(opts CreateOptions) (CreateResult, error) {
	if opts.Type == "" {
		opts.Type = memory.TypeNormal
	}
	size := opts.Size
	if size <= 0 {
		size = m.cfg.DefaultSize
	}
	if opts.Priority <= 0 {
		opts.Priority = 2
	}
	if opts.BurstMs < 0 {
		return CreateResult{}, fmt.Errorf("%w: burst time cannot be negative", ErrInvalidDuration)
	}
	if opts.ArrivalMs < 0 {
		return CreateResult{}, fmt.Errorf("%w: arrival time cannot be negative", ErrInvalidDuration)
	}
	// A process cannot arrive in the past: turnaround is measured from the
	// moment it entered the system.
	opts.ArrivalMs = max(opts.ArrivalMs, m.clockMs)

	// The scheduler checks completion before syscalls, so a call at or after
	// the end of the burst would never fire.
	if sc := opts.Syscall; sc.Mode == SyscallScheduled && sc.TriggerAtMs >= opts.BurstMs {
		return CreateResult{}, fmt.Errorf("%w: '%s' at %dms must come before the end of the %dms burst",
			ErrInvalidSyscall, sc.Name, sc.TriggerAtMs, opts.BurstMs)
	}

	memRes, err := m.mem.CreateProcess(opts.Name, opts.Type, size)
	if err != nil {
		return CreateResult{}, err
	}

	sc := opts.Syscall
	if sc.Mode == "" {
		sc.Mode = SyscallNone
	}
	if sc.Mode == SyscallRandom {
		if sc.Name == "" {
			sc.Name = "read_disk"
		}
		if opts.BurstMs > 1 {
			sc.TriggerAtMs = 1 + m.rng.Int64N(opts.BurstMs-1)
		} else {
			sc.TriggerAtMs = 1
		}
		sc.DurationMs = 2 + m.rng.Int64N(3)
	}

	initialState := StateReady
	transitions := []string{fmt.Sprintf("%s -> %s", StateNew, StateReady)}
	if opts.ArrivalMs > m.clockMs {
		initialState = StateNew
		transitions = []string{string(StateNew)}
	}

	pcb := &PCB{
		PID:         memRes.Process.PID,
		Name:        opts.Name,
		Type:        opts.Type,
		Size:        size,
		Priority:    opts.Priority,
		BurstMs:     opts.BurstMs,
		RemainingMs: opts.BurstMs,
		ArrivalMs:   opts.ArrivalMs,
		State:       initialState,
		Syscall:     sc,
		Transitions: transitions,
	}
	m.procs[opts.Name] = pcb

	return CreateResult{
		PCB:          *pcb,
		MemoryResult: memRes,
	}, nil
}

// RegisterFromMemory tracks a process already created directly via Stage 4
// memory commands so it stays visible to Stage 5 inspection and termination.
func (m *Manager) RegisterFromMemory(p memory.Process) {
	if _, exists := m.procs[p.Name]; exists {
		return
	}
	prio := 2
	if p.Type == memory.TypeCritical {
		prio = 1
	}
	m.procs[p.Name] = &PCB{
		PID:         p.PID,
		Name:        p.Name,
		Type:        p.Type,
		Size:        p.Size,
		Priority:    prio,
		ArrivalMs:   m.clockMs,
		State:       StateReady,
		Syscall:     SyscallSpec{Mode: SyscallNone},
		Transitions: []string{fmt.Sprintf("%s -> %s", StateNew, StateReady)},
	}
}

// Terminate removes a process's PCB, its threads, and releases any mutexes it held.
func (m *Manager) Terminate(name string) {
	p, ok := m.procs[name]
	if !ok {
		return
	}
	m.release(name)
	p.State = StateDone
	delete(m.procs, name)
}

// finish moves p, which ran its whole burst at time at, to TERMINATED: its
// threads end, its mutexes pass to their next waiters and its memory
// (frames, swap or reserved segment) is freed. The PCB stays for metrics.
func (m *Manager) finish(p *PCB, at int64) {
	p.State = StateDone
	p.FinishMs = at
	p.Transitions = append(p.Transitions, fmt.Sprintf("%s -> %s", StateRunning, StateDone))
	m.release(p.Name)
	_, _ = m.mem.TerminateProcess(p.Name) // gone only if already freed
}

// release ends the threads of process name and frees its mutexes.
func (m *Manager) release(name string) {
	for k, th := range m.threads {
		if th.ProcessName == name {
			delete(m.threads, k)
		}
	}
	for _, mx := range m.mutexes {
		var kept []ThreadRef
		for _, w := range mx.WaitQueue {
			if w.ProcessName != name {
				kept = append(kept, w)
			}
		}
		mx.WaitQueue = kept
		if mx.Locked && mx.OwnerProc == name {
			m.handOver(mx)
		}
	}
}

// Process looks up one PCB by process name.
func (m *Manager) Process(name string) (*PCB, bool) {
	p, ok := m.procs[name]
	return p, ok
}

// Processes returns all tracked PCBs sorted by PID.
func (m *Manager) Processes() []*PCB {
	out := make([]*PCB, 0, len(m.procs))
	for _, p := range m.procs {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

func (m *Manager) checkUnblocks() {
	for _, p := range m.procs {
		if p.State == StateBlocked && p.UnblockAtMs > 0 && m.clockMs >= p.UnblockAtMs {
			p.BlockedMs += p.Syscall.DurationMs
			p.State = StateReady
			p.BlockedReason = ""
			p.Transitions = append(p.Transitions, fmt.Sprintf("%s -> %s (I/O done)", StateBlocked, StateReady))
		}
	}
}

// ParseDurationMs parses strings like "8ms", "2 ms", or "5" into milliseconds.
func ParseDurationMs(s string) (int64, error) {
	raw := strings.TrimSpace(strings.ToLower(s))
	if raw == "" {
		return 0, fmt.Errorf("%w: empty duration", ErrInvalidDuration)
	}
	raw = strings.TrimSpace(strings.TrimSuffix(raw, "ms"))
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidDuration, s)
	}
	return n, nil
}

var syscallScheduledRe = regexp.MustCompile(`(?i)^\s*([a-z0-9_]+)\s+at\s+(\d+)\s*(?:ms)?\s*\(\s*duration\s*:\s*(\d+)\s*(?:ms)?\s*\)\s*$`)

// ParseSyscall parses strings such as "read_disk at 3ms (duration: 4ms)",
// "random", or "none".
func ParseSyscall(spec string) (SyscallSpec, error) {
	s := strings.TrimSpace(spec)
	if s == "" || strings.EqualFold(s, "none") {
		return SyscallSpec{Mode: SyscallNone}, nil
	}
	if strings.EqualFold(s, "random") {
		return SyscallSpec{Mode: SyscallRandom, Name: "read_disk"}, nil
	}
	m := syscallScheduledRe.FindStringSubmatch(s)
	if m == nil {
		return SyscallSpec{}, fmt.Errorf("%w: %q (expected e.g. \"read_disk at 3ms (duration: 4ms)\" or \"random\")", ErrInvalidSyscall, spec)
	}
	trigger, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil || trigger <= 0 {
		return SyscallSpec{}, fmt.Errorf("%w: trigger time must be > 0 in %q", ErrInvalidSyscall, spec)
	}
	dur, err := strconv.ParseInt(m[3], 10, 64)
	if err != nil || dur <= 0 {
		return SyscallSpec{}, fmt.Errorf("%w: duration must be > 0 in %q", ErrInvalidSyscall, spec)
	}
	return SyscallSpec{
		Mode:        SyscallScheduled,
		Name:        m[1],
		TriggerAtMs: trigger,
		DurationMs:  dur,
	}, nil
}

// State exports a deep copy of the process subsystem state.
func (m *Manager) State() State {
	procs := make(map[string]*PCB, len(m.procs))
	for k, p := range m.procs {
		cp := *p
		cp.Transitions = append([]string(nil), p.Transitions...)
		procs[k] = &cp
	}
	threads := make(map[string]*Thread, len(m.threads))
	for k, t := range m.threads {
		ct := *t
		threads[k] = &ct
	}
	mutexes := make(map[string]*Mutex, len(m.mutexes))
	for k, mx := range m.mutexes {
		cm := *mx
		cm.WaitQueue = append([]ThreadRef(nil), mx.WaitQueue...)
		mutexes[k] = &cm
	}
	return State{
		Config:  m.cfg,
		Seed:    m.seed,
		ClockMs: m.clockMs,
		Procs:   procs,
		Threads: threads,
		Mutexes: mutexes,
	}
}

// LoadState restores a previously saved state.
func (m *Manager) LoadState(s State) {
	m.cfg = s.Config
	m.seed = s.Seed
	m.rng = rand.New(rand.NewPCG(uint64(s.Seed), uint64(s.Seed)^0x9e3779b97f4a7c15))
	m.clockMs = s.ClockMs

	m.procs = make(map[string]*PCB, len(s.Procs))
	for k, p := range s.Procs {
		cp := *p
		cp.Transitions = append([]string(nil), p.Transitions...)
		m.procs[k] = &cp
	}
	m.threads = make(map[string]*Thread, len(s.Threads))
	for k, t := range s.Threads {
		ct := *t
		m.threads[k] = &ct
	}
	m.mutexes = make(map[string]*Mutex, len(s.Mutexes))
	for k, mx := range s.Mutexes {
		cm := *mx
		cm.WaitQueue = append([]ThreadRef(nil), mx.WaitQueue...)
		m.mutexes[k] = &cm
	}
}
