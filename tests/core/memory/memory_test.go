package memory_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/memory"
)

func defaultCfg(dynamicPages int) memory.Config {
	return memory.Config{
		ReservedSize: 4 * config.MB,
		KernelSize:   1 * config.MB,
		DynamicSize:  int64(dynamicPages) * 4 * config.KB,
		PageSize:     4 * config.KB,
		Algorithm:    memory.AlgLRU,
	}
}

func TestReservedContiguousAndCompaction(t *testing.T) {
	m, err := memory.New(defaultCfg(4))
	if err != nil {
		t.Fatal(err)
	}

	r1, err := m.CreateProcess("Kernel_DiskDriver", memory.TypeCritical, 512*config.KB)
	if err != nil || r1.ReservedSeg.Start != 1*config.MB {
		t.Fatalf("r1 = %+v, err = %v", r1, err)
	}
	r2, err := m.CreateProcess("Kernel_NetDriver", memory.TypeCritical, 1024*config.KB)
	if err != nil || r2.ReservedSeg.Start != 1536*config.KB {
		t.Fatalf("r2 = %+v, err = %v", r2, err)
	}
	r3, err := m.CreateProcess("Kernel_CryptoEngine", memory.TypeCritical, 512*config.KB)
	if err != nil || r3.ReservedSeg.Start != 2560*config.KB {
		t.Fatalf("r3 = %+v, err = %v", r3, err)
	}

	if _, err := m.TerminateProcess("Kernel_NetDriver"); err != nil {
		t.Fatal(err)
	}

	st := m.ReservedStatus()
	if !st.ExternalFrag || st.FreeHoleCount != 2 || st.FreeSize != 2048*config.KB || st.LargestFreeSize != 1024*config.KB {
		t.Fatalf("unexpected reserved status before compaction: %+v", st)
	}

	// Allocation bigger than largest single hole must fail with ErrOutOfReserved.
	if _, err := m.CreateProcess("Kernel_TooBig", memory.TypeCritical, 1536*config.KB); !errors.Is(err, memory.ErrOutOfReserved) {
		t.Fatalf("expected ErrOutOfReserved due to fragmentation, got %v", err)
	}

	comp := m.CompactReserved()
	if len(comp.Moves) != 1 || comp.Moves[0].ProcessName != "Kernel_CryptoEngine" || comp.Moves[0].ToStart != 1536*config.KB {
		t.Fatalf("unexpected compaction moves: %+v", comp.Moves)
	}
	if comp.After.ExternalFrag || comp.After.LargestFreeSize != 2048*config.KB {
		t.Fatalf("unexpected status after compaction: %+v", comp.After)
	}

	// Now the 1536 KB allocation succeeds contiguously.
	r4, err := m.CreateProcess("Kernel_BigDriver", memory.TypeCritical, 1536*config.KB)
	if err != nil || r4.ReservedSeg.Start != 2*config.MB {
		t.Fatalf("expected post-compaction alloc at 2MB, got %+v, %v", r4, err)
	}
}

