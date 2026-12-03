package fs_test

import (
	"errors"
	"testing"

	"github.com/Mariojamjam/practice-os/core/fs"
	"github.com/Mariojamjam/practice-os/core/fs/alloc"
)

var carlos = fs.Cred{UID: 1000, GID: 1000}

// denied asserts that err is a permission error on path for access need.
func denied(t *testing.T, err error, path string, need fs.Access) {
	t.Helper()
	var pe *fs.PermissionError
	if !errors.As(err, &pe) || pe.Path != path || pe.Need != need {
		t.Errorf("err = %v, want %s access denied on %s", err, need, path)
	}
}

func TestModeParsing(t *testing.T) {
	for in, want := range map[string]fs.Mode{"750": 0o750, "0644": 0o644, "rwxr-x---": 0o750, "---------": 0} {
		m, err := fs.ParseMode(in)
		if err != nil || m != want {
			t.Errorf("ParseMode(%q) = %o, %v", in, m, err)
		}
	}
	for _, bad := range []string{"", "8", "1000", "rwxrwxrwz", "rw-"} {
		if _, err := fs.ParseMode(bad); err == nil {
			t.Errorf("ParseMode(%q): want error", bad)
		}
	}
	if m := fs.Mode(0o750); m.String() != "rwxr-x---" || m.Octal() != "750" {
		t.Errorf("0750 = %s / %s", m, m.Octal())
	}
}

func TestNewNodesBelongToTheCreator(t *testing.T) {
	f := newFS(t, alloc.Indexed, 512, 64)
	must(t, f.Mkdir("/home"))
	must(t, f.Chmod("/home", 0o777))
	f.SetCred(carlos)
	must(t, f.Mkdir("/home/c"))
	must(t, f.Create("/home/c/a.txt", []byte("hi")))
	d, err := f.Stat("/home/c")
	must(t, err)
	file, err := f.Stat("/home/c/a.txt")
	must(t, err)
	if d.UID != 1000 || d.GID != 1000 || d.Mode != fs.DefaultDirMode {
		t.Errorf("dir = %+v", d)
	}
	if file.UID != 1000 || file.Mode != fs.DefaultFileMode {
		t.Errorf("file = %+v", file)
	}
}

func TestPathSearchNeedsExecute(t *testing.T) {
	f := newFS(t, alloc.Indexed, 512, 64)
	must(t, f.Mkdir("/priv"))
	must(t, f.Create("/priv/f.txt", []byte("hidden")))
	must(t, f.Chmod("/priv/f.txt", 0o644))
	must(t, f.Chmod("/priv", 0o700))
	f.SetCred(carlos)

	_, err := f.Read("/priv/f.txt")
	denied(t, err, "/priv", fs.AccessSearch)
	_, err = f.Stat("/priv/f.txt")
	denied(t, err, "/priv", fs.AccessSearch)
	_, err = f.List("/priv")
	denied(t, err, "/priv", fs.AccessRead)
	denied(t, f.Chdir("/priv"), "/priv", fs.AccessSearch)
}

func TestParentDirectoryGuardsItsEntries(t *testing.T) {
	f := newFS(t, alloc.Indexed, 512, 64)
	must(t, f.Mkdir("/rootonly"))
	must(t, f.Create("/rootonly/f.txt", []byte("x")))
	must(t, f.Chmod("/rootonly/f.txt", 0o666))
	must(t, f.Mkdir("/tmp"))
	must(t, f.Chmod("/tmp", 0o777))
	f.SetCred(carlos)
	must(t, f.Create("/tmp/mine.txt", []byte("m")))

	// The file is writable by anyone, but its directory is not.
	must(t, f.Append("/rootonly/f.txt", []byte("y")))
	denied(t, f.Remove("/rootonly/f.txt", false), "/rootonly", fs.AccessWrite)
	denied(t, f.Create("/rootonly/new", nil), "/rootonly", fs.AccessWrite)
	denied(t, f.Move("/tmp/mine.txt", "/rootonly/stolen.txt"), "/rootonly", fs.AccessWrite)
	denied(t, f.Move("/rootonly/f.txt", "/tmp/f.txt"), "/rootonly", fs.AccessWrite)
	must(t, f.Move("/tmp/mine.txt", "/tmp/renamed.txt"))
}

func TestRecursiveRemoveNeedsEveryDirectory(t *testing.T) {
	f := newFS(t, alloc.Indexed, 512, 64)
	must(t, f.Mkdir("/tmp"))
	must(t, f.Chmod("/tmp", 0o777))
	f.SetCred(carlos)
	must(t, f.Mkdir("/tmp/d"))
	f.SetCred(fs.Root)
	must(t, f.Mkdir("/tmp/d/locked"))
	must(t, f.Create("/tmp/d/locked/f", []byte("x")))
	f.SetCred(carlos)

	denied(t, f.Remove("/tmp/d", true), "/tmp/d/locked", fs.AccessWrite)
	if _, err := f.Stat("/tmp/d/locked/f"); err != nil {
		t.Errorf("a refused removal must delete nothing: %v", err)
	}
}

