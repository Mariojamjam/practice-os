// Package security implements operating system security mechanisms: user and
// kernel modes, authentication and identity with salted SHA-256 password hashing,
// file-system access control lists (ACL/permission matrix), data encryption at rest,
// and block-level integrity auditing with simulated antivirus scanning.
package security

import (
	"fmt"
	"path"
	"strings"
	"sync"
)

// Mode represents the simulator execution privilege level.
type Mode string

const (
	// ModeUser is the unprivileged user execution mode.
	ModeUser Mode = "MODO_USUARIO"
	// ModeKernel is the privileged kernel (root / superuser) execution mode.
	ModeKernel Mode = "MODO_KERNEL"
)

// User represents a registered system user.
type User struct {
	UID      int    `json:"uid"`
	Username string `json:"username"`
	GID      int    `json:"gid"`
	Group    string `json:"group"`
	Salt     string `json:"salt"`
	Password string `json:"password_hash"`
}

// Group represents a user group.
type Group struct {
	GID  int    `json:"gid"`
	Name string `json:"name"`
}

// Action represents an access type evaluated against the ACL.
type Action string

const (
	ActionRead    Action = "LEITURA"
	ActionWrite   Action = "ESCRITA"
	ActionExecute Action = "EXECUÇÃO"
)

// Perm represents UNIX-like 9-bit permissions (e.g. 0750).
type Perm uint16

// String formats the permission as a symbolic string like "rwxr-x---".
func (p Perm) String() string {
	chars := []byte("---------")
	flags := []struct {
		bit  Perm
		char byte
	}{
		{0400, 'r'}, {0200, 'w'}, {0100, 'x'},
		{0040, 'r'}, {0020, 'w'}, {0010, 'x'},
		{0004, 'r'}, {0002, 'w'}, {0001, 'x'},
	}
	for i, f := range flags {
		if p&f.bit != 0 {
			chars[i] = f.char
		}
	}
	return string(chars)
}

// Octal formats the permission as a 3-digit octal string like "750".
func (p Perm) Octal() string {
	return fmt.Sprintf("%03o", p&0777)
}

// ParsePerm parses an octal or symbolic permission representation.
func ParsePerm(s string) (Perm, error) {
	s = strings.TrimSpace(s)
	if len(s) == 3 || len(s) == 4 {
		var val uint16
		_, err := fmt.Sscanf(s, "%o", &val)
		if err == nil && val <= 0777 {
			return Perm(val), nil
		}
	}
	if len(s) == 9 {
		var p Perm
		pattern := "rwxrwxrwx"
		bits := []Perm{0400, 0200, 0100, 0040, 0020, 0010, 0004, 0002, 0001}
		for i := 0; i < 9; i++ {
			if s[i] == pattern[i] {
				p |= bits[i]
			} else if s[i] != '-' {
				return 0, fmt.Errorf("invalid permission character '%c' in %q", s[i], s)
			}
		}
		return p, nil
	}
	return 0, fmt.Errorf("invalid permission syntax %q (expected 3 octal digits like 750 or 9 chars like rwxr-x---)", s)
}

// AccessEntry defines the owner, group, and permissions for a file system object.
type AccessEntry struct {
	Owner       string `json:"owner"`
	Group       string `json:"group"`
	Permissions Perm   `json:"permissions"`
}

// ACLCheckResult captures the audit verification of an access control request.
type ACLCheckResult struct {
	Object     string `json:"object"`
	Owner      string `json:"owner"`
	Group      string `json:"group"`
	PermStr    string `json:"permissions_str"`
	Action     string `json:"action"`
	ActionType Action `json:"action_type"`
	User       string `json:"user"`
	UserGroup  string `json:"user_group"`
	Granted    bool   `json:"granted"`
	DenialNote string `json:"denial_note,omitempty"`
}

// ACLError is returned when an operation is denied by the security ACL.
type ACLError struct {
	Check ACLCheckResult
}

func (e *ACLError) Error() string {
	return fmt.Sprintf("permission denied on '%s' for user '%s'", e.Check.Object, e.Check.User)
}

// PrivilegeError is returned when a critical system operation is attempted in user mode.
type PrivilegeError struct {
	Op   string
	Mode Mode
}

func (e *PrivilegeError) Error() string {
	return fmt.Sprintf("a operação '%s' é crítica e exige Modo Kernel (Superusuário/Root). Modo atual: %s", e.Op, e.Mode)
}

// State represents the serialized security state for session images.
type State struct {
	Users          []User                 `json:"users"`
	Groups         []Group                `json:"groups"`
	CurrentUser    string                 `json:"current_user"`
	Mode           Mode                   `json:"mode"`
	ACL            map[string]AccessEntry `json:"acl"`
	EncryptedFiles []string               `json:"encrypted_files"`
	BlockHashes    map[int64]string       `json:"block_hashes"`
	AuditLogs      []string               `json:"audit_logs"`
}

