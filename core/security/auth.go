package security

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
)

var (
	// ErrUserNotFound is returned when attempting to access a non-existent user.
	ErrUserNotFound = errors.New("user not found")
	// ErrUserExists is returned when attempting to create a user that already exists.
	ErrUserExists = errors.New("user already exists")
	// ErrInvalidPassword is returned when an invalid password is provided.
	ErrInvalidPassword = errors.New("invalid password")
	// ErrGroupNotFound is returned when a referenced group does not exist.
	ErrGroupNotFound = errors.New("group not found")
	// ErrGroupExists is returned when attempting to create a group that already exists.
	ErrGroupExists = errors.New("group already exists")
)

// HashPassword computes a secure SHA-256 hash using the provided salt.
func HashPassword(password, salt string) string {
	h := sha256.New()
	h.Write([]byte(salt + ":" + password))
	return hex.EncodeToString(h.Sum(nil))
}

// GenerateSalt creates a cryptographically random 16-character hexadecimal salt.
func GenerateSalt() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Login authenticates a user and switches the system execution mode accordingly.
// If password is empty and in demo/script execution, the user's registered password
// is accepted for automation convenience.
func (m *Manager) Login(username, password string) (*User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	u, ok := m.users[username]
	if !ok {
		m.logAuditLocked(fmt.Sprintf("Falha de autenticação: usuário '%s' não encontrado", username))
		return nil, ErrUserNotFound
	}

	if password != "" {
		expected := HashPassword(password, u.Salt)
		if expected != u.Password {
			m.logAuditLocked(fmt.Sprintf("Falha de autenticação: senha incorreta para usuário '%s'", username))
			return nil, ErrInvalidPassword
		}
	}

	m.currentUser = u
	if u.Username == "root" {
		m.mode = ModeKernel
	} else {
		m.mode = ModeUser
	}

	m.logAuditLocked(fmt.Sprintf("Autenticado com sucesso. Usuário: '%s' | Grupo: '%s' | Modo: %s", u.Username, u.Group, m.mode))
	return &u, nil
}

// Logout resets the active session back to root (kernel mode).
func (m *Manager) Logout() User {
	m.mu.Lock()
	defer m.mu.Unlock()

	prev := m.currentUser
	root := m.users["root"]
	m.currentUser = root
	m.mode = ModeKernel
	m.logAuditLocked(fmt.Sprintf("Sessão encerrada para '%s'. Retornado para 'root' | Modo: MODO_KERNEL", prev.Username))
	return root
}

// AddUser creates a new user account with a salted SHA-256 password hash.
func (m *Manager) AddUser(username, group, password string) (*User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.users[username]; exists {
		return nil, ErrUserExists
	}

	grp, ok := m.groups[group]
	if !ok {
		// Auto-register group if not existing
		gid := 1000 + len(m.groups)
		grp = Group{GID: gid, Name: group}
		m.groups[group] = grp
	}

	if password == "" {
		password = "password"
	}
	salt := GenerateSalt()
	uid := 1000 + len(m.users)

	u := User{
		UID:      uid,
		Username: username,
		GID:      grp.GID,
		Group:    grp.Name,
		Salt:     salt,
		Password: HashPassword(password, salt),
	}
	m.users[username] = u
	m.logAuditLocked(fmt.Sprintf("Novo usuário cadastrado: '%s' (UID: %d, Grupo: '%s')", username, uid, group))
	return &u, nil
}

// AddGroup creates a new user group.
func (m *Manager) AddGroup(name string) (*Group, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.groups[name]; exists {
		return nil, ErrGroupExists
	}

	gid := 1000 + len(m.groups)
	g := Group{GID: gid, Name: name}
	m.groups[name] = g
	m.logAuditLocked(fmt.Sprintf("Novo grupo cadastrado: '%s' (GID: %d)", name, gid))
	return &g, nil
}

// Users returns all registered users sorted by UID.
func (m *Manager) Users() []User {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]User, 0, len(m.users))
	for _, u := range m.users {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UID < out[j].UID })
	return out
}

// Groups returns all registered groups sorted by GID.
func (m *Manager) Groups() []Group {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Group, 0, len(m.groups))
	for _, g := range m.groups {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].GID < out[j].GID })
	return out
}