func TestOnlyOwnerChangesModeAndOnlyRootChangesOwner(t *testing.T) {
	f := newFS(t, alloc.Indexed, 512, 64)
	must(t, f.Create("/root.txt", nil))
	must(t, f.Mkdir("/tmp"))
	must(t, f.Chmod("/tmp", 0o777))
	f.SetCred(carlos)
	must(t, f.Create("/tmp/mine.txt", nil))

	denied(t, f.Chmod("/root.txt", 0o777), "/root.txt", fs.AccessOwner)
	must(t, f.Chmod("/tmp/mine.txt", 0o600))
	denied(t, f.Chown("/tmp/mine.txt", 2000, 2000), "/tmp/mine.txt", fs.AccessOwner)

	f.SetCred(fs.Root)
	must(t, f.Chown("/tmp/mine.txt", 2000, 3000))
	n, err := f.Stat("/tmp/mine.txt")
	must(t, err)
	if n.UID != 2000 || n.GID != 3000 || n.Mode != 0o600 {
		t.Errorf("after chown = %+v", n)
	}
	if err := f.Chmod("/", 0o777); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("chmod / = %v", err)
	}
}

func TestGroupAndOtherBits(t *testing.T) {
	f := newFS(t, alloc.Indexed, 512, 64)
	must(t, f.Create("/shared", []byte("s")))
	must(t, f.Chown("/shared", 0, 1000))
	must(t, f.Chmod("/shared", 0o640))

	f.SetCred(carlos) // in group 1000
	if _, err := f.Read("/shared"); err != nil {
		t.Errorf("group member reads: %v", err)
	}
	denied(t, f.Append("/shared", []byte("x")), "/shared", fs.AccessWrite)

	f.SetCred(fs.Cred{UID: 2000, GID: 2000})
	_, err := f.Read("/shared")
	denied(t, err, "/shared", fs.AccessRead)
}

// Permissions belong to the node, wherever it goes.
func TestAttributesSurviveMoveAndCompaction(t *testing.T) {
	f := newFS(t, alloc.Contiguous, 512, 64)
	must(t, f.Mkdir("/d"))
	must(t, f.Create("/gap", make([]byte, 1024)))
	must(t, f.Create("/d/secret", []byte("s")))
	must(t, f.Chmod("/d/secret", 0o600))
	must(t, f.Chown("/d/secret", 1000, 1000))
	must(t, f.ReplaceContent("/d/secret", []byte("sealed"), true))
	must(t, f.Move("/d", "/e"))
	must(t, f.Remove("/gap", false))
	moves, err := f.Compact()
	must(t, err)
	if len(moves) == 0 {
		t.Fatal("compaction moved nothing")
	}

	n, err := f.Stat("/e/secret")
	must(t, err)
	if n.Mode != 0o600 || n.UID != 1000 || n.GID != 1000 || !n.Encrypted {
		t.Errorf("after move and compaction = %+v", n)
	}
	f.SetCred(fs.Cred{UID: 2000, GID: 2000})
	_, err = f.Read("/e/secret")
	denied(t, err, "/e/secret", fs.AccessRead)
}

func TestEncryptedFilesRefuseOrdinaryWrites(t *testing.T) {
	f := newFS(t, alloc.Indexed, 512, 64)
	must(t, f.Create("/s", []byte("plain")))
	must(t, f.ReplaceContent("/s", []byte("cipher"), true))
	for name, err := range map[string]error{
		"append":    f.Append("/s", []byte("x")),
		"overwrite": f.Overwrite("/s", []byte("x")),
		"resize":    f.Resize("/s", 1),
	} {
		if !errors.Is(err, fs.ErrEncrypted) {
			t.Errorf("%s = %v, want ErrEncrypted", name, err)
		}
	}
	must(t, f.ReplaceContent("/s", []byte("plain"), false))
	must(t, f.Append("/s", []byte("!")))
	data, err := f.Read("/s")
	must(t, err)
	if string(data) != "plain!" {
		t.Errorf("content = %q", data)
	}
}

func TestAsRootRestoresTheCaller(t *testing.T) {
	f := newFS(t, alloc.Indexed, 512, 64)
	must(t, f.Mkdir("/priv"))
	must(t, f.Chmod("/priv", 0o700))
	f.SetCred(carlos)
	must(t, f.AsRoot(func() error {
		_, err := f.List("/priv")
		return err
	}))
	if f.Cred() != carlos {
		t.Errorf("cred after AsRoot = %+v", f.Cred())
	}
}
