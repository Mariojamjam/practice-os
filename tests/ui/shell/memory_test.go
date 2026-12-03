package shell_test

import (
	"strings"
	"testing"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/kernel"
	"github.com/Mariojamjam/practice-os/ui/shell"
)

func newStage4Shell(t *testing.T) *shell.Shell {
	t.Helper()
	preset := "stage4"
	cfg, err := config.Load(config.Options{Dir: t.TempDir(), Overrides: config.Overrides{Preset: &preset}})
	if err != nil {
		t.Fatal(err)
	}
	k, err := kernel.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return shell.New(k)
}

func TestMemoryReservedShellCommands(t *testing.T) {
	sh := newStage4Shell(t)

	out := runCommand(sh, `create_process --name "Kernel_DiskDriver" --size 512KB --type critical`)
	if !strings.Contains(out, "[1.0 MB to 1.5 MB] (512 KB)") {
		t.Fatalf("unexpected reserved alloc output: %s", out)
	}
	runCommand(sh, `create_process --name "Kernel_NetDriver" --size 1024KB --type critical`)
	runCommand(sh, `create_process --name "Kernel_CryptoEngine" --size 512KB --type critical`)

	out = runCommand(sh, `terminate_process --name "Kernel_NetDriver"`)
	if !strings.Contains(out, "freed in the reserved area at [1.5 MB to 2.5 MB]") {
		t.Fatalf("unexpected terminate output: %s", out)
	}

	out = runCommand(sh, "memory_status --reserved")
	if !strings.Contains(out, "External fragmentation           : YES (2 non-contiguous holes)") {
		t.Fatalf("expected external fragmentation report in: %s", out)
	}

	out = runCommand(sh, "memory_compact --reserved")
	if !strings.Contains(out, "external fragmentation removed. Largest contiguous block: 2048 KB.") {
		t.Fatalf("unexpected compaction output: %s", out)
	}
}

func TestMemoryVirtualShellCommands(t *testing.T) {
	sh := newStage4Shell(t)

	// Switch to user mode to verify normal paging works while critical compaction is blocked.
	runCommand(sh, "useradd carlos --password carlos123")
	runCommand(sh, "login --user carlos --password carlos123")

	out := runCommand(sh, `create_process --name "App_Browser" --size 10KB --type normal`)
	if !strings.Contains(out, "2048 bytes used (50% used)") || !strings.Contains(out, "demand paging") {
		t.Fatalf("unexpected create_process output: %s", out)
	}

	out = runCommand(sh, "memory_compact --reserved")
	if !strings.Contains(out, "[DENIED]") || !strings.Contains(out, "kernel mode") {
		t.Fatalf("expected kernel mode denial in user mode, got: %s", out)
	}

	runCommand(sh, "login --user root --password root")
	out = runCommand(sh, "set_page_alg second_chance")
	if !strings.Contains(out, "second_chance") {
		t.Fatalf("unexpected set_page_alg output: %s", out)
	}

	out = runCommand(sh, `execute_step --process App_Browser --instruction "LOAD_DATA page 1"`)
	if !strings.Contains(out, "[PAGE FAULT]") || !strings.Contains(out, "physical frame 0") {
		t.Fatalf("unexpected execute_step fault output: %s", out)
	}

	out = runCommand(sh, "translate_address --process App_Browser --page 1")
	if !strings.Contains(out, "physical frame 0 (dynamic RAM) [HIT]") {
		t.Fatalf("unexpected translate_address output: %s", out)
	}

	out = runCommand(sh, "page_table --process App_Browser")
	if !strings.Contains(out, "[PAGE TABLE: App_Browser") {
		t.Fatalf("unexpected page_table output: %s", out)
	}
}

func TestCompactingAFullReservedArea(t *testing.T) {
	sh := newStage4Shell(t)
	runCommand(sh, `create_process --name "Full" --size 3MB --type critical`)
	out := runCommand(sh, "memory_compact --reserved")
	if !strings.Contains(out, "the reserved area is full") || strings.Contains(out, "fragmentation removed") {
		t.Errorf("compaction of a full area:\n%s", out)
	}
}
