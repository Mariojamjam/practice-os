package shell_test

import (
	"strings"
	"testing"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/kernel"
	"github.com/Mariojamjam/practice-os/ui/shell"
)

func newStage5Shell(t *testing.T) *shell.Shell {
	t.Helper()
	preset := "stage5"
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

func TestProcessSimulationAndMutexShellCommands(t *testing.T) {
	sh := newStage5Shell(t)

	out := runCommand(sh, `create_process --name "App_Web" --burst 8ms --priority 1 --syscall "read_disk at 3ms (duration: 4ms)"`)
	if !strings.Contains(out, "[CRIAÇÃO DE PROCESSO] PID: 101") || !strings.Contains(out, "Estado Inicial: PRONTO") {
		t.Fatalf("unexpected create_process output: %s", out)
	}

	out = runCommand(sh, `create_process --name "App_Render" --burst 5ms --priority 2 --syscall "random"`)
	if !strings.Contains(out, "Evento Aleatório Habilitado") {
		t.Fatalf("unexpected random syscall output: %s", out)
	}

	out = runCommand(sh, "run_simulation --process App_Web --steps 3 --pages 2,7,4")
	if !strings.Contains(out, "[RESUMO DA GERÊNCIA DE MEMÓRIA (RAM DINÂMICA)]") || !strings.Contains(out, "[SYSCALL DETECTADA]") {
		t.Fatalf("unexpected run_simulation output: %s", out)
	}

	out = runCommand(sh, "mutex_lock --process App_Render --thread T1 --mutex Buffer_Video")
	if !strings.Contains(out, "T1 adquire o Mutex") {
		t.Fatalf("unexpected mutex_lock T1: %s", out)
	}

	out = runCommand(sh, "mutex_lock --process App_Render --thread T2 --mutex Buffer_Video")
	if !strings.Contains(out, "EXECUTANDO -> BLOQUEADO (Aguardando Mutex)") {
		t.Fatalf("unexpected mutex_lock T2: %s", out)
	}

	out = runCommand(sh, "ps")
	if !strings.Contains(out, "[TABELA DE PROCESSOS]") || !strings.Contains(out, "BLOQUEADO") {
		t.Fatalf("unexpected ps output: %s", out)
	}
}

func TestScheduleShellCommand(t *testing.T) {
	sh := newStage5Shell(t)

	runCommand(sh, `create_process --name "App_Web" --burst 8ms --priority 1 --syscall "read_disk at 3ms (duration: 4ms)"`)
	runCommand(sh, `create_process --name "App_Render" --burst 5ms --priority 2`)
	runCommand(sh, `create_process --name "App_API" --burst 4ms --priority 1`)

	out := runCommand(sh, "schedule --algorithm Priority_RR --quantum 2ms")
	for _, want := range []string{
		"Fila de Pronto Inicial:",
		"--- LINHA DO TEMPO DA CPU ---",
		"Evento E/S: PID 101 encerra read_disk",
		"METRICAS FINAIS DO ESCALONADOR",
		"Tempo Médio de Espera (AWT)",
		"Tempo Médio de Retorno (ATT)",
		"Trocas de Contexto Totais",
		"Utilização Global da CPU     : 100%",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("schedule output missing %q:\n%s", want, out)
		}
	}
}
