package process

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Mariojamjam/practice-os/core/memory"
)

// ScheduleAlgorithm names a supported CPU scheduling policy.
type ScheduleAlgorithm string

const (
	SchedPriorityRR ScheduleAlgorithm = "Priority_RR"
	SchedRR         ScheduleAlgorithm = "RR"
	SchedPriority   ScheduleAlgorithm = "Priority"
)

// EventKind distinguishes CPU execution slices from asynchronous I/O events.
type EventKind string

const (
	EventSlice     EventKind = "slice"
	EventIOUnblock EventKind = "io_unblock"
	EventIdle      EventKind = "idle"
)

// SliceReason explains why a running CPU slice ended.
type SliceReason string

const (
	SliceQuantum   SliceReason = "quantum"
	SliceSyscall   SliceReason = "syscall"
	SliceCompleted SliceReason = "completed"
	SlicePreempted SliceReason = "preempted"
)

// TimelineEvent records one CPU slice or I/O transition on the scheduling timeline.
type TimelineEvent struct {
	Kind        EventKind
	StartMs     int64
	EndMs       int64
	TimeMs      int64
	PID         int
	ProcessName string
	Priority    int
	Reason      SliceReason
	QuantumMs   int64
	UnblockAtMs int64
	SyscallName string
	IODetail    string
	PreemptedBy int
	QueueEmpty  bool
}

// QueueGroup summarizes one priority level in the initial ready queue.
type QueueGroup struct {
	Priority  int
	Processes []QueueItem
}

// QueueItem describes one process in the initial ready queue.
type QueueItem struct {
	PID     int
	Name    string
	BurstMs int64
}

// ProcessMetric holds final scheduling metrics for one completed process.
type ProcessMetric struct {
	PID          int
	Name         string
	Priority     int
	ArrivalMs    int64
	BurstMs      int64
	FinishMs     int64
	WaitMs       int64
	BlockedMs    int64
	TurnaroundMs int64
}

// MutexWait describes a process blocked on a mutex when the scheduler
// stopped.
type MutexWait struct {
	PID         int
	Name        string
	Mutex       string
	OwnerPID    int
	OwnerThread string
}

// ScheduleReport is the complete output of a scheduling run.
type ScheduleReport struct {
	Algorithm       ScheduleAlgorithm
	QuantumMs       int64
	InitialQueues   []QueueGroup
	Timeline        []TimelineEvent
	Metrics         []ProcessMetric
	AvgWaitMs       float64
	AvgTurnaroundMs float64
	ContextSwitches int
	CPUUtilization  float64
	TotalTimeMs     int64
	CPUBusyMs       int64
	PageHits        int
	PageFaults      int
	// Deadlock lists the processes left blocked on mutexes when nothing
	// else could run; the run stopped there and they have no metrics.
	Deadlock []MutexWait
}

// ParseScheduleAlgorithm normalizes algorithm names (case-insensitive).
func ParseScheduleAlgorithm(name string) (ScheduleAlgorithm, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "priority_rr", "priority-rr", "priority+rr":
		return SchedPriorityRR, nil
	case "rr", "round_robin", "round-robin":
		return SchedRR, nil
	case "priority", "prio":
		return SchedPriority, nil
	default:
		return "", fmt.Errorf("%w: unknown algorithm %q (valid: Priority_RR, RR, Priority)", ErrInvalidSchedule, name)
	}
}

