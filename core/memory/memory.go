// Package memory implements Stage 4 hybrid physical and virtual memory
// management: a contiguous reserved area for the kernel and critical
// processes with external fragmentation diagnostics and compaction, plus a
// paged dynamic RAM area with demand paging, internal fragmentation
// tracking, swap storage, address translation, and page replacement
// algorithms (LRU, Second Chance, FIFO).
package memory

import (
	"errors"
	"fmt"
	"sort"

	"github.com/Mariojamjam/practice-os/core/storage/disk"
)

// SwapRatio is the size of the swap device in pages per frame of dynamic
// RAM.
const SwapRatio = 4

// ProcessType identifies whether a process resides in the contiguous reserved
// area or in paged virtual memory.
type ProcessType string

const (
	TypeCritical ProcessType = "critical"
	TypeNormal   ProcessType = "normal"
)

// PageAlgorithm selects the page replacement policy when dynamic RAM is full.
type PageAlgorithm string

const (
	AlgLRU          PageAlgorithm = "lru"
	AlgSecondChance PageAlgorithm = "second_chance"
	AlgFIFO         PageAlgorithm = "fifo"
)

// Config configures the simulated memory manager.
type Config struct {
	ReservedSize int64         `json:"reserved_size"`
	KernelSize   int64         `json:"kernel_size"`
	DynamicSize  int64         `json:"dynamic_size"`
	PageSize     int64         `json:"page_size"`
	Algorithm    PageAlgorithm `json:"algorithm"`
}

var (
	ErrProcessExists    = errors.New("process already exists")
	ErrProcessNotFound  = errors.New("process not found")
	ErrInvalidSize      = errors.New("invalid memory size")
	ErrInvalidPage      = errors.New("logical page out of bounds")
	ErrInvalidOffset    = errors.New("offset out of page bounds")
	ErrInvalidType      = errors.New("invalid process type")
	ErrInvalidAlgorithm = errors.New("invalid page replacement algorithm")
	ErrOutOfReserved    = errors.New("insufficient contiguous space in reserved memory")
	ErrSwapFull         = errors.New("swap device is full")
)

// ReservedSegment represents a contiguous interval inside the reserved area.
type ReservedSegment struct {
	Start       int64  `json:"start"`
	Size        int64  `json:"size"`
	Occupied    bool   `json:"occupied"`
	ProcessName string `json:"process_name,omitempty"`
	PID         int    `json:"pid,omitempty"`
	KernelBase  bool   `json:"kernel_base,omitempty"`
}

// PageEntry is one row of a process's page table.
type PageEntry struct {
	LogicalPage  int   `json:"logical_page"`
	Frame        int   `json:"frame"`
	Present      bool  `json:"present"`
	InSwap       bool  `json:"in_swap"`
	Referenced   bool  `json:"referenced"`
	Dirty        bool  `json:"dirty"`
	UsedBytes    int64 `json:"used_bytes"`
	LoadedAt     int64 `json:"loaded_at"`
	LastUse      int64 `json:"last_use"`
	LastAccessMs int64 `json:"last_access_ms"`
}

// FrameSlot describes the occupant of one physical frame in dynamic RAM.
type FrameSlot struct {
	Frame       int    `json:"frame"`
	Occupied    bool   `json:"occupied"`
	PID         int    `json:"pid,omitempty"`
	ProcessName string `json:"process_name,omitempty"`
	LogicalPage int    `json:"logical_page,omitempty"`
}

// SwapEntry is a page saved in a slot (block) of the swap device.
type SwapEntry struct {
	PID         int    `json:"pid"`
	ProcessName string `json:"process_name"`
	LogicalPage int    `json:"logical_page"`
	Slot        int64  `json:"slot"`
	Data        []byte `json:"data,omitempty"` // only in saved states
}

