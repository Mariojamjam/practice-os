package process_test

import (
	"errors"
	"testing"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/memory"
	"github.com/Mariojamjam/practice-os/core/process"
)

func newManager(t *testing.T, dynamicFrames int) (*process.Manager, *memory.Manager) {
	t.Helper()
	mem, err := memory.New(memory.Config{
		ReservedSize: 4 * config.MB,
		KernelSize:   1 * config.MB,
		DynamicSize:  int64(dynamicFrames) * 4 * config.KB,
		PageSize:     4 * config.KB,
		Algorithm:    memory.AlgLRU,
	})
	if err != nil {
		t.Fatal(err)
	}
	pm := process.New(mem, process.Config{
		Scheduler:   string(process.SchedPriorityRR),
		QuantumMs:   2,
		DefaultSize: 32 * config.KB,
	}, 42)
	return pm, mem
}

func TestParseSyscallAndDuration(t *testing.T) {
	sc, err := process.ParseSyscall("read_disk at 3ms (duration: 4ms)")
	if err != nil || sc.Mode != process.SyscallScheduled || sc.Name != "read_disk" || sc.TriggerAtMs != 3 || sc.DurationMs != 4 {
		t.Fatalf("unexpected scheduled syscall: %+v, %v", sc, err)
	}
	rnd, err := process.ParseSyscall("random")
	if err != nil || rnd.Mode != process.SyscallRandom {
		t.Fatalf("unexpected random syscall: %+v, %v", rnd, err)
	}
	if _, err := process.ParseSyscall("invalid syntax"); !errors.Is(err, process.ErrInvalidSyscall) {
		t.Fatalf("expected ErrInvalidSyscall, got %v", err)
	}
	if d, err := process.ParseDurationMs("8ms"); err != nil || d != 8 {
		t.Fatalf("ParseDurationMs(8ms) = %d, %v", d, err)
	}
}

