// Package security implements the operating system's protection mechanisms:
// user and kernel modes, users and groups with salted SHA-256 password
// hashes, encryption at rest and block-level integrity auditing with a
// simulated antivirus.
//
// File permissions (owner, group and rwx bits) are file system metadata:
// they live in the directory entries on disk and are enforced by package fs
// against the credentials of the session this package authenticates.
package security

import (
	"errors"
	"fmt"
	"math/rand/v2"

	"github.com/Mariojamjam/practice-os/core/fs"
)

// Mode is the execution privilege level of the session.
type Mode string

const (
	// ModeUser is the unprivileged user mode.
	ModeUser Mode = "USER_MODE"
	// ModeKernel is the privileged mode of the superuser (root).
	ModeKernel Mode = "KERNEL_MODE"
)

// User is a registered account.
type User struct {
	Name  string `json:"name"`
	UID   uint16 `json:"uid"`
	GID   uint16 `json:"gid"`
	Group string `json:"group"`
	Salt  string `json:"salt"`
	Hash  string `json:"hash"`
}

// Group is a user group.
type Group struct {
	Name string `json:"name"`
	GID  uint16 `json:"gid"`
}

// PrivilegeError is returned when a privileged operation runs in user mode.
type PrivilegeError struct {
	Op   string
	Mode Mode
}

func (e *PrivilegeError) Error() string {
	return fmt.Sprintf("operation '%s' is privileged and needs kernel mode (root); current mode: %s", e.Op, e.Mode)
}

// ACLError is a file system permission denial described with account
// names, as the access-control check reports it.
type ACLError struct {
	Path       string
	Need       fs.Access
	Owner      string
	Group      string
	Mode       fs.Mode
	User       string
	UserGroup  string
	underlying error
}

func (e *ACLError) Error() string {
	return fmt.Sprintf("permission denied on '%s' for user '%s' (%s access needed)", e.Path, e.User, e.Need)
}

// Unwrap returns the file system error.
func (e *ACLError) Unwrap() error { return e.underlying }

// State is the session state saved in images.
type State struct {
	Users       []User           `json:"users"`
	Groups      []Group          `json:"groups"`
	User        string           `json:"user"`
	Audit       []string         `json:"audit"`
	BlockHashes map[int64]string `json:"block_hashes"`
}

// Manager authenticates sessions, checks privileges and audits events.
type Manager struct {
	fs          *fs.FS
	users       map[string]User
	groups      map[string]Group
	session     User
	audit       []string
	blockHashes map[int64]string
	seed        int64
	rng         *rand.Rand
}

// New returns a manager whose session is the superuser's. The only account
// is root (group admin, password "root"); salts of new accounts come from a
// source seeded with seed, so runs are reproducible.
func New(seed int64) *Manager {
	m := &Manager{users: map[string]User{}, groups: map[string]Group{}, blockHashes: map[int64]string{}, seed: seed}
	m.reseed(0)
	m.groups["admin"] = Group{Name: "admin", GID: 0}
	m.users["root"] = User{Name: "root", UID: fs.RootUID, GID: 0, Group: "admin", Salt: "root", Hash: HashPassword("root", "root")}
	m.session = m.users["root"]
	return m
}

// reseed restarts the salt source, mixed with n so that a restored state
// does not hand out the salts its accounts already use.
func (m *Manager) reseed(n int) {
	s := uint64(m.seed)
	m.rng = rand.New(rand.NewPCG(s, s^0x5eed5a17^uint64(n)))
}

// Mount attaches the file system whose operations run with the session's
// credentials.
func (m *Manager) Mount(f *fs.FS) {
	m.fs = f
	m.applyCred()
}

func (m *Manager) applyCred() {
	if m.fs != nil {
		m.fs.SetCred(fs.Cred{UID: m.session.UID, GID: m.session.GID})
	}
}

// CurrentUser returns the session's user.
func (m *Manager) CurrentUser() User { return m.session }

// CurrentMode returns the session's privilege level: kernel mode for the
// superuser, user mode for everyone else.
func (m *Manager) CurrentMode() Mode {
	if m.session.UID == fs.RootUID {
		return ModeKernel
	}
	return ModeUser
}

// RequireKernelMode returns a PrivilegeError, and records the attempt,
// unless the session runs in kernel mode.
func (m *Manager) RequireKernelMode(op string) error {
	if mode := m.CurrentMode(); mode != ModeKernel {
		m.Log(fmt.Sprintf("Unauthorized attempt to run privileged operation '%s' by '%s' in %s", op, m.session.Name, mode))
		return &PrivilegeError{Op: op, Mode: mode}
	}
	return nil
}

// Explain turns a file system permission error into an ACLError with
// account names and records the denial. Other errors pass through.
func (m *Manager) Explain(err error) error {
	var pe *fs.PermissionError
	if !errors.As(err, &pe) {
		return err
	}
	ae := &ACLError{
		Path: pe.Path, Need: pe.Need, Mode: pe.Mode,
		Owner: m.userName(pe.Owner), Group: m.groupName(pe.Group),
		User: m.session.Name, UserGroup: m.session.Group,
		underlying: err,
	}
	m.Log(fmt.Sprintf("Access denied: %s on '%s' by user '%s' (group: %s)", pe.Need, pe.Path, ae.User, ae.UserGroup))
	return ae
}

// Log records an event in the audit log.
func (m *Manager) Log(entry string) { m.audit = append(m.audit, entry) }

// AuditLog returns the audit log, oldest first.
func (m *Manager) AuditLog() []string { return append([]string(nil), m.audit...) }

// State returns the state to save.
func (m *Manager) State() State {
	hashes := make(map[int64]string, len(m.blockHashes))
	for b, h := range m.blockHashes {
		hashes[b] = h
	}
	return State{Users: m.Users(), Groups: m.Groups(), User: m.session.Name, Audit: m.AuditLog(), BlockHashes: hashes}
}

// LoadState restores a saved state.
func (m *Manager) LoadState(s State) {
	m.users, m.groups = map[string]User{}, map[string]Group{}
	for _, u := range s.Users {
		m.users[u.Name] = u
	}
	for _, g := range s.Groups {
		m.groups[g.Name] = g
	}
	m.reseed(len(m.users))
	m.session = Guest
	if u, ok := m.users[s.User]; ok {
		m.session = u
	}
	m.audit = append([]string(nil), s.Audit...)
	m.blockHashes = make(map[int64]string, len(s.BlockHashes))
	for b, h := range s.BlockHashes {
		m.blockHashes[b] = h
	}
	m.applyCred()
}

func (m *Manager) userName(uid uint16) string {
	for _, u := range m.users {
		if u.UID == uid {
			return u.Name
		}
	}
	return fmt.Sprintf("%d", uid)
}

func (m *Manager) groupName(gid uint16) string {
	for _, g := range m.groups {
		if g.GID == gid {
			return g.Name
		}
	}
	return fmt.Sprintf("%d", gid)
}