// Manager manages authentication, privileges, ACLs, encryption, and integrity auditing.
type Manager struct {
	mu             sync.RWMutex
	users          map[string]User
	groups         map[string]Group
	currentUser    User
	mode           Mode
	acl            map[string]AccessEntry
	encryptedFiles map[string]bool
	blockHashes    map[int64]string
	auditLogs      []string
}

// New returns an initialized security manager with default accounts (root, carlos)
// and groups (admin, devs).
func New() *Manager {
	m := &Manager{
		users:          make(map[string]User),
		groups:         make(map[string]Group),
		acl:            make(map[string]AccessEntry),
		encryptedFiles: make(map[string]bool),
		blockHashes:    make(map[int64]string),
		auditLogs:      make([]string, 0),
	}

	// Default groups
	m.groups["admin"] = Group{GID: 0, Name: "admin"}
	m.groups["devs"] = Group{GID: 1000, Name: "devs"}

	// Default users with salted SHA-256 hashes
	rootSalt := "rootsalt_sec99"
	m.users["root"] = User{
		UID:      0,
		Username: "root",
		GID:      0,
		Group:    "admin",
		Salt:     rootSalt,
		Password: HashPassword("root", rootSalt),
	}

	carlosSalt := "carlossalt_dev01"
	m.users["carlos"] = User{
		UID:      1000,
		Username: "carlos",
		GID:      1000,
		Group:    "devs",
		Salt:     carlosSalt,
		Password: HashPassword("123456", carlosSalt),
	}

	// Initial session starts as root in Kernel Mode
	m.currentUser = m.users["root"]
	m.mode = ModeKernel

	// Default ACL for root directory
	m.acl["/"] = AccessEntry{Owner: "root", Group: "admin", Permissions: 0755}

	return m
}

// CurrentUser returns the currently authenticated user.
func (m *Manager) CurrentUser() User {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.currentUser
}

// CurrentMode returns the current execution mode (MODO_USUARIO or MODO_KERNEL).
func (m *Manager) CurrentMode() Mode {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.mode
}

// RequireKernelMode returns an error if the current execution mode is not ModeKernel.
func (m *Manager) RequireKernelMode(op string) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.mode != ModeKernel {
		msg := fmt.Sprintf("Tentativa não autorizada de executar operação crítica '%s' em %s", op, m.mode)
		m.logAuditLocked(msg)
		return &PrivilegeError{Op: op, Mode: m.mode}
	}
	return nil
}

// LogAudit records an event in the security audit logs.
func (m *Manager) LogAudit(entry string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logAuditLocked(entry)
}

func (m *Manager) logAuditLocked(entry string) {
	m.auditLogs = append(m.auditLogs, entry)
}

// AuditLogs returns a copy of the security audit logs.
func (m *Manager) AuditLogs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, len(m.auditLogs))
	copy(out, m.auditLogs)
	return out
}

// State returns the serializable security state.
func (m *Manager) State() State {
	m.mu.RLock()
	defer m.mu.RUnlock()

	s := State{
		CurrentUser: m.currentUser.Username,
		Mode:        m.mode,
		ACL:         make(map[string]AccessEntry, len(m.acl)),
		BlockHashes: make(map[int64]string, len(m.blockHashes)),
		AuditLogs:   append([]string(nil), m.auditLogs...),
	}
	for _, u := range m.users {
		s.Users = append(s.Users, u)
	}
	for _, g := range m.groups {
		s.Groups = append(s.Groups, g)
	}
	for k, v := range m.acl {
		s.ACL[k] = v
	}
	for p, enc := range m.encryptedFiles {
		if enc {
			s.EncryptedFiles = append(s.EncryptedFiles, p)
		}
	}
	for b, h := range m.blockHashes {
		s.BlockHashes[b] = h
	}
	return s
}

// LoadState restores the security manager state.
func (m *Manager) LoadState(s State) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.users = make(map[string]User)
	for _, u := range s.Users {
		m.users[u.Username] = u
	}
	m.groups = make(map[string]Group)
	for _, g := range s.Groups {
		m.groups[g.Name] = g
	}
	m.acl = make(map[string]AccessEntry)
	for k, v := range s.ACL {
		m.acl[k] = v
	}
	m.encryptedFiles = make(map[string]bool)
	for _, p := range s.EncryptedFiles {
		m.encryptedFiles[p] = true
	}
	m.blockHashes = make(map[int64]string)
	for b, h := range s.BlockHashes {
		m.blockHashes[b] = h
	}
	m.auditLogs = append([]string(nil), s.AuditLogs...)

	if u, ok := m.users[s.CurrentUser]; ok {
		m.currentUser = u
	} else if u, ok := m.users["root"]; ok {
		m.currentUser = u
	}
	if s.Mode != "" {
		m.mode = s.Mode
	} else if m.currentUser.Username == "root" {
		m.mode = ModeKernel
	} else {
		m.mode = ModeUser
	}
}

// CleanPath normalizes a file system path.
func CleanPath(p string) string {
	if p == "" {
		return "/"
	}
	if !path.IsAbs(p) {
		p = "/" + p
	}
	return path.Clean(p)
}
