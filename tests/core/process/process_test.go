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
		t.Fatalf("expected App_Web state BLOQUEADO, got %s", pcb.State)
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
		t.Fatalf("expected T2 BLOQUEADO, got %s", t2State)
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