// Schedule runs the discrete-time CPU scheduler until every runnable process
// completes, integrating virtual-memory paging and I/O syscall blocking.
func (m *Manager) Schedule(alg ScheduleAlgorithm, quantumMs int64) (ScheduleReport, error) {
	if alg == "" {
		alg = ScheduleAlgorithm(m.cfg.Scheduler)
	}
	normAlg, err := ParseScheduleAlgorithm(string(alg))
	if err != nil {
		return ScheduleReport{}, err
	}
	if quantumMs <= 0 {
		quantumMs = m.cfg.QuantumMs
	}
	if quantumMs <= 0 {
		return ScheduleReport{}, fmt.Errorf("%w: quantum must be > 0", ErrInvalidSchedule)
	}

	var runnable []*PCB
	for _, p := range m.Processes() {
		if p.State != StateDone && p.RemainingMs > 0 {
			runnable = append(runnable, p)
		}
	}
	if len(runnable) == 0 {
		return ScheduleReport{}, ErrNoProcesses
	}

	t := m.clockMs
	startClock := t
	queues := make(map[int][]*PCB)

	// Admit initial ready processes into priority queues.
	for _, p := range runnable {
		if p.State == StateRunning {
			p.State = StateReady
		}
		if p.State == StateReady || (p.State == StateNew && p.ArrivalMs <= t) {
			if p.State == StateNew {
				p.State = StateReady
				p.Transitions = append(p.Transitions, fmt.Sprintf("%s -> %s", StateNew, StateReady))
			}
			qk := queueKey(p, normAlg)
			queues[qk] = append(queues[qk], p)
		}
	}

	initialQueues := snapshotQueues(queues, normAlg)

	var timeline []TimelineEvent
	var current *PCB
	var sliceStart int64
	var quantumUsed int64
	var cpuBusyMs int64
	var lastDispatchedPID int
	var contextSwitches int
	var pageHits, pageFaults int
	var deadlock []MutexWait

	const maxTicks = 100000
	for tickCount := 0; tickCount < maxTicks && hasIncomplete(runnable); tickCount++ {
		// 1. Process I/O syscall completions at tick t.
		for _, p := range runnable {
			if p.State == StateBlocked && p.WaitingMutex == "" && t >= p.UnblockAtMs {
				p.BlockedMs += p.Syscall.DurationMs
				p.State = StateReady
				p.BlockedReason = ""
				p.Transitions = append(p.Transitions, fmt.Sprintf("%s -> %s (I/O done)", StateBlocked, StateReady))
				qk := queueKey(p, normAlg)
				queues[qk] = append(queues[qk], p)
				timeline = append(timeline, TimelineEvent{
					Kind:        EventIOUnblock,
					TimeMs:      t,
					PID:         p.PID,
					ProcessName: p.Name,
					Priority:    p.Priority,
					SyscallName: p.Syscall.Name,
				})
				if current != nil && normAlg != SchedRR && p.Priority < current.Priority {
					timeline = append(timeline, TimelineEvent{
						Kind:        EventSlice,
						StartMs:     sliceStart,
						EndMs:       t,
						PID:         current.PID,
						ProcessName: current.Name,
						Priority:    current.Priority,
						Reason:      SlicePreempted,
						PreemptedBy: p.PID,
					})
					current.State = StateReady
					ck := queueKey(current, normAlg)
					queues[ck] = append(queues[ck], current)
					current = nil
				}
			}
		}

		// 2. Admit newly arrived processes at tick t.
		for _, p := range runnable {
			if p.State == StateNew && t >= p.ArrivalMs {
				p.State = StateReady
				p.Transitions = append(p.Transitions, fmt.Sprintf("%s -> %s", StateNew, StateReady))
				qk := queueKey(p, normAlg)
				queues[qk] = append(queues[qk], p)
				if current != nil && normAlg != SchedRR && p.Priority < current.Priority {
					timeline = append(timeline, TimelineEvent{
						Kind:        EventSlice,
						StartMs:     sliceStart,
						EndMs:       t,
						PID:         current.PID,
						ProcessName: current.Name,
						Priority:    current.Priority,
						Reason:      SlicePreempted,
						PreemptedBy: p.PID,
					})
					current.State = StateReady
					ck := queueKey(current, normAlg)
					queues[ck] = append(queues[ck], current)
					current = nil
				}
			}
		}

		// 3. Dispatch next ready process if CPU is free.
		if current == nil {
			if next := popHighestPriority(queues); next != nil {
				if lastDispatchedPID != 0 && lastDispatchedPID != next.PID {
					contextSwitches++
				}
				lastDispatchedPID = next.PID
				current = next
				current.State = StateRunning
				current.Transitions = append(current.Transitions, fmt.Sprintf("%s -> %s", StateReady, StateRunning))
				sliceStart = t
				quantumUsed = 0
			}
		}
		if current == nil && !pendingWork(runnable) {
			deadlock = m.mutexWaits(runnable)
			break
		}

		// 4. Advance 1ms of simulated time.
		t++

		if current == nil {
			if len(timeline) > 0 && timeline[len(timeline)-1].Kind == EventIdle && timeline[len(timeline)-1].EndMs == t-1 {
				timeline[len(timeline)-1].EndMs = t
			} else {
				timeline = append(timeline, TimelineEvent{
					Kind:    EventIdle,
					StartMs: t - 1,
					EndMs:   t,
				})
			}
			continue
		}

		cpuBusyMs++
		current.ExecutedMs++
		current.RemainingMs--
		quantumUsed++

		// Perform one virtual-memory page access for normal paged processes.
		if current.Type == memory.TypeNormal {
			if page, err := m.pickPageForStep(current, 0, nil); err == nil {
				if ms, err := m.mem.AccessPageAt(current.Name, page, t, false); err == nil {
					if ms.Hit {
						pageHits++
					} else {
						pageFaults++
					}
				}
			}
		}

		// 5. Evaluate completion, syscall block, or quantum expiration.
		switch {
		case current.RemainingMs == 0:
			m.finish(current, t)
			qEmpty := normAlg != SchedRR && len(queues[current.Priority]) == 0 && !hasActiveInPriority(runnable, current.Priority)
			timeline = append(timeline, TimelineEvent{
				Kind:        EventSlice,
				StartMs:     sliceStart,
				EndMs:       t,
				PID:         current.PID,
				ProcessName: current.Name,
				Priority:    current.Priority,
				Reason:      SliceCompleted,
				QueueEmpty:  qEmpty,
			})
			current = nil

		case current.Syscall.Mode != SyscallNone && !current.Syscall.Triggered && current.ExecutedMs == current.Syscall.TriggerAtMs:
			current.Syscall.Triggered = true
			current.State = StateBlocked
			current.BlockedReason = syscallReason(current.Syscall.Name)
			current.UnblockAtMs = t + current.Syscall.DurationMs
			current.Transitions = append(current.Transitions, fmt.Sprintf("%s -> %s (%s)", StateRunning, StateBlocked, current.BlockedReason))
			timeline = append(timeline, TimelineEvent{
				Kind:        EventSlice,
				StartMs:     sliceStart,
				EndMs:       t,
				PID:         current.PID,
				ProcessName: current.Name,
				Priority:    current.Priority,
				Reason:      SliceSyscall,
				UnblockAtMs: current.UnblockAtMs,
				SyscallName: current.Syscall.Name,
				IODetail:    m.syscallIO(current),
			})
			current = nil

		case normAlg != SchedPriority && quantumUsed >= quantumMs:
			current.State = StateReady
			current.Transitions = append(current.Transitions, fmt.Sprintf("%s -> %s (Quantum)", StateRunning, StateReady))
			ck := queueKey(current, normAlg)
			queues[ck] = append(queues[ck], current)
			timeline = append(timeline, TimelineEvent{
				Kind:        EventSlice,
				StartMs:     sliceStart,
				EndMs:       t,
				PID:         current.PID,
				ProcessName: current.Name,
				Priority:    current.Priority,
				Reason:      SliceQuantum,
				QuantumMs:   quantumMs,
			})
			current = nil
		}
	}

	m.clockMs = t
	totalTime := t - startClock

	// Build final metrics sorted by priority then PID (matching queue order).
	sort.Slice(runnable, func(i, j int) bool {
		if runnable[i].Priority != runnable[j].Priority {
			return runnable[i].Priority < runnable[j].Priority
		}
		return runnable[i].PID < runnable[j].PID
	})

	var metrics []ProcessMetric
	var sumWT, sumTAT int64
	for _, p := range runnable {
		if p.State != StateDone {
			continue
		}
		tat := p.FinishMs - p.ArrivalMs
		// Waiting time is the part of the turnaround spent neither on the
		// CPU nor blocked on I/O, including time spent ready before this
		// run (for example while other commands advanced the clock).
		wt := max(tat-p.BurstMs-p.BlockedMs, 0)
		metrics = append(metrics, ProcessMetric{
			PID:          p.PID,
			Name:         p.Name,
			Priority:     p.Priority,
			ArrivalMs:    p.ArrivalMs,
			BurstMs:      p.BurstMs,
			FinishMs:     p.FinishMs,
			WaitMs:       wt,
			BlockedMs:    p.BlockedMs,
			TurnaroundMs: tat,
		})
		sumWT += wt
		sumTAT += tat
	}

	n := float64(max(len(metrics), 1))
	cpuUtil := 0.0
	if totalTime > 0 {
		cpuUtil = float64(cpuBusyMs) * 100 / float64(totalTime)
	}

	return ScheduleReport{
		Algorithm:       normAlg,
		QuantumMs:       quantumMs,
		InitialQueues:   initialQueues,
		Timeline:        timeline,
		Metrics:         metrics,
		AvgWaitMs:       float64(sumWT) / n,
		AvgTurnaroundMs: float64(sumTAT) / n,
		ContextSwitches: contextSwitches,
		CPUUtilization:  cpuUtil,
		TotalTimeMs:     totalTime,
		CPUBusyMs:       cpuBusyMs,
		PageHits:        pageHits,
		PageFaults:      pageFaults,
		Deadlock:        deadlock,
	}, nil
}

