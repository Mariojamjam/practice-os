package process

import (
	"fmt"

	"github.com/Mariojamjam/practice-os/core/memory"
)

// SimStep records one 1ms execution step and its memory page reference.
type SimStep struct {
	StepNum     int
	TimeMs      int64
	PID         int
	ProcessName string
	LogicalPage int
	MemStep     *memory.StepResult
}

// FrameSummary summarizes one physical RAM frame after simulation steps.
type FrameSummary struct {
	Frame        int
	PID          int
	ProcessName  string
	LogicalPage  int
	AccessState  string
	LastAccessMs int64
}

// SyscallTrigger records an automatic RUNNING -> BLOCKED transition caused
// by an embedded I/O syscall.
type SyscallTrigger struct {
	PID         int
	ProcessName string
	SyscallName string
	TriggerMs   int64
	DurationMs  int64
	UnblockAtMs int64
	Reason      string
	IODetail    string
}

// SimulationResult holds the trace of RunSimulation, RAM frame summary, and any
// automatic syscall block triggered during the steps.
type SimulationResult struct {
	ProcessName string
	PID         int
	Algorithm   memory.PageAlgorithm
	Steps       []SimStep
	RAMFrames   []FrameSummary
	Syscall     *SyscallTrigger
	Completed   bool
}

// RunSimulation executes up to steps 1ms CPU cycles for procName, issuing
// dynamic virtual-memory page references, updating RAM/LRU metadata, and
// automatically transitioning to BLOCKED if an embedded syscall fires.
func (m *Manager) RunSimulation(procName string, steps int, explicitPages []int) (SimulationResult, error) {
	p, ok := m.procs[procName]
	if !ok {
		return SimulationResult{}, fmt.Errorf("%w: %s", ErrProcessNotFound, procName)
	}
	if steps <= 0 {
		return SimulationResult{}, fmt.Errorf("%w: steps must be > 0", ErrInvalidDuration)
	}
	if p.State == StateBlocked && p.WaitingMutex != "" {
		return SimulationResult{}, fmt.Errorf("%w: process '%s' is BLOCKED: all its threads wait for mutex '%s'", ErrInvalidState, p.Name, p.WaitingMutex)
	}
	if p.State == StateBlocked {
		return SimulationResult{}, fmt.Errorf("%w: process '%s' is BLOCKED until t=%dms", ErrInvalidState, p.Name, p.UnblockAtMs)
	}
	if p.State == StateDone {
		return SimulationResult{}, fmt.Errorf("%w: process '%s' is already TERMINATED", ErrInvalidState, p.Name)
	}

	if p.State != StateRunning {
		prev := p.State
		p.State = StateRunning
		p.Transitions = append(p.Transitions, fmt.Sprintf("%s -> %s", prev, StateRunning))
	}

	res := SimulationResult{
		ProcessName: p.Name,
		PID:         p.PID,
		Algorithm:   m.mem.Config().Algorithm,
	}

	// Track access state for frames touched in this simulation run.
	touchedStatus := make(map[int]string)

	for i := 0; i < steps; i++ {
		m.clockMs++
		m.checkUnblocks()
		p.ExecutedMs++
		if p.RemainingMs > 0 {
			p.RemainingMs--
		}

		step := SimStep{
			StepNum:     i + 1,
			TimeMs:      m.clockMs,
			PID:         p.PID,
			ProcessName: p.Name,
		}

		if p.Type == memory.TypeNormal {
			page, err := m.pickPageForStep(p, i, explicitPages)
			if err != nil {
				return SimulationResult{}, err
			}
			step.LogicalPage = page
			memStep, err := m.mem.AccessPageAt(p.Name, page, m.clockMs, false)
			if err != nil {
				return SimulationResult{}, err
			}
			step.MemStep = &memStep
			if memStep.Hit {
				touchedStatus[memStep.Frame] = "HIT"
			} else {
				touchedStatus[memStep.Frame] = "PAGE FAULT (NEW)"
			}
		}

		res.Steps = append(res.Steps, step)

		if p.Syscall.Mode != SyscallNone && !p.Syscall.Triggered && p.ExecutedMs == p.Syscall.TriggerAtMs {
			p.Syscall.Triggered = true
			p.State = StateBlocked
			p.BlockedReason = syscallReason(p.Syscall.Name)
			p.UnblockAtMs = m.clockMs + p.Syscall.DurationMs
			p.Transitions = append(p.Transitions, fmt.Sprintf("%s -> %s (%s)", StateRunning, StateBlocked, p.BlockedReason))
			res.Syscall = &SyscallTrigger{
				PID:         p.PID,
				ProcessName: p.Name,
				SyscallName: p.Syscall.Name,
				TriggerMs:   m.clockMs,
				DurationMs:  p.Syscall.DurationMs,
				UnblockAtMs: p.UnblockAtMs,
				Reason:      p.BlockedReason,
				IODetail:    m.syscallIO(p),
			}
			break
		}

		if p.BurstMs > 0 && p.RemainingMs == 0 {
			m.finish(p, m.clockMs)
			res.Completed = true
			break
		}
	}

	if p.State == StateRunning {
		p.State = StateReady
	}

	res.RAMFrames = m.buildRAMSummary(touchedStatus)
	return res, nil
}

func (m *Manager) pickPageForStep(p *PCB, stepIdx int, explicitPages []int) (int, error) {
	mp, ok := m.mem.Process(p.Name)
	if !ok || len(mp.Pages) == 0 {
		return 0, fmt.Errorf("%w: no virtual pages for %s", ErrProcessNotFound, p.Name)
	}
	if stepIdx < len(explicitPages) {
		page := explicitPages[stepIdx]
		if page < 0 || page >= len(mp.Pages) {
			return 0, fmt.Errorf("%w: %d (valid: 0..%d)", memory.ErrInvalidPage, page, len(mp.Pages)-1)
		}
		p.PageCursor++
		return page, nil
	}
	numPages := len(mp.Pages)
	page := (p.PageCursor*3 + p.PID) % numPages
	p.PageCursor++
	return page, nil
}

func (m *Manager) buildRAMSummary(touchedStatus map[int]string) []FrameSummary {
	vs := m.mem.VirtualStatus()
	var out []FrameSummary
	for _, f := range vs.Frames {
		if !f.Occupied {
			continue
		}
		var lastAccess int64
		if mp, ok := m.mem.Process(f.ProcessName); ok && f.LogicalPage >= 0 && f.LogicalPage < len(mp.Pages) {
			lastAccess = mp.Pages[f.LogicalPage].LastAccessMs
		}
		state := "RESIDENT"
		if st, ok := touchedStatus[f.Frame]; ok {
			state = st
		}
		out = append(out, FrameSummary{
			Frame:        f.Frame,
			PID:          f.PID,
			ProcessName:  f.ProcessName,
			LogicalPage:  f.LogicalPage,
			AccessState:  state,
			LastAccessMs: lastAccess,
		})
	}
	return out
}

func syscallReason(name string) string {
	switch name {
	case "read_disk", "write_disk", "disk_io":
		return "disk I/O"
	case "net_io", "recv", "send":
		return "network I/O"
	default:
		return "system call (" + name + ")"
	}
}