func TestVirtualPagingAndLRU(t *testing.T) {
	m, err := memory.New(defaultCfg(3))
	if err != nil {
		t.Fatal(err)
	}

	c1, err := m.CreateProcess("ProcA", memory.TypeNormal, 10*config.KB)
	if err != nil {
		t.Fatal(err)
	}
	if len(c1.Process.Pages) != 3 || c1.InternalFrag != 2048 {
		t.Fatalf("unexpected pages/frag: %+v", c1)
	}
	// Demand paging: pages must not be present yet.
	tr, err := m.TranslateAddress("ProcA", 0, 128)
	if err != nil || tr.Hit {
		t.Fatalf("expected demand paging miss before access, got %+v, %v", tr, err)
	}

	// Fill all 3 frames with A:0, A:1 (written, so dirty) and A:2.
	for p := range 3 {
		page := p
		instr := "LOAD_DATA"
		if p == 1 {
			instr = "STORE_DATA"
		}
		step, err := m.ExecuteStep("ProcA", instr, &page)
		if err != nil || step.Hit || step.Replaced {
			t.Fatalf("step %d: %+v, %v", p, step, err)
		}
	}

	// Touch A:0 so A:1 becomes the least recently used page.
	p0 := 0
	hit, err := m.ExecuteStep("ProcA", "LOAD_DATA", &p0)
	if err != nil || !hit.Hit || hit.Frame != 0 {
		t.Fatalf("expected hit on frame 0, got %+v, %v", hit, err)
	}

	// Create ProcB (4 KB) and access page 0 -> full RAM -> evict LRU (A:1 on frame 1).
	if _, err := m.CreateProcess("ProcB", memory.TypeNormal, 4*config.KB); err != nil {
		t.Fatal(err)
	}
	fault, err := m.ExecuteStep("ProcB", "STORE page 0", nil)
	if err != nil || fault.Hit || !fault.Replaced || fault.Victim == nil {
		t.Fatalf("expected replacement fault, got %+v, %v", fault, err)
	}
	if fault.Victim.ProcessName != "ProcA" || fault.Victim.LogicalPage != 1 || fault.Victim.Frame != 1 {
		t.Fatalf("expected LRU victim ProcA page 1 on frame 1, got %+v", fault.Victim)
	}

	trB, err := m.TranslateAddress("ProcB", 0, 100)
	if err != nil || !trB.Hit || trB.Frame != 1 || trB.Physical != 4096+100 {
		t.Fatalf("unexpected translation for ProcB: %+v, %v", trB, err)
	}

	vs := m.VirtualStatus()
	if vs.SwapOuts != 1 || len(vs.SwapEntries) != 1 || vs.SwapEntries[0].LogicalPage != 1 {
		t.Fatalf("unexpected swap status: %+v", vs)
	}

	// Bring A:1 back from Swap.
	p1 := 1
	restore, err := m.ExecuteStep("ProcA", "LOAD_DATA", &p1)
	if err != nil || !restore.RestoredSwap {
		t.Fatalf("expected swap restore for A:1, got %+v, %v", restore, err)
	}
}

func TestSecondChanceAndFIFO(t *testing.T) {
	t.Run("second chance skips referenced bit", func(t *testing.T) {
		cfg := defaultCfg(2)
		cfg.Algorithm = memory.AlgSecondChance
		m, err := memory.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.CreateProcess("P", memory.TypeNormal, 12*config.KB); err != nil {
			t.Fatal(err)
		}
		p0, p1, p2 := 0, 1, 2
		_, _ = m.ExecuteStep("P", "LOAD", &p0) // frame 0, R=1
		_, _ = m.ExecuteStep("P", "LOAD", &p1) // frame 1, R=1
		// Now access P:2; clock hand at 0 gives frame 0 second chance (R=0), frame 1 second chance (R=0), wraps and picks frame 0!
		res, err := m.ExecuteStep("P", "LOAD", &p2)
		if err != nil || !res.Replaced || res.Victim == nil || len(res.Victim.SecondChances) != 2 || res.Victim.Frame != 0 {
			t.Fatalf("unexpected second chance outcome: %+v, %v", res, err)
		}
	})

	t.Run("fifo picks oldest loaded frame", func(t *testing.T) {
		cfg := defaultCfg(2)
		cfg.Algorithm = memory.AlgFIFO
		m, err := memory.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.CreateProcess("P", memory.TypeNormal, 12*config.KB); err != nil {
			t.Fatal(err)
		}
		p0, p1, p2 := 0, 1, 2
		_, _ = m.ExecuteStep("P", "LOAD", &p0) // frame 0, tick 1
		_, _ = m.ExecuteStep("P", "LOAD", &p1) // frame 1, tick 2
		_, _ = m.ExecuteStep("P", "LOAD", &p0) // hit frame 0 (FIFO ignores re-access!)
		res, err := m.ExecuteStep("P", "LOAD", &p2)
		if err != nil || !res.Replaced || res.Victim.LogicalPage != 0 {
			t.Fatalf("FIFO must evict oldest loaded page 0, got %+v, %v", res, err)
		}
	})
}