// pendingWork reports whether an idle CPU will get work later: a process
// still to arrive or one waiting for I/O. Processes blocked on mutexes
// only wake when another thread unlocks, which cannot happen while no
// process runs.
func pendingWork(procs []*PCB) bool {
	for _, p := range procs {
		if p.State == StateNew || (p.State == StateBlocked && p.WaitingMutex == "") {
			return true
		}
	}
	return false
}

// mutexWaits describes the processes blocked on mutexes.
func (m *Manager) mutexWaits(procs []*PCB) []MutexWait {
	var out []MutexWait
	for _, p := range procs {
		if p.State != StateBlocked || p.WaitingMutex == "" {
			continue
		}
		w := MutexWait{PID: p.PID, Name: p.Name, Mutex: p.WaitingMutex}
		if mx, ok := m.mutexes[p.WaitingMutex]; ok {
			w.OwnerPID, w.OwnerThread = mx.OwnerPID, mx.OwnerTID
		}
		out = append(out, w)
	}
	return out
}

func queueKey(p *PCB, alg ScheduleAlgorithm) int {
	if alg == SchedRR {
		return 0
	}
	return p.Priority
}

func snapshotQueues(queues map[int][]*PCB, alg ScheduleAlgorithm) []QueueGroup {
	keys := make([]int, 0, len(queues))
	for k, list := range queues {
		if len(list) > 0 {
			keys = append(keys, k)
		}
	}
	sort.Ints(keys)
	var out []QueueGroup
	for _, k := range keys {
		prio := k
		if alg == SchedRR {
			prio = 0
		}
		grp := QueueGroup{Priority: prio}
		for _, p := range queues[k] {
			grp.Processes = append(grp.Processes, QueueItem{
				PID:     p.PID,
				Name:    p.Name,
				BurstMs: p.RemainingMs,
			})
		}
		out = append(out, grp)
	}
	return out
}

func popHighestPriority(queues map[int][]*PCB) *PCB {
	keys := make([]int, 0, len(queues))
	for k, list := range queues {
		if len(list) > 0 {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Ints(keys)
	top := keys[0]
	p := queues[top][0]
	queues[top] = queues[top][1:]
	return p
}

func hasIncomplete(procs []*PCB) bool {
	for _, p := range procs {
		if p.State != StateDone {
			return true
		}
	}
	return false
}

func hasActiveInPriority(procs []*PCB, prio int) bool {
	for _, p := range procs {
		if p.Priority == prio && p.State != StateDone {
			return true
		}
	}
	return false
}
