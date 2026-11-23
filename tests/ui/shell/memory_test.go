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
	if !strings.Contains(out, "[1.0 MB até 1.5 MB] (512 KB)") {
		t.Fatalf("unexpected reserved alloc output: %s", out)
	}
	runCommand(sh, `create_process --name "Kernel_NetDriver" --size 1024KB --type critical`)
	runCommand(sh, `create_process --name "Kernel_CryptoEngine" --size 512KB --type critical`)

	out = runCommand(sh, `terminate_process --name "Kernel_NetDriver"`)
	if !strings.Contains(out, "[1.5 MB a 2.5 MB] liberada") {
		t.Fatalf("unexpected terminate output: %s", out)
	}

	out = runCommand(sh, "memory_status --reserved")
	if !strings.Contains(out, "Fragmentação Externa Detectada           : SIM (2 fragmentos não contíguos)") {
		t.Fatalf("expected external fragmentation report in: %s", out)
	}

	out = runCommand(sh, "memory_compact --reserved")
	if !strings.Contains(out, "Fragmentação externa eliminada. Maior bloco contíguo: 2048 KB.") {
		t.Fatalf("unexpected compaction output: %s", out)
	}
}

func TestMemoryVirtualShellCommands(t *testing.T) {
	sh := newStage4Shell(t)

	// Switch to user mode to verify normal paging works while critical compaction is blocked.
	runCommand(sh, "login --user carlos")

	out := runCommand(sh, `create_process --name "App_Navegador" --size 10KB --type normal`)
	if !strings.Contains(out, "2048 Bytes ocupados (50% de uso)") || !strings.Contains(out, "Alocação por demanda") {
		t.Fatalf("unexpected create_process output: %s", out)
	}

	out = runCommand(sh, "memory_compact --reserved")
	if !strings.Contains(out, "[NEGADO]") || !strings.Contains(out, "Modo Kernel") {
		t.Fatalf("expected kernel mode denial in user mode, got: %s", out)
	}

	runCommand(sh, "logout")
	out = runCommand(sh, "set_page_alg second_chance")
	if !strings.Contains(out, "second_chance") {
		t.Fatalf("unexpected set_page_alg output: %s", out)
	}

	out = runCommand(sh, `execute_step --process App_Navegador --instruction "LOAD_DATA Página 1"`)
	if !strings.Contains(out, "[PAGE FAULT DETECTADO]") || !strings.Contains(out, "Moldura Física 0") {
		t.Fatalf("unexpected execute_step fault output: %s", out)
	}

	out = runCommand(sh, "translate_address --process App_Navegador --page 1")
	if !strings.Contains(out, "Moldura Física 0 (RAM Dinâmica) [HIT]") {
		t.Fatalf("unexpected translate_address output: %s", out)
	}

	out = runCommand(sh, "page_table --process App_Navegador")
	if !strings.Contains(out, "[TABELA DE PÁGINAS: App_Navegador") {
		t.Fatalf("unexpected page_table output: %s", out)
	}
}