// Process holds either a reserved contiguous allocation or a virtual page table.
type Process struct {
	PID           int         `json:"pid"`
	Name          string      `json:"name"`
	Type          ProcessType `json:"type"`
	Size          int64       `json:"size"`
	ReservedStart int64       `json:"reserved_start,omitempty"`
	Pages         []PageEntry `json:"pages,omitempty"`
	InternalFrag  int64       `json:"internal_frag,omitempty"`
}

// State captures the complete serializable memory subsystem state.
type State struct {
	Config     Config               `json:"config"`
	NextPID    int                  `json:"next_pid"`
	ClockMs    int64                `json:"clock_ms"`
	AccessTick int64                `json:"access_tick"`
	ClockHand  int                  `json:"clock_hand"`
	PageHits   int                  `json:"page_hits"`
	PageFaults int                  `json:"page_faults"`
	SwapOuts   int                  `json:"swap_outs"`
	SwapIns    int                  `json:"swap_ins"`
	Reserved   []ReservedSegment    `json:"reserved"`
	Frames     []FrameSlot          `json:"frames"`
	RAM        map[int][]byte       `json:"ram,omitempty"`
	Processes  map[string]*Process  `json:"processes"`
	Swap       map[string]SwapEntry `json:"swap"`
}

// Manager coordinates both reserved contiguous RAM and paged virtual memory.
type Manager struct {
	cfg        Config
	nextPID    int
	clockMs    int64
	accessTick int64
	clockHand  int
	pageHits   int
	pageFaults int
	swapOuts   int
	swapIns    int
	reserved   []ReservedSegment
	frames     []FrameSlot
	ram        [][]byte // the bytes of each frame
	processes  map[string]*Process
	swap       map[string]SwapEntry
	swapDev    *disk.Disk // one page per block
	swapUsed   []bool
}

// New constructs a memory manager initialized from cfg.
func New(cfg Config) (*Manager, error) {
	if cfg.PageSize <= 0 {
		cfg.PageSize = 4096
	}
	if cfg.ReservedSize <= 0 || cfg.ReservedSize < cfg.KernelSize || cfg.KernelSize < 0 {
		return nil, fmt.Errorf("%w: reserved=%d kernel=%d", ErrInvalidSize, cfg.ReservedSize, cfg.KernelSize)
	}
	if cfg.DynamicSize < cfg.PageSize || cfg.DynamicSize%cfg.PageSize != 0 {
		return nil, fmt.Errorf("%w: dynamic=%d page=%d", ErrInvalidSize, cfg.DynamicSize, cfg.PageSize)
	}
	if cfg.Algorithm == "" {
		cfg.Algorithm = AlgLRU
	}
	if err := validateAlgorithm(cfg.Algorithm); err != nil {
		return nil, err
	}

	numFrames := int(cfg.DynamicSize / cfg.PageSize)
	frames := make([]FrameSlot, numFrames)
	for i := range frames {
		frames[i] = FrameSlot{Frame: i}
	}

	var segs []ReservedSegment
	if cfg.KernelSize > 0 {
		segs = append(segs, ReservedSegment{
			Start:       0,
			Size:        cfg.KernelSize,
			Occupied:    true,
			ProcessName: "OS kernel base",
			KernelBase:  true,
		})
	}
	if cfg.ReservedSize > cfg.KernelSize {
		segs = append(segs, ReservedSegment{
			Start: cfg.KernelSize,
			Size:  cfg.ReservedSize - cfg.KernelSize,
		})
	}

	m := &Manager{
		cfg:       cfg,
		nextPID:   101,
		reserved:  segs,
		frames:    frames,
		processes: make(map[string]*Process),
	}
	m.resetSwap()
	return m, nil
}

// resetSwap clears RAM contents and gives the manager an empty swap device
// of SwapRatio pages per frame.
func (m *Manager) resetSwap() {
	m.ram = make([][]byte, len(m.frames))
	for i := range m.ram {
		m.ram[i] = make([]byte, m.cfg.PageSize)
	}
	slots := int64(len(m.frames) * SwapRatio)
	m.swapDev = disk.New(int(m.cfg.PageSize), slots)
	m.swapUsed = make([]bool, slots)
	m.swap = make(map[string]SwapEntry)
}

