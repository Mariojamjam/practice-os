package security_test

import (
	"strings"
	"testing"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/kernel"
	"github.com/Mariojamjam/practice-os/core/security"
)

func newTestKernel(t *testing.T) *kernel.Kernel {
	t.Helper()
	cfg := config.Default()
	cfg.Disk.Blocks = 32
	k, err := kernel.New(cfg)
	if err != nil {
		t.Fatalf("kernel.New: %v", err)
	}
	return k
}

func TestPasswordHashingAndAuth(t *testing.T) {
	sec := security.New()

	// Initial default state
	if sec.CurrentUser().Username != "root" {
		t.Errorf("expected root user initially, got %s", sec.CurrentUser().Username)
	}
	if sec.CurrentMode() != security.ModeKernel {
		t.Errorf("expected ModeKernel initially, got %s", sec.CurrentMode())
	}

	// Verify password hashing with salt
	salt := "custom_salt_123"
	hash1 := security.HashPassword("secret", salt)
	hash2 := security.HashPassword("secret", salt)
	if hash1 != hash2 {
		t.Error("identical password and salt must produce the same hash")
	}
	if security.HashPassword("other", salt) == hash1 {
		t.Error("different passwords must produce different hashes")
	}

	// Add new user
	u, err := sec.AddUser("alice", "devs", "alicePass123")
	if err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	if u.Username != "alice" || u.Group != "devs" {
		t.Errorf("unexpected user: %+v", u)
	}

	// Failed login (wrong password)
	if _, err := sec.Login("alice", "wrong"); err == nil {
		t.Error("expected login failure with wrong password")
	}

	// Successful login
	logged, err := sec.Login("alice", "alicePass123")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if logged.Username != "alice" {
		t.Errorf("expected alice, got %s", logged.Username)
	}
	if sec.CurrentMode() != security.ModeUser {
		t.Errorf("expected ModeUser for alice, got %s", sec.CurrentMode())
	}

	// Logout returns to root in ModeKernel
	root := sec.Logout()
	if root.Username != "root" || sec.CurrentMode() != security.ModeKernel {
		t.Errorf("expected return to root in ModeKernel, got %s (%s)", root.Username, sec.CurrentMode())
	}
}