// execute_step and the process simulator advance different clocks; LRU must
// still evict the page referenced least recently.
func TestLRUAcrossCommands(t *testing.T) {
	m, err := memory.New(defaultCfg(2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateProcess("p", memory.TypeNormal, 3*4096); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ExecuteStep("p", "LOAD page 0", nil); err != nil {
		t.Fatal(err)
	}
	for i, page := range []int{1, 0} {
		if _, err := m.AccessPageAt("p", page, int64(i+1), false); err != nil {
			t.Fatal(err)
		}
	}
	res, err := m.AccessPageAt("p", 2, 3, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Victim == nil || res.Victim.LogicalPage != 1 {
		t.Errorf("victim = %+v, want page 1 (page 0 was used after it)", res.Victim)
	}
}

func access(t *testing.T, m *memory.Manager, proc, instr string, page int) memory.StepResult {
	t.Helper()
	res, err := m.ExecuteStep(proc, instr, &page)
	if err != nil {
		t.Fatalf("%s page %d: %v", instr, page, err)
	}
	return res
}

func TestDirtyPagesGoToTheSwapDevice(t *testing.T) {
	m, err := memory.New(defaultCfg(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateProcess("p", memory.TypeNormal, 3*4096); err != nil {
		t.Fatal(err)
	}
	access(t, m, "p", "STORE", 0)
	ev := access(t, m, "p", "LOAD", 1) // evicts dirty page 0
	if ev.Victim == nil || !ev.Victim.WrittenToSwap {
		t.Fatalf("dirty victim = %+v", ev.Victim)
	}
	slot, err := m.SwapDevice().Read(ev.Victim.SwapSlot)
	if err != nil || !strings.HasPrefix(string(slot), "p page 0\n") || !strings.Contains(string(slot), "written at access") {
		t.Fatalf("swap slot %d = %q, %v", ev.Victim.SwapSlot, slot[:96], err)
	}

	clean := access(t, m, "p", "LOAD", 2) // evicts clean page 1
	if clean.Victim == nil || clean.Victim.WrittenToSwap {
		t.Fatalf("clean victim = %+v", clean.Victim)
	}
	back := access(t, m, "p", "LOAD", 0)
	if !back.RestoredSwap {
		t.Error("page 0 was not read back from swap")
	}
	if vs := m.VirtualStatus(); vs.SwapOuts != 1 || vs.SwapIns != 1 || len(vs.SwapEntries) != 1 {
		t.Errorf("swap outs/ins/entries = %d/%d/%d, want 1/1/1", vs.SwapOuts, vs.SwapIns, len(vs.SwapEntries))
	}
	// Read back clean, page 0 is dropped next time: its slot already holds it.
	if again := access(t, m, "p", "LOAD", 1); again.Victim.WrittenToSwap {
		t.Error("a page unchanged since swap-in was written again")
	}

	if _, err := m.TerminateProcess("p"); err != nil {
		t.Fatal(err)
	}
	if vs := m.VirtualStatus(); len(vs.SwapEntries) != 0 {
		t.Errorf("swap after terminate = %+v", vs.SwapEntries)
	}
}

func TestSwapDeviceFills(t *testing.T) {
	m, err := memory.New(defaultCfg(1)) // 1 frame, 4 swap slots
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateProcess("p", memory.TypeNormal, 8*4096); err != nil {
		t.Fatal(err)
	}
	for page := range 5 {
		access(t, m, "p", "STORE", page)
	}
	page := 5
	if _, err := m.ExecuteStep("p", "STORE", &page); !errors.Is(err, memory.ErrSwapFull) {
		t.Errorf("sixth dirty page = %v, want ErrSwapFull", err)
	}
}
