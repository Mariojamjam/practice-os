package shell_test

import (
	"strings"
	"testing"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/kernel"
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

func newStage3Shell(t *testing.T) *shell.Shell {
	t.Helper()
	preset := "stage3"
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

func TestSecurityShellCommands(t *testing.T) {
	sh := newStage3Shell(t)

	// Whoami as root
	out := runCommand(sh, "whoami")
	if !strings.Contains(out, "User: 'root'") || !strings.Contains(out, "Mode: KERNEL_MODE") {
		t.Fatalf("unexpected whoami: %s", out)
	}

	// Create and protect a file
	runCommand(sh, "mkdir /sistema")
	runCommand(sh, `create /sistema/config.sys "secret=xyz"`)
	runCommand(sh, "chmod 750 /sistema/config.sys")

	// Login as carlos
	runCommand(sh, "useradd carlos --group devs --password carlos123")
	out = runCommand(sh, "login --user carlos --password carlos123")
	if !strings.Contains(out, "Authenticated.") || !strings.Contains(out, "Mode: USER_MODE") {
		t.Fatalf("unexpected login output: %s", out)
	}

	// Read restricted file -> ACL denial block
	out = runCommand(sh, "read_file /sistema/config.sys")
	if !strings.Contains(out, "[SECURITY - ACL CHECK]") {
		t.Errorf("expected ACL verification header in: %s", out)
	}
	if !strings.Contains(out, "[DENIED]: user 'carlos' has no read permission") {
		t.Errorf("expected [DENIED] in: %s", out)
	}

	// Critical command denied in user mode
	out = runCommand(sh, "compact")
	if !strings.Contains(out, "[DENIED]: operation 'compact' is privileged and needs kernel mode") {
		t.Errorf("expected critical operation denial in: %s", out)
	}

	// Logout
	out = runCommand(sh, "logout")
	if !strings.Contains(out, "Now 'guest'") || !strings.Contains(out, "USER_MODE") {
		t.Fatalf("unexpected logout: %s", out)
	}
	runCommand(sh, "login --user root --password root")

	// Encrypt file
	runCommand(sh, "mkdir /home")
	runCommand(sh, "mkdir /home/carlos")
	runCommand(sh, `create /home/carlos/segredo.txt "meus dados"`)
	out = runCommand(sh, `encrypt_file /home/carlos/segredo.txt --key "Chave123"`)
	if !strings.Contains(out, "encrypted.") || !strings.Contains(out, "encrypted ciphertext") {
		t.Fatalf("unexpected encrypt output: %s", out)
	}

	// Corrupt file and run antivirus scan
	runCommand(sh, `create /sistema/app.log "system log data"`)
	runCommand(sh, "corrupt_file /sistema/app.log")

	out = runCommand(sh, "antivirus_scan /")
	if !strings.Contains(out, "[SECURITY - INTEGRITY SCAN]") {
		t.Fatalf("unexpected antivirus header: %s", out)
	}
	if !strings.Contains(out, "[OK - encrypted and intact]") {
		t.Errorf("expected encrypted file ok in: %s", out)
	}
	if !strings.Contains(out, "Block hash differs from the official record") {
		t.Errorf("expected corrupted hash alert in: %s", out)
	}

	// Status command
	out = runCommand(sh, "sec_status")
	if !strings.Contains(out, "[SECURITY STATUS]") {
		t.Fatalf("unexpected sec_status: %s", out)
	}
}
