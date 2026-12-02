package process

import (
	"fmt"
	"sort"
)

// Thread represents an execution thread inside a process.
type Thread struct {
	TID          string       `json:"tid"`
	PID          int          `json:"pid"`
	ProcessName  string       `json:"process_name"`
	State        ProcessState `json:"state"`
	WaitingMutex string       `json:"waiting_mutex,omitempty"`
}

// ThreadRef uniquely identifies a thread queued on a mutex.
type ThreadRef struct {
	TID         string `json:"tid"`
	PID         int    `json:"pid"`
	ProcessName string `json:"process_name"`
}

// Mutex models a mutual-exclusion lock guarding a critical section.
type Mutex struct {
	Name      string      `json:"name"`
	Locked    bool        `json:"locked"`
	OwnerTID  string      `json:"owner_tid,omitempty"`
	OwnerPID  int         `json:"owner_pid,omitempty"`
	OwnerProc string      `json:"owner_proc,omitempty"`
	WaitQueue []ThreadRef `json:"wait_queue,omitempty"`
}

// MutexEvent describes the outcome of a thread locking or unlocking a mutex.
type MutexEvent struct {
	TimeMs      int64
	Action      string // "lock" or "unlock"
	MutexName   string
	TID         string
	PID         int
	ProcessName string
	Acquired    bool
	HeldByTID   string
	HeldByPID   int
	WokenTID    string
	WokenPID    int
	WokenProc   string
	// ProcessBlocked is true when the lock left every thread of the process
	// waiting, so the process itself became BLOCKED.
	ProcessBlocked bool
	// WokenProcReady is true when the handover made the woken thread's
	// process READY again.
	WokenProcReady bool
}

func threadKey(procName, tid string) string {
	return procName + ":" + tid
}

// CreateThread registers a new thread in READY state inside procName.
func (m *Manager) CreateThread(procName, tid string) (Thread, error) {
	p, ok := m.procs[procName]
	if !ok {
		return Thread{}, fmt.Errorf("%w: %s", ErrProcessNotFound, procName)
	}
	if tid == "" {
		return Thread{}, fmt.Errorf("%w: thread name cannot be empty", ErrInvalidState)
	}
	key := threadKey(procName, tid)
	if existing, exists := m.threads[key]; exists {
		return *existing, nil
	}
	th := &Thread{
		TID:         tid,
		PID:         p.PID,
		ProcessName: p.Name,
		State:       StateReady,
	}
	m.threads[key] = th
	return *th, nil
}

// LockMutex attempts to acquire mutexName for thread tid of procName. If the
// mutex is already held by another thread, tid transitions automatically from
// RUNNING to BLOCKED and enters the mutex wait queue.
func (m *Manager) LockMutex(procName, tid, mutexName string) (MutexEvent, error) {
	p, ok := m.procs[procName]
	if !ok {
		return MutexEvent{}, fmt.Errorf("%w: %s", ErrProcessNotFound, procName)
	}
	if tid == "" || mutexName == "" {
		return MutexEvent{}, fmt.Errorf("%w: thread and mutex names are required", ErrInvalidState)
	}

	key := threadKey(procName, tid)
	th, exists := m.threads[key]
	if exists && th.WaitingMutex != "" {
		return MutexEvent{}, fmt.Errorf("%w: %s (%s) waits for '%s'", ErrThreadWaiting, tid, procName, th.WaitingMutex)
	}
	if mx, ok := m.mutexes[mutexName]; ok && mx.Locked && mx.OwnerProc == procName && mx.OwnerTID == tid {
		return MutexEvent{}, fmt.Errorf("%w: '%s' by %s (%s)", ErrMutexOwned, mutexName, tid, procName)
	}
	if !exists {
		th = &Thread{
			TID:         tid,
			PID:         p.PID,
			ProcessName: p.Name,
			State:       StateRunning,
		}
		m.threads[key] = th
	} else {
		th.State = StateRunning
	}

	m.clockMs++
	m.checkUnblocks()
	mx, exists := m.mutexes[mutexName]
	if !exists {
		mx = &Mutex{Name: mutexName}
		m.mutexes[mutexName] = mx
	}

	if !mx.Locked {
		mx.Locked = true
		mx.OwnerTID = tid
		mx.OwnerPID = p.PID
		mx.OwnerProc = p.Name
		th.State = StateRunning
		th.WaitingMutex = ""
		return MutexEvent{
			TimeMs:      m.clockMs,
			Action:      "lock",
			MutexName:   mutexName,
			TID:         tid,
			PID:         p.PID,
			ProcessName: p.Name,
			Acquired:    true,
		}, nil
	}

	// Mutex is already held: automatic RUNNING -> BLOCKED transition.
	th.State = StateBlocked
	th.WaitingMutex = mutexName
	mx.WaitQueue = append(mx.WaitQueue, ThreadRef{
		TID:         tid,
		PID:         p.PID,
		ProcessName: p.Name,
	})
	return MutexEvent{
		TimeMs:         m.clockMs,
		Action:         "lock",
		MutexName:      mutexName,
		TID:            tid,
		PID:            p.PID,
		ProcessName:    p.Name,
		Acquired:       false,
		HeldByTID:      mx.OwnerTID,
		HeldByPID:      mx.OwnerPID,
		ProcessBlocked: m.blockIfAllWait(p, mutexName),
	}, nil
}