func TestPrivilegeModes(t *testing.T) {
	sec := security.New()

	// Root in Kernel Mode can perform critical operations
	if err := sec.RequireKernelMode("compact"); err != nil {
		t.Errorf("root should have kernel mode: %v", err)
	}

	// Switch to user mode
	if _, err := sec.Login("carlos", "123456"); err != nil {
		t.Fatalf("Login carlos: %v", err)
	}
	if sec.CurrentMode() != security.ModeUser {
		t.Fatalf("expected ModeUser, got %s", sec.CurrentMode())
	}

	// Critical operation denied in user mode
	err := sec.RequireKernelMode("compact")
	if err == nil {
		t.Fatal("expected privilege error in ModeUser")
	}
	if !strings.Contains(err.Error(), "exige Modo Kernel") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestACLPermissions(t *testing.T) {
	sec := security.New()

	// Parse permissions
	p750, err := security.ParsePerm("750")
	if err != nil || p750.String() != "rwxr-x---" || p750.Octal() != "750" {
		t.Fatalf("ParsePerm(750) = %v, %v, %v", p750.String(), p750.Octal(), err)
	}
	pSymbolic, err := security.ParsePerm("rwxr-x---")
	if err != nil || pSymbolic != p750 {
		t.Fatalf("ParsePerm symbolic = %v, %v", pSymbolic, err)
	}

	// Set file permissions
	filePath := "/sistema/config.sys"
	sec.InitNodeAccess(filePath, false)
	if err := sec.SetPermissions(filePath, p750); err != nil {
		t.Fatalf("SetPermissions: %v", err)
	}

	// In kernel mode, root has full access
	if _, err := sec.CheckAccess(filePath, security.ActionRead); err != nil {
		t.Errorf("root should have read access: %v", err)
	}

	// Switch to carlos (group devs)
	if _, err := sec.Login("carlos", "123456"); err != nil {
		t.Fatalf("login carlos: %v", err)
	}

	// Carlos is not root, not owner, not in admin group -> read denied!
	res, err := sec.CheckAccess(filePath, security.ActionRead)
	if err == nil {
		t.Fatal("expected access denied for carlos on /sistema/config.sys")
	}
	if res.Granted {
		t.Error("res.Granted must be false")
	}
	if !strings.Contains(res.DenialNote, "[NEGADO]") {
		t.Errorf("expected denial note to contain [NEGADO], got: %s", res.DenialNote)
	}

	// Switch to a member of admin group
	sec.Logout()
	_, _ = sec.AddUser("bob", "admin", "bobPass")
	_, _ = sec.Login("bob", "bobPass")
	// Bob is in group admin -> group permissions for 750 have read and execute!
	if _, err := sec.CheckAccess(filePath, security.ActionRead); err != nil {
		t.Errorf("bob in admin group should have read access on 750: %v", err)
	}
	if _, err := sec.CheckAccess(filePath, security.ActionWrite); err == nil {
		t.Error("bob in admin group should NOT have write access on 750")
	}
}

func TestEncryptionAtRest(t *testing.T) {
	plain := []byte("Hello, confidential data at rest!")
	key := "MinhaChave123"

	// Encrypt
	cipher, err := security.EncryptData(plain, key)
	if err != nil {
		t.Fatalf("EncryptData: %v", err)
	}
	if string(cipher) == string(plain) {
		t.Fatal("ciphertext must not match plaintext")
	}
	if !security.IsEncrypted(cipher) {
		t.Fatal("IsEncrypted must return true for encrypted ciphertext")
	}

	// Decrypt
	decrypted, err := security.DecryptData(cipher, key)
	if err != nil {
		t.Fatalf("DecryptData: %v", err)
	}
	if string(decrypted) != string(plain) {
		t.Errorf("expected decrypted text %q, got %q", string(plain), string(decrypted))
	}

	// Decrypt with wrong key
	wrong, _ := security.DecryptData(cipher, "WrongKey")
	if string(wrong) == string(plain) {
		t.Error("decryption with wrong key must not yield valid plaintext")
	}
}

func TestAntivirusAndIntegrityScan(t *testing.T) {
	k := newTestKernel(t)

	// Create normal file
	if err := k.FS.Create("/normal.txt", []byte("normal content")); err != nil {
		t.Fatalf("Create normal: %v", err)
	}
	// Create malware file
	if err := k.FS.Create("/bad.exe", []byte("dangerous EICAR payload inside")); err != nil {
		t.Fatalf("Create bad: %v", err)
	}
	// Create secret file and encrypt it
	secretPath := "/secret.txt"
	if err := k.FS.Create(secretPath, []byte("my confidential secret")); err != nil {
		t.Fatalf("Create secret: %v", err)
	}
	data, _ := k.FS.Read(secretPath)
	cipher, _ := security.EncryptData(data, "Key123")
	_ = k.FS.Overwrite(secretPath, cipher)
	k.Security.SetFileEncrypted(secretPath, true)

	// Create file to be corrupted
	tamperedPath := "/system.log"
	if err := k.FS.Create(tamperedPath, []byte("legitimate system log")); err != nil {
		t.Fatalf("Create log: %v", err)
	}
	// Corrupt it directly on block device
	if _, err := k.Security.CorruptFile(k.FS, k.Device, tamperedPath); err != nil {
		t.Fatalf("CorruptFile: %v", err)
	}

	// Run scan
	report, err := k.Security.Scan(k.FS, k.Device, "/")
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if report.FilesAnalyzed != 4 {
		t.Errorf("expected 4 files analyzed, got %d", report.FilesAnalyzed)
	}

	foundNormal, foundMalware, foundEncrypted, foundCorrupt := false, false, false, false
	for _, e := range report.Entries {
		switch e.Path {
		case "/normal.txt":
			if e.Status == "[OK - Íntegro]" {
				foundNormal = true
			}
		case "/bad.exe":
			if strings.Contains(e.Status, "Assinatura maliciosa") {
				foundMalware = true
			}
		case "/secret.txt":
			if e.Status == "[OK - Criptografado e Íntegro]" {
				foundEncrypted = true
			}
		case "/system.log":
			if strings.Contains(e.Status, "Hash do bloco difere") {
				foundCorrupt = true
			}
		}
	}

	if !foundNormal {
		t.Error("expected /normal.txt to be [OK - Íntegro]")
	}
	if !foundMalware {
		t.Error("expected /bad.exe to trigger malicious signature alert")
	}
	if !foundEncrypted {
		t.Error("expected /secret.txt to be [OK - Criptografado e Íntegro]")
	}
	if !foundCorrupt {
		t.Error("expected /system.log to trigger block hash discrepancy alert")
	}
}
