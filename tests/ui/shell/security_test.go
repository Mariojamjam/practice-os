package shell_test

import (
	"strings"
	"testing"

	"github.com/Mariojamjam/practice-os/ui/render"
	"github.com/Mariojamjam/practice-os/ui/shell"
)

func runCommand(s *shell.Shell, line string) string {
	res, err := s.Exec(line)
	if err != nil {
		return render.Error(err)
	}
	return render.Result(res, render.Options{})
}

func TestSecurityShellCommands(t *testing.T) {
	sh := newShell(t)

	// Whoami as root
	out := runCommand(sh, "whoami")
	if !strings.Contains(out, "Usuário: 'root'") || !strings.Contains(out, "Modo: MODO_KERNEL") {
		t.Fatalf("unexpected whoami: %s", out)
	}

	// Create and protect a file
	runCommand(sh, "mkdir /sistema")
	runCommand(sh, `create /sistema/config.sys "secret=xyz"`)
	runCommand(sh, "chmod 750 /sistema/config.sys")

	// Login as carlos
	out = runCommand(sh, "login --user carlos")
	if !strings.Contains(out, "Autenticado com sucesso") || !strings.Contains(out, "Modo: MODO_USUARIO") {
		t.Fatalf("unexpected login output: %s", out)
	}

	// Read restricted file -> ACL denial block
	out = runCommand(sh, "read_file /sistema/config.sys")
	if !strings.Contains(out, "[SISTEMA DE SEGURANÇA - VERIFICAÇÃO DE ACL]") {
		t.Errorf("expected ACL verification header in: %s", out)
	}
	if !strings.Contains(out, "[NEGADO]: O usuário 'carlos' não possui permissão de leitura") {
		t.Errorf("expected [NEGADO] in: %s", out)
	}

	// Critical command denied in user mode
	out = runCommand(sh, "compact")
	if !strings.Contains(out, "[NEGADO]: A operação 'compact' é crítica e exige Modo Kernel") {
		t.Errorf("expected critical operation denial in: %s", out)
	}

	// Logout
	out = runCommand(sh, "logout")
	if !strings.Contains(out, "Retornado para 'root'") {
		t.Fatalf("unexpected logout: %s", out)
	}

	// Encrypt file
	runCommand(sh, "mkdir /home")
	runCommand(sh, "mkdir /home/carlos")
	runCommand(sh, `create /home/carlos/segredo.txt "meus dados"`)
	out = runCommand(sh, `encrypt_file /home/carlos/segredo.txt --key "Chave123"`)
	if !strings.Contains(out, "criptografado com sucesso") || !strings.Contains(out, "Encrypted Ciphertext") {
		t.Fatalf("unexpected encrypt output: %s", out)
	}

	// Corrupt file and run antivirus scan
	runCommand(sh, `create /sistema/app.log "system log data"`)
	runCommand(sh, "corrupt_file /sistema/app.log")

	out = runCommand(sh, "antivirus_scan /")
	if !strings.Contains(out, "[MÓDULO DE SEGURANÇA - VARREDURA DE INTEGRIDADE]") {
		t.Fatalf("unexpected antivirus header: %s", out)
	}
	if !strings.Contains(out, "[OK - Criptografado e Íntegro]") {
		t.Errorf("expected encrypted file ok in: %s", out)
	}
	if !strings.Contains(out, "Hash do bloco difere do registro oficial") {
		t.Errorf("expected corrupted hash alert in: %s", out)
	}

	// Status command
	out = runCommand(sh, "sec_status")
	if !strings.Contains(out, "[STATUS DE SEGURANÇA DO SISTEMA]") {
		t.Fatalf("unexpected sec_status: %s", out)
	}
}