// blockIfAllWait makes p BLOCKED when none of its threads can run because
// all of them wait for mutexes. It reports whether it did.
func (m *Manager) blockIfAllWait(p *PCB, mutexName string) bool {
	if p.State == StateBlocked || p.State == StateDone || p.State == StateNew {
		return false
	}
	for _, th := range m.threads {
		if th.ProcessName == p.Name && th.State != StateBlocked {
			return false
		}
	}
	p.Transitions = append(p.Transitions, fmt.Sprintf("%s -> %s (mutex '%s')", p.State, StateBlocked, mutexName))
	p.State = StateBlocked
	p.WaitingMutex = mutexName
	p.BlockedReason = fmt.Sprintf("waiting for mutex '%s'", mutexName)
	p.UnblockAtMs = 0
	return true
}

// UnlockMutex releases mutexName held by tid and wakes the next queued thread,
// if any, transferring ownership cleanly.
func (m *Manager) UnlockMutex(procName, tid, mutexName string) (MutexEvent, error) {
	p, ok := m.procs[procName]
	if !ok {
		return MutexEvent{}, fmt.Errorf("%w: %s", ErrProcessNotFound, procName)
	}
	mx, exists := m.mutexes[mutexName]
	if !exists || !mx.Locked || mx.OwnerProc != procName || mx.OwnerTID != tid {
		return MutexEvent{}, fmt.Errorf("%w: '%s' by %s (%s)", ErrMutexNotHeld, mutexName, tid, procName)
	}

	m.clockMs++
	m.checkUnblocks()
	if th, ok := m.threads[threadKey(procName, tid)]; ok {
		th.State = StateReady
	}

	ev := MutexEvent{
		TimeMs:      m.clockMs,
		Action:      "unlock",
		MutexName:   mutexName,
		TID:         tid,
		PID:         p.PID,
		ProcessName: p.Name,
	}

	if next, readied, ok := m.handOver(mx); ok {
		ev.WokenTID = next.TID
		ev.WokenPID = next.PID
		ev.WokenProc = next.ProcessName
		ev.WokenProcReady = readied
	}
	return ev, nil
}

// handOver gives mx to the first thread in its wait queue, which wakes up
// (and so does its process, if it was blocked on mutexes; readied reports
// that), or unlocks it when nobody waits.
func (m *Manager) handOver(mx *Mutex) (next ThreadRef, readied, ok bool) {
	if len(mx.WaitQueue) == 0 {
		mx.Locked = false
		mx.OwnerTID = ""
		mx.OwnerPID = 0
		mx.OwnerProc = ""
		return ThreadRef{}, false, false
	}
	next = mx.WaitQueue[0]
	mx.WaitQueue = mx.WaitQueue[1:]
	mx.Locked = true
	mx.OwnerTID = next.TID
	mx.OwnerPID = next.PID
	mx.OwnerProc = next.ProcessName
	if nth, ok := m.threads[threadKey(next.ProcessName, next.TID)]; ok {
		nth.State = StateReady
		nth.WaitingMutex = ""
	}
	if q, ok := m.procs[next.ProcessName]; ok && q.State == StateBlocked && q.WaitingMutex != "" {
		q.Transitions = append(q.Transitions, fmt.Sprintf("%s -> %s (mutex '%s' acquired)", StateBlocked, StateReady, mx.Name))
		q.State = StateReady
		q.WaitingMutex = ""
		q.BlockedReason = ""
		readied = true
	}
	return next, readied, true
}

// Threads returns all threads sorted by PID and TID.
func (m *Manager) Threads() []Thread {
	out := make([]Thread, 0, len(m.threads))
	for _, th := range m.threads {
		out = append(out, *th)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PID != out[j].PID {
			return out[i].PID < out[j].PID
		}
		return out[i].TID < out[j].TID
	})
	return out
}

// Mutexes returns all mutexes sorted by name.
func (m *Manager) Mutexes() []Mutex {
	out := make([]Mutex, 0, len(m.mutexes))
	for _, mx := range m.mutexes {
		cm := *mx
		cm.WaitQueue = append([]ThreadRef(nil), mx.WaitQueue...)
		out = append(out, cm)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
