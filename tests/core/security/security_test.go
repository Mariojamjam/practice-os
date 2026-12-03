package security_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/fs"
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
	sec := security.New(1)

	// Initial default state
	if sec.CurrentUser().Name != "root" {
		t.Errorf("expected root user initially, got %s", sec.CurrentUser().Name)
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
	if u.Name != "alice" || u.Group != "devs" {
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
	if logged.Name != "alice" {
		t.Errorf("expected alice, got %s", logged.Name)
	}
	if sec.CurrentMode() != security.ModeUser {
		t.Errorf("expected ModeUser for alice, got %s", sec.CurrentMode())
	}

	// Logout leaves the unprivileged guest in ModeUser
	prev := sec.Logout()
	if prev.Name != "alice" || sec.CurrentUser().Name != "guest" || sec.CurrentMode() != security.ModeUser {
		t.Errorf("after logout: previous %s, now %s (%s)", prev.Name, sec.CurrentUser().Name, sec.CurrentMode())
	}
}

func TestPrivilegeModes(t *testing.T) {
	sec := security.New(1)

	// Root in Kernel Mode can perform critical operations
	if err := sec.RequireKernelMode("compact"); err != nil {
		t.Errorf("root should have kernel mode: %v", err)
	}

	// Switch to user mode
	if _, err := sec.AddUser("carlos", "devs", "carlos123"); err != nil {
		t.Fatal(err)
	}
	if _, err := sec.Login("carlos", "carlos123"); err != nil {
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
	if !strings.Contains(err.Error(), "needs kernel mode") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestACLPermissions(t *testing.T) {
	k := newTestKernel(t)
	if err := k.FS.Mkdir("/system"); err != nil {
		t.Fatal(err)
	}
	if err := k.FS.Create("/system/config.sys", []byte("secret")); err != nil {
		t.Fatal(err)
	}
	if err := k.FS.Chmod("/system/config.sys", 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Security.AddUser("carlos", "devs", "carlos123"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Security.Login("carlos", "carlos123"); err != nil {
		t.Fatal(err)
	}

	// carlos is neither the owner nor in group admin: "others" have no read.
	_, err := k.FS.Read("/system/config.sys")
	var ae *security.ACLError
	if !errors.As(k.Security.Explain(err), &ae) || ae.Owner != "root" || ae.Group != "admin" || ae.User != "carlos" || ae.Need != fs.AccessRead {
		t.Fatalf("Read as carlos: %v (%+v)", err, ae)
	}
	if log := k.Security.AuditLog(); !strings.Contains(log[len(log)-1], "Access denied: read on '/system/config.sys'") {
		t.Errorf("denial not audited: %v", log)
	}

	// A member of admin gets the group bits (r-x): read yes, write no.
	k.Security.Logout()
	if _, err := k.Security.AddUser("bob", "admin", "bobPass"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Security.Login("bob", "bobPass"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.FS.Read("/system/config.sys"); err != nil {
		t.Errorf("bob reads: %v", err)
	}
	if err := k.FS.Append("/system/config.sys", []byte("x")); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("bob writes: %v, want permission denied", err)
	}
}

func TestEncryptionAtRest(t *testing.T) {
	plain := []byte("Hello, confidential data at rest!")
	key := "MinhaChave123"

	// Encrypt
	cipher, err := security.EncryptData(plain, key, make([]byte, 16))
	if err != nil {
		t.Fatalf("EncryptData: %v", err)
	}
	if strings.Contains(string(cipher), string(plain)) {
		t.Fatal("ciphertext must not contain the plaintext")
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
	if _, err := security.DecryptData(cipher, "WrongKey"); !errors.Is(err, security.ErrDecryptionFailed) {
		t.Errorf("wrong key = %v, want ErrDecryptionFailed", err)
	}
}

func TestAntivirusAndIntegrityScan(t *testing.T) {
	k := newTestKernel(t)

	// Create normal file
	if err := k.FS.Create("/normal.txt", []byte("normal content")); err != nil {
		t.Fatalf("Create normal: %v", err)
	}
	// Create malware file
	if err := k.FS.Create("/bad.exe", []byte("dropper: "+security.Signatures[0].Pattern)); err != nil {
		t.Fatalf("Create bad: %v", err)
	}
	// Create secret file and encrypt it
	secretPath := "/secret.txt"
	if err := k.FS.Create(secretPath, []byte("my confidential secret")); err != nil {
		t.Fatalf("Create secret: %v", err)
	}
	if _, err := k.Security.EncryptFile(secretPath, "Key123"); err != nil {
		t.Fatal(err)
	}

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
	report, err := k.Security.Scan("/")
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
			if e.Status == "[OK - intact]" {
				foundNormal = true
			}
		case "/bad.exe":
			if strings.Contains(e.Status, "Malicious signature") {
				foundMalware = true
			}
		case "/secret.txt":
			if e.Status == "[OK - encrypted and intact]" {
				foundEncrypted = true
			}
		case "/system.log":
			if strings.Contains(e.Status, "Block hash differs") {
				foundCorrupt = true
			}
		}
	}

	if !foundNormal {
		t.Error("expected /normal.txt to be [OK - intact]")
	}
	if !foundMalware {
		t.Error("expected /bad.exe to trigger malicious signature alert")
	}
	if !foundEncrypted {
		t.Error("expected /secret.txt to be [OK - encrypted and intact]")
	}
	if !foundCorrupt {
		t.Error("expected /system.log to trigger block hash discrepancy alert")
	}
}

func TestLoginNeedsThePassword(t *testing.T) {
	sec := security.New(1)
	if _, err := sec.AddUser("alice", "devs", "alicePass123"); err != nil {
		t.Fatal(err)
	}
	if _, err := sec.Login("alice", ""); !errors.Is(err, security.ErrPasswordRequired) {
		t.Errorf("empty password = %v, want ErrPasswordRequired", err)
	}
	if _, err := sec.Login("root", ""); !errors.Is(err, security.ErrPasswordRequired) {
		t.Errorf("empty root password = %v, want ErrPasswordRequired", err)
	}
	if sec.CurrentUser().Name != "root" {
		t.Errorf("a failed login changed the session to %s", sec.CurrentUser().Name)
	}
}

// After logout nobody holds root: the guest only gets the "others" bits.
func TestGuestAfterLogoutIsUnprivileged(t *testing.T) {
	k := newTestKernel(t)
	if err := k.FS.Create("/private", []byte("p")); err != nil {
		t.Fatal(err)
	}
	if err := k.FS.Chmod("/private", 0o600); err != nil {
		t.Fatal(err)
	}
	k.Security.Logout()
	if err := k.Security.RequireKernelMode("compact"); err == nil {
		t.Error("guest ran a privileged operation")
	}
	if _, err := k.FS.Read("/private"); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("guest read a 600 file: %v", err)
	}
	if _, err := k.Security.Login("root", "root"); err != nil {
		t.Fatalf("root login: %v", err)
	}
	if _, err := k.FS.Read("/private"); err != nil {
		t.Errorf("root read: %v", err)
	}
}

func TestSaltsAreSeeded(t *testing.T) {
	salt := func(seed int64, name string) string {
		u, err := security.New(seed).AddUser(name, "devs", "pw")
		if err != nil {
			t.Fatal(err)
		}
		return u.Salt
	}
	first, again := salt(7, "a"), salt(7, "a")
	if first != again {
		t.Error("same seed gave different salts")
	}
	if first == salt(8, "a") {
		t.Error("different seeds gave the same salt")
	}
	sec := security.New(7)
	a, _ := sec.AddUser("a", "devs", "same")
	b, _ := sec.AddUser("b", "devs", "same")
	if a.Salt == b.Salt || a.Hash == b.Hash {
		t.Error("two accounts with one password share a salt or hash")
	}
}

func TestAccountsLiveInEtc(t *testing.T) {
	k := newTestKernel(t)
	if _, err := k.FS.Stat("/etc"); !errors.Is(err, fs.ErrNotFound) {
		t.Fatalf("/etc before any account change: %v", err)
	}
	u, err := k.Security.AddUser("alice", "devs", "alicePass123")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]struct {
		mode fs.Mode
		line string
	}{
		"/etc/passwd": {0o644, "alice:1000:1000\n"},
		"/etc/group":  {0o644, "devs:1000\n"},
		"/etc/shadow": {0o600, "alice:" + u.Salt + ":" + u.Hash + "\n"},
	} {
		n, err := k.FS.Stat(path)
		if err != nil || n.Mode != want.mode || n.UID != fs.RootUID {
			t.Errorf("%s = %+v, %v", path, n, err)
		}
		data, err := k.FS.Read(path)
		if err != nil || !strings.Contains(string(data), want.line) {
			t.Errorf("%s = %q, %v; want line %q", path, data, err, want.line)
		}
	}

	if _, err := k.Security.Login("alice", "alicePass123"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.FS.Read("/etc/passwd"); err != nil {
		t.Errorf("passwd is world-readable: %v", err)
	}
	if _, err := k.FS.Read("/etc/shadow"); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("shadow read by a user: %v", err)
	}
}

// The account database on disk is the source of truth: editing it as root
// changes who can log in.
func TestAccountsAreReadFromDisk(t *testing.T) {
	k := newTestKernel(t)
	if _, err := k.Security.AddUser("alice", "devs", "alicePass123"); err != nil {
		t.Fatal(err)
	}
	if err := k.FS.Overwrite("/etc/passwd", []byte("root:0:0\n")); err != nil {
		t.Fatal(err)
	}
	if err := k.Security.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Security.Login("alice", "alicePass123"); !errors.Is(err, security.ErrUserNotFound) {
		t.Errorf("login of a removed account = %v", err)
	}
}

func TestWrongKeyLeavesTheFileIntact(t *testing.T) {
	k := newTestKernel(t)
	if err := k.FS.Create("/s", []byte("secret")); err != nil {
		t.Fatal(err)
	}
	cipher, err := k.Security.EncryptFile("/s", "right")
	if err != nil {
		t.Fatal(err)
	}
	if err := k.Security.DecryptFile("/s", "wrong"); !errors.Is(err, security.ErrDecryptionFailed) {
		t.Fatalf("wrong key = %v", err)
	}
	if data, _ := k.FS.Read("/s"); string(data) != string(cipher) {
		t.Fatal("a failed decryption changed the file")
	}
	if _, err := k.Security.EncryptFile("/s", "again"); !errors.Is(err, security.ErrAlreadyEncrypted) {
		t.Errorf("encrypting twice = %v", err)
	}
	if err := k.Security.DecryptFile("/s", "right"); err != nil {
		t.Fatal(err)
	}
	if data, _ := k.FS.Read("/s"); string(data) != "secret" {
		t.Errorf("decrypted = %q", data)
	}
	if err := k.Security.DecryptFile("/s", "right"); !errors.Is(err, security.ErrNotEncrypted) {
		t.Errorf("decrypting a plain file = %v", err)
	}
}

func TestTamperedCiphertextIsRejected(t *testing.T) {
	cipher, err := security.EncryptData([]byte("pay 100"), "k", make([]byte, 16))
	if err != nil {
		t.Fatal(err)
	}
	for i := range cipher {
		bad := bytes.Clone(cipher)
		bad[i] ^= 1
		if _, err := security.DecryptData(bad, "k"); !errors.Is(err, security.ErrDecryptionFailed) {
			t.Fatalf("flipping byte %d = %v", i, err)
		}
	}
}

// One key, two files: each gets its own IV, so equal plaintexts do not
// give equal ciphertexts.
func TestEachEncryptionUsesAFreshIV(t *testing.T) {
	k := newTestKernel(t)
	for _, p := range []string{"/a", "/b"} {
		if err := k.FS.Create(p, []byte("same text")); err != nil {
			t.Fatal(err)
		}
	}
	a, err := k.Security.EncryptFile("/a", "k")
	if err != nil {
		t.Fatal(err)
	}
	b, err := k.Security.EncryptFile("/b", "k")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) {
		t.Error("two encryptions with one key produced the same ciphertext")
	}
}

func stage3Kernel(t *testing.T, strategy string) *kernel.Kernel {
	t.Helper()
	cfg := config.Default()
	cfg.Disk.Blocks = 64
	cfg.FS.Alloc = strategy
	k, err := kernel.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func alerts(t *testing.T, k *kernel.Kernel, p string) map[string]string {
	t.Helper()
	report, err := k.Security.Scan(p)
	if err != nil {
		t.Fatalf("Scan(%s): %v", p, err)
	}
	out := map[string]string{}
	for _, e := range report.Entries {
		if strings.HasPrefix(e.Status, "[ALERT]") {
			out[e.Path] = e.Status + " " + e.Details
		}
	}
	return out
}

func TestCompactionKeepsTamperingEvidence(t *testing.T) {
	k := stage3Kernel(t, "contiguous")
	for _, step := range []error{
		k.FS.Create("/gap", make([]byte, 8192)),
		k.FS.Create("/log", []byte("boot ok")),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	if _, err := k.Security.CorruptFile(k.FS, k.Device, "/log"); err != nil {
		t.Fatal(err)
	}
	if err := k.FS.Remove("/gap", false); err != nil {
		t.Fatal(err)
	}
	res, err := k.Compact()
	if err != nil || len(res.Moves) == 0 {
		t.Fatalf("Compact = %+v, %v", res.Moves, err)
	}
	if _, ok := alerts(t, k, "/")["/log"]; !ok {
		t.Error("compaction made the tampered file look intact")
	}
}

func TestScanChecksMetadataBlocks(t *testing.T) {
	t.Run("inode", func(t *testing.T) {
		k := stage3Kernel(t, "indexed")
		if err := k.FS.Create("/f", []byte("data")); err != nil {
			t.Fatal(err)
		}
		n, _ := k.FS.Stat("/f")
		blocks, _ := k.FS.NodeBlocks(n) // inode first
		if err := k.Security.CorruptBlock(k.Device, blocks[0], []byte("INOD garbage")); err != nil {
			t.Fatal(err)
		}
		if _, ok := alerts(t, k, "/")["/f"]; !ok {
			t.Error("tampered inode not reported")
		}
	})
	t.Run("directory", func(t *testing.T) {
		k := stage3Kernel(t, "indexed")
		if err := k.FS.Mkdir("/d"); err != nil {
			t.Fatal(err)
		}
		if err := k.FS.Create("/d/f", []byte("x")); err != nil {
			t.Fatal(err)
		}
		n, _ := k.FS.Stat("/d")
		if err := k.Security.CorruptBlock(k.Device, n.Block, []byte("junk")); err != nil {
			t.Fatal(err)
		}
		if _, ok := alerts(t, k, "/")["/d"]; !ok {
			t.Error("tampered directory not reported")
		}
	})
	t.Run("allocation table", func(t *testing.T) {
		k := stage3Kernel(t, "linked")
		if err := k.FS.Create("/f", []byte("x")); err != nil {
			t.Fatal(err)
		}
		if err := k.Security.CorruptBlock(k.Device, 0, []byte{0xFF, 0xFF}); err != nil {
			t.Fatal(err)
		}
		if _, ok := alerts(t, k, "/")["[allocation table]"]; !ok {
			t.Error("tampered FAT not reported")
		}
	})
}

func TestScanLimitsItselfToThePath(t *testing.T) {
	k := stage3Kernel(t, "indexed")
	for _, step := range []error{
		k.FS.Mkdir("/a"), k.FS.Mkdir("/b"),
		k.FS.Create("/a/f", []byte("fine")),
		k.FS.Create("/b/f", []byte("fine")),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	if _, err := k.Security.CorruptFile(k.FS, k.Device, "/b/f"); err != nil {
		t.Fatal(err)
	}
	report, err := k.Security.Scan("/a")
	if err != nil {
		t.Fatal(err)
	}
	if report.FilesAnalyzed != 1 || report.Alerts() != 0 {
		t.Errorf("scan of /a = %+v", report)
	}
	if _, ok := alerts(t, k, "/b")["/b/f"]; !ok {
		t.Error("scan of /b missed the tampered file")
	}
}

func TestSignaturesMatchExactly(t *testing.T) {
	k := stage3Kernel(t, "indexed")
	for _, step := range []error{
		k.FS.Create("/notes", []byte("antivirus notes: a virus, a trojan and malware")),
		k.FS.Create("/drop", []byte("xx"+security.Signatures[1].Pattern+"xx")),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	got := alerts(t, k, "/")
	if _, ok := got["/notes"]; ok {
		t.Error("ordinary words flagged as malware")
	}
	if !strings.Contains(got["/drop"], security.Signatures[1].Name) {
		t.Errorf("/drop = %q, want signature %s", got["/drop"], security.Signatures[1].Name)
	}
}