func TestLifecyclePagingAndSyscallBlock(t *testing.T) {
	pm, _ := newManager(t, 3)

	sc, _ := process.ParseSyscall("read_disk at 3ms (duration: 4ms)")
	c1, err := pm.Create(process.CreateOptions{
		Name:     "App_Web",
		BurstMs:  8,
		Priority: 1,
		Syscall:  sc,
	})
	if err != nil || c1.PCB.PID != 101 || c1.PCB.State != process.StateReady {
		t.Fatalf("unexpected c1: %+v, %v", c1, err)
	}
	if _, err := pm.Create(process.CreateOptions{
		Name:     "App_Render",
		BurstMs:  5,
		Priority: 2,
	}); err != nil {
		t.Fatal(err)
	}

	// Preload 2 pages for App_Render so 1 frame remains free.
	if _, err := pm.RunSimulation("App_Render", 2, []int{0, 1}); err != nil {
		t.Fatal(err)
	}

	// Run 3 steps for App_Web: P2 (free frame), P2 (HIT), P4 (LRU evicts App_Render P0) + Syscall block at executed=3ms.
	sim, err := pm.RunSimulation("App_Web", 3, []int{2, 2, 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(sim.Steps) != 3 {
		t.Fatalf("expected 3 steps, got %d", len(sim.Steps))
	}
	if sim.Steps[0].MemStep.Hit || !sim.Steps[1].MemStep.Hit || sim.Steps[2].MemStep.Hit || !sim.Steps[2].MemStep.Replaced {
		t.Fatalf("unexpected paging sequence: %+v", sim.Steps)
	}
	if sim.Steps[2].MemStep.Victim == nil || sim.Steps[2].MemStep.Victim.ProcessName != "App_Render" || sim.Steps[2].MemStep.Victim.LogicalPage != 0 {
		t.Fatalf("expected LRU victim App_Render P0, got %+v", sim.Steps[2].MemStep.Victim)
	}
	if sim.Syscall == nil || sim.Syscall.DurationMs != 4 || sim.Syscall.UnblockAtMs != sim.Syscall.TriggerMs+4 {
		t.Fatalf("expected syscall trigger on step 3, got %+v", sim.Syscall)
	}
	pcb, _ := pm.Process("App_Web")
	if pcb.State != process.StateBlocked {
		t.Fatalf("expected App_Web state BLOCKED, got %s", pcb.State)
	}
}

func TestThreadMutexContentionAndWakeup(t *testing.T) {
	pm, _ := newManager(t, 4)
	if _, err := pm.Create(process.CreateOptions{Name: "App_Render", BurstMs: 5, Priority: 2}); err != nil {
		t.Fatal(err)
	}

	ev1, err := pm.LockMutex("App_Render", "T1", "Buffer_Video")
	if err != nil || !ev1.Acquired {
		t.Fatalf("expected T1 to acquire mutex, got %+v, %v", ev1, err)
	}
	ev2, err := pm.LockMutex("App_Render", "T2", "Buffer_Video")
	if err != nil || ev2.Acquired || ev2.HeldByTID != "T1" {
		t.Fatalf("expected T2 to block on T1, got %+v, %v", ev2, err)
	}

	var t2State process.ProcessState
	for _, th := range pm.Threads() {
		if th.TID == "T2" {
			t2State = th.State
		}
	}
	if t2State != process.StateBlocked {
		t.Fatalf("expected T2 BLOCKED, got %s", t2State)
	}

	ev3, err := pm.UnlockMutex("App_Render", "T1", "Buffer_Video")
	if err != nil || ev3.WokenTID != "T2" {
		t.Fatalf("expected unlock to wake T2, got %+v, %v", ev3, err)
	}
	if _, err := pm.UnlockMutex("App_Render", "T1", "Buffer_Video"); !errors.Is(err, process.ErrMutexNotHeld) {
		t.Fatalf("expected ErrMutexNotHeld on double unlock, got %v", err)
	}
}

func TestPriorityRRSchedulerMetrics(t *testing.T) {
	pm, _ := newManager(t, 4)
	sc, _ := process.ParseSyscall("read_disk at 3ms (duration: 4ms)")

	if _, err := pm.Create(process.CreateOptions{Name: "App_Web", BurstMs: 8, Priority: 1, Syscall: sc}); err != nil {
		t.Fatal(err)
	}
	if _, err := pm.Create(process.CreateOptions{Name: "App_Render", BurstMs: 5, Priority: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := pm.Create(process.CreateOptions{Name: "App_API", BurstMs: 4, Priority: 1}); err != nil {
		t.Fatal(err)
	}

	rep, err := pm.Schedule(process.SchedPriorityRR, 2)
	if err != nil {
		t.Fatal(err)
	}
	if rep.CPUBusyMs != 17 || rep.TotalTimeMs != 17 || rep.CPUUtilization != 100 {
		t.Fatalf("unexpected CPU totals: busy=%d total=%d util=%.1f", rep.CPUBusyMs, rep.TotalTimeMs, rep.CPUUtilization)
	}
	if rep.ContextSwitches != 6 {
		t.Fatalf("expected 6 context switches, got %d", rep.ContextSwitches)
	}
	if len(rep.Metrics) != 3 {
		t.Fatalf("expected 3 process metrics, got %d", len(rep.Metrics))
	}
	for _, m := range rep.Metrics {
		if m.TurnaroundMs != m.BurstMs+m.WaitMs+m.BlockedMs {
			t.Errorf("PID %d invariant broken: TAT=%d != Burst(%d)+WT(%d)+Blocked(%d)",
				m.PID, m.TurnaroundMs, m.BurstMs, m.WaitMs, m.BlockedMs)
		}
	}
}

func create(t *testing.T, pm *process.Manager, opts process.CreateOptions) {
	t.Helper()
	if _, err := pm.Create(opts); err != nil {
		t.Fatalf("Create %s: %v", opts.Name, err)
	}
}

// A process created after a run arrives at the current clock, so its
// turnaround counts from its creation.
func TestSecondRunMeasuresFromArrival(t *testing.T) {
	pm, _ := newManager(t, 8)
	create(t, pm, process.CreateOptions{Name: "first", BurstMs: 4, Priority: 1})
	if _, err := pm.Schedule(process.SchedPriorityRR, 2); err != nil {
		t.Fatal(err)
	}
	create(t, pm, process.CreateOptions{Name: "second", BurstMs: 3, Priority: 1})
	rep, err := pm.Schedule(process.SchedPriorityRR, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Metrics) != 1 || rep.Metrics[0].ArrivalMs != 4 || rep.Metrics[0].TurnaroundMs != 3 {
		t.Errorf("second run metrics = %+v, want arrival 4 and turnaround 3", rep.Metrics)
	}
}

func TestMutexMisuseIsRefused(t *testing.T) {
	pm, _ := newManager(t, 4)
	create(t, pm, process.CreateOptions{Name: "p", BurstMs: 5})
	if _, err := pm.LockMutex("p", "T1", "m"); err != nil {
		t.Fatal(err)
	}
	if _, err := pm.LockMutex("p", "T1", "m"); !errors.Is(err, process.ErrMutexOwned) {
		t.Errorf("relock by the owner = %v", err)
	}
	if _, err := pm.LockMutex("p", "T2", "m"); err != nil {
		t.Fatal(err)
	}
	if _, err := pm.LockMutex("p", "T2", "m"); !errors.Is(err, process.ErrThreadWaiting) {
		t.Errorf("second wait = %v", err)
	}
	if mx := pm.Mutexes(); len(mx[0].WaitQueue) != 1 {
		t.Errorf("wait queue = %+v", mx[0].WaitQueue)
	}
}

func TestTerminatingTheOwnerWakesTheNextWaiter(t *testing.T) {
	pm, _ := newManager(t, 4)
	create(t, pm, process.CreateOptions{Name: "owner", BurstMs: 5})
	create(t, pm, process.CreateOptions{Name: "waiter", BurstMs: 5})
	if _, err := pm.LockMutex("owner", "T1", "m"); err != nil {
		t.Fatal(err)
	}
	if _, err := pm.LockMutex("waiter", "T1", "m"); err != nil {
		t.Fatal(err)
	}
	pm.Terminate("owner")
	mx := pm.Mutexes()[0]
	if !mx.Locked || mx.OwnerProc != "waiter" || len(mx.WaitQueue) != 0 {
		t.Errorf("mutex after the owner died = %+v", mx)
	}
	for _, th := range pm.Threads() {
		if th.ProcessName == "waiter" && th.State == process.StateBlocked {
			t.Error("the waiter is still blocked")
		}
	}
}

func TestFinishedProcessesFreeTheirMemory(t *testing.T) {
	pm, mem := newManager(t, 4)
	create(t, pm, process.CreateOptions{Name: "p", BurstMs: 3, Size: 8 * config.KB})
	if _, err := pm.RunSimulation("p", 3, nil); err != nil {
		t.Fatal(err)
	}
	if p, _ := pm.Process("p"); p.State != process.StateDone {
		t.Fatalf("state = %s", p.State)
	}
	if _, ok := mem.Process("p"); ok {
		t.Error("memory still holds the finished process")
	}
	if vs := mem.VirtualStatus(); vs.UsedFrames != 0 {
		t.Errorf("frames still used: %d", vs.UsedFrames)
	}
}

func TestSyscallMustComeBeforeTheEndOfTheBurst(t *testing.T) {
	pm, _ := newManager(t, 4)
	for _, at := range []int64{5, 9} {
		_, err := pm.Create(process.CreateOptions{Name: "p", BurstMs: 5,
			Syscall: process.SyscallSpec{Mode: process.SyscallScheduled, Name: "read_disk", TriggerAtMs: at, DurationMs: 2}})
		if !errors.Is(err, process.ErrInvalidSyscall) {
			t.Errorf("syscall at %dms of a 5ms burst = %v", at, err)
		}
	}
	create(t, pm, process.CreateOptions{Name: "ok", BurstMs: 5,
		Syscall: process.SyscallSpec{Mode: process.SyscallScheduled, Name: "read_disk", TriggerAtMs: 4, DurationMs: 2}})
}

func state(t *testing.T, pm *process.Manager, name string) process.ProcessState {
	t.Helper()
	p, ok := pm.Process(name)
	if !ok {
		t.Fatalf("no process %s", name)
	}
	return p.State
}

func TestProcessBlocksWhenAllThreadsWait(t *testing.T) {
	pm, _ := newManager(t, 8)
	create(t, pm, process.CreateOptions{Name: "owner", BurstMs: 4})
	create(t, pm, process.CreateOptions{Name: "waiter", BurstMs: 4})
	if _, err := pm.LockMutex("owner", "T1", "m"); err != nil {
		t.Fatal(err)
	}
	ev, err := pm.LockMutex("waiter", "T1", "m")
	if err != nil || !ev.ProcessBlocked || state(t, pm, "waiter") != process.StateBlocked {
		t.Fatalf("lock = %+v, %v; waiter %s", ev, err, state(t, pm, "waiter"))
	}
	if _, err := pm.RunSimulation("waiter", 1, nil); !errors.Is(err, process.ErrInvalidState) {
		t.Errorf("running a mutex-blocked process = %v", err)
	}
	ev, err = pm.UnlockMutex("owner", "T1", "m")
	if err != nil || !ev.WokenProcReady || state(t, pm, "waiter") != process.StateReady {
		t.Fatalf("unlock = %+v, %v; waiter %s", ev, err, state(t, pm, "waiter"))
	}
}

func TestSchedulerStopsOnDeadlock(t *testing.T) {
	pm, _ := newManager(t, 8)
	for _, n := range []string{"A", "B", "C"} {
		create(t, pm, process.CreateOptions{Name: n, BurstMs: 3, Priority: 1})
	}
	for _, step := range [][3]string{{"A", "T1", "m1"}, {"B", "T1", "m2"}, {"A", "T1", "m2"}, {"B", "T1", "m1"}} {
		if _, err := pm.LockMutex(step[0], step[1], step[2]); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := pm.Schedule(process.SchedPriorityRR, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Deadlock) != 2 || len(rep.Metrics) != 1 || rep.Metrics[0].Name != "C" {
		t.Errorf("deadlock = %+v, metrics = %+v", rep.Deadlock, rep.Metrics)
	}
	if state(t, pm, "C") != process.StateDone || state(t, pm, "A") != process.StateBlocked {
		t.Errorf("states: A %s, C %s", state(t, pm, "A"), state(t, pm, "C"))
	}
}

// WT + burst + I/O time = TAT, even when the process waited while other
// commands advanced the clock.
func TestWaitingTimeAddsUpToTurnaround(t *testing.T) {
	pm, _ := newManager(t, 8)
	create(t, pm, process.CreateOptions{Name: "io", BurstMs: 4, Priority: 1,
		Syscall: process.SyscallSpec{Mode: process.SyscallScheduled, Name: "read_disk", TriggerAtMs: 2, DurationMs: 3}})
	create(t, pm, process.CreateOptions{Name: "late", BurstMs: 2, Priority: 2})
	if _, err := pm.LockMutex("io", "T1", "m"); err != nil { // advances the clock
		t.Fatal(err)
	}
	if _, err := pm.UnlockMutex("io", "T1", "m"); err != nil {
		t.Fatal(err)
	}
	rep, err := pm.Schedule(process.SchedPriorityRR, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range rep.Metrics {
		if m.WaitMs+m.BurstMs+m.BlockedMs != m.TurnaroundMs {
			t.Errorf("%s: WT %d + burst %d + I/O %d != TAT %d", m.Name, m.WaitMs, m.BurstMs, m.BlockedMs, m.TurnaroundMs)
		}
	}
}

func TestSyscallsReachTheHandler(t *testing.T) {
	pm, _ := newManager(t, 8)
	var calls []string
	pm.SetIOHandler(func(pid int, name string) (string, error) {
		calls = append(calls, name)
		return "read of disk block 1", nil
	})
	create(t, pm, process.CreateOptions{Name: "p", BurstMs: 4,
		Syscall: process.SyscallSpec{Mode: process.SyscallScheduled, Name: "read_disk", TriggerAtMs: 2, DurationMs: 1}})
	rep, err := pm.Schedule(process.SchedPriorityRR, 4)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range rep.Timeline {
		found = found || (ev.Reason == process.SliceSyscall && ev.IODetail == "read of disk block 1")
	}
	if len(calls) != 1 || !found {
		t.Errorf("calls = %v, syscall event found = %v", calls, found)
	}
}