// SwapDevice returns the block device that holds swapped-out pages.
func (m *Manager) SwapDevice() *disk.Disk { return m.swapDev }

// Config returns the active memory configuration.
func (m *Manager) Config() Config {
	return m.cfg
}

// SetAlgorithm changes the active page replacement policy.
func (m *Manager) SetAlgorithm(alg PageAlgorithm) error {
	if err := validateAlgorithm(alg); err != nil {
		return err
	}
	m.cfg.Algorithm = alg
	return nil
}

func validateAlgorithm(alg PageAlgorithm) error {
	switch alg {
	case AlgLRU, AlgSecondChance, AlgFIFO:
		return nil
	default:
		return fmt.Errorf("%w: %q (valid: lru, second_chance, fifo)", ErrInvalidAlgorithm, alg)
	}
}

// Processes returns all active processes sorted by PID.
func (m *Manager) Processes() []*Process {
	out := make([]*Process, 0, len(m.processes))
	for _, p := range m.processes {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

// Process returns one active process by name.
func (m *Manager) Process(name string) (*Process, bool) {
	p, ok := m.processes[name]
	return p, ok
}

// State exports a deep copy of the memory manager state.
func (m *Manager) State() State {
	res := make([]ReservedSegment, len(m.reserved))
	copy(res, m.reserved)

	frames := make([]FrameSlot, len(m.frames))
	copy(frames, m.frames)

	procs := make(map[string]*Process, len(m.processes))
	for k, p := range m.processes {
		cp := *p
		if p.Pages != nil {
			cp.Pages = make([]PageEntry, len(p.Pages))
			copy(cp.Pages, p.Pages)
		}
		procs[k] = &cp
	}

	sw := make(map[string]SwapEntry, len(m.swap))
	for k, e := range m.swap {
		e.Data, _ = m.swapDev.Read(e.Slot)
		sw[k] = e
	}
	ram := make(map[int][]byte)
	for i, f := range m.frames {
		if f.Occupied {
			ram[i] = append([]byte(nil), m.ram[i]...)
		}
	}

	return State{
		Config:     m.cfg,
		NextPID:    m.nextPID,
		ClockMs:    m.clockMs,
		AccessTick: m.accessTick,
		ClockHand:  m.clockHand,
		PageHits:   m.pageHits,
		PageFaults: m.pageFaults,
		SwapOuts:   m.swapOuts,
		SwapIns:    m.swapIns,
		Reserved:   res,
		Frames:     frames,
		RAM:        ram,
		Processes:  procs,
		Swap:       sw,
	}
}

// LoadState restores a previously saved state.
func (m *Manager) LoadState(s State) {
	m.cfg = s.Config
	m.nextPID = s.NextPID
	m.clockMs = s.ClockMs
	m.accessTick = s.AccessTick
	m.clockHand = s.ClockHand
	m.pageHits = s.PageHits
	m.pageFaults = s.PageFaults
	m.swapOuts = s.SwapOuts
	m.swapIns = s.SwapIns

	m.reserved = append([]ReservedSegment(nil), s.Reserved...)
	m.frames = append([]FrameSlot(nil), s.Frames...)

	m.processes = make(map[string]*Process, len(s.Processes))
	for k, p := range s.Processes {
		cp := *p
		if p.Pages != nil {
			cp.Pages = make([]PageEntry, len(p.Pages))
			copy(cp.Pages, p.Pages)
		}
		m.processes[k] = &cp
	}

	m.resetSwap()
	for i, data := range s.RAM {
		if i >= 0 && i < len(m.ram) {
			copy(m.ram[i], data)
		}
	}
	for k, e := range s.Swap {
		if e.Slot < 0 || e.Slot >= int64(len(m.swapUsed)) {
			continue
		}
		_ = m.swapDev.Write(e.Slot, e.Data)
		m.swapUsed[e.Slot] = true
		e.Data = nil
		m.swap[k] = e
	}
}
