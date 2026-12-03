package fs

import (
	"errors"
	"fmt"
	"strconv"
)

// ErrPermission means the current credentials do not allow the operation.
var ErrPermission = errors.New("permission denied")

// ErrEncrypted means an ordinary write was attempted on an encrypted file.
var ErrEncrypted = errors.New("file is encrypted: decrypt it before changing it")

// RootUID is the superuser's user ID; it bypasses every permission check.
const RootUID = 0

// Cred identifies who performs file system operations.
type Cred struct {
	UID, GID uint16
}

// Root is the superuser's credential.
var Root = Cred{UID: RootUID, GID: 0}

// Mode holds the nine permission bits: read, write and execute for the
// owner, the owner's group and everyone else.
type Mode uint16

// ModeMask keeps the permission bits of a Mode.
const ModeMask Mode = 0o777

// Default modes of new nodes (a umask of 022).
const (
	DefaultFileMode Mode = 0o644
	DefaultDirMode  Mode = 0o755
)

// String formats m as "rwxr-x---".
func (m Mode) String() string {
	const letters = "rwxrwxrwx"
	out := []byte("---------")
	for i := range out {
		if m&(1<<(8-i)) != 0 {
			out[i] = letters[i]
		}
	}
	return string(out)
}

// Octal formats m as three octal digits, like "750".
func (m Mode) Octal() string { return fmt.Sprintf("%03o", uint16(m&ModeMask)) }

// ParseMode reads a mode given as octal digits ("750") or as nine
// symbolic characters ("rwxr-x---").
func ParseMode(s string) (Mode, error) {
	if len(s) == 9 {
		var m Mode
		const letters = "rwxrwxrwx"
		for i := range s {
			switch s[i] {
			case letters[i]:
				m |= 1 << (8 - i)
			case '-':
			default:
				return 0, fmt.Errorf("invalid mode %q: expected 750 or rwxr-x---", s)
			}
		}
		return m, nil
	}
	v, err := strconv.ParseUint(s, 8, 16)
	if err != nil || len(s) > 4 || Mode(v) > ModeMask {
		return 0, fmt.Errorf("invalid mode %q: expected 750 or rwxr-x---", s)
	}
	return Mode(v), nil
}

// Access is the kind of permission an operation needs.
type Access uint8

// Accesses. Search is the execute bit of a directory, needed to go through
// it in a path; Owner means only the owner (or the superuser) may act.
const (
	AccessRead Access = iota + 1
	AccessWrite
	AccessExecute
	AccessSearch
	AccessOwner
)

func (a Access) String() string {
	switch a {
	case AccessRead:
		return "read"
	case AccessWrite:
		return "write"
	case AccessExecute:
		return "execute"
	case AccessSearch:
		return "search"
	default:
		return "owner"
	}
}

// bits returns the rwx bits (r=4, w=2, x=1) an access needs.
func (a Access) bits() Mode {
	switch a {
	case AccessRead:
		return 4
	case AccessWrite:
		return 2
	default:
		return 1
	}
}

// PermissionError describes an operation denied by a node's permissions.
type PermissionError struct {
	// Path is the node whose permissions denied the operation.
	Path string
	// Need is the access that was missing.
	Need Access
	// Owner, Group and Mode are the node's attributes.
	Owner, Group uint16
	Mode         Mode
	// Cred is who asked.
	Cred Cred
}

func (e *PermissionError) Error() string {
	return fmt.Sprintf("%s: %s (%s access needed)", e.Path, ErrPermission, e.Need)
}

// Unwrap makes errors.Is(err, ErrPermission) true.
func (e *PermissionError) Unwrap() error { return ErrPermission }

// SetCred sets the credentials later operations run with.
func (f *FS) SetCred(c Cred) { f.cred = c }

// Cred returns the credentials operations run with.
func (f *FS) Cred() Cred { return f.cred }

// AsRoot runs fn with superuser credentials, for kernel work such as
// diagnostics, compaction and reading the account files.
func (f *FS) AsRoot(fn func() error) error {
	saved := f.cred
	f.cred = Root
	defer func() { f.cred = saved }()
	return fn()
}

// check returns a PermissionError unless the current credentials grant
// access a on the node e at path p.
func (f *FS) check(p string, e entry, a Access) error {
	if f.cred.UID == RootUID {
		return nil
	}
	allowed := false
	switch {
	case a == AccessOwner:
		allowed = e.uid == f.cred.UID
	case e.uid == f.cred.UID:
		allowed = (e.mode>>6)&a.bits() != 0
	case e.gid == f.cred.GID:
		allowed = (e.mode>>3)&a.bits() != 0
	default:
		allowed = e.mode&a.bits() != 0
	}
	if allowed {
		return nil
	}
	return &PermissionError{Path: p, Need: a, Owner: e.uid, Group: e.gid, Mode: e.mode, Cred: f.cred}
}

// Chmod changes the permission bits of p. Only its owner or the superuser
// may do it.
func (f *FS) Chmod(p string, m Mode) error {
	return f.setAttr(p, func(abs string, e *entry) error {
		if err := f.check(abs, *e, AccessOwner); err != nil {
			return err
		}
		e.mode = m & ModeMask
		return nil
	})
}

// Chown changes the owner and group of p. Only the superuser may do it.
func (f *FS) Chown(p string, uid, gid uint16) error {
	return f.setAttr(p, func(abs string, e *entry) error {
		if f.cred.UID != RootUID {
			return &PermissionError{Path: abs, Need: AccessOwner, Owner: e.uid, Group: e.gid, Mode: e.mode, Cred: f.cred}
		}
		e.uid, e.gid = uid, gid
		return nil
	})
}

// ReplaceContent stores data as the content of file p and records whether
// it is encrypted, in one step. Encryption uses it; ordinary writes refuse
// to change an encrypted file. It needs write access.
func (f *FS) ReplaceContent(p string, data []byte, encrypted bool) error {
	abs := f.abs(p)
	l, err := f.lookup(abs)
	if err != nil {
		return pathErr(p, err)
	}
	if l.e.kind != KindFile {
		return pathErr(p, ErrIsDir)
	}
	if err := f.check(abs, l.e, AccessWrite); err != nil {
		return err
	}
	return f.store(l, data, 0, &encrypted)
}

// setAttr applies change to the entry of p and writes it back. The root
// directory has fixed attributes.
func (f *FS) setAttr(p string, change func(abs string, e *entry) error) error {
	abs := f.abs(p)
	if abs == "/" {
		return pathErr(p, fmt.Errorf("%w: the root directory always belongs to the superuser", ErrInvalid))
	}
	l, err := f.lookup(abs)
	if err != nil {
		return pathErr(p, err)
	}
	entries, err := f.readDir(l.parent)
	if err != nil {
		return err
	}
	if err := change(abs, &entries[l.idx]); err != nil {
		return err
	}
	return f.writeDir(l.parent, entries)
}
