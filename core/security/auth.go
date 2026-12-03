package security

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
)

var (
	// ErrUserNotFound means no account has that name.
	ErrUserNotFound = errors.New("user not found")
	// ErrUserExists means the account name is taken.
	ErrUserExists = errors.New("user already exists")
	// ErrInvalidPassword means the password does not match.
	ErrInvalidPassword = errors.New("invalid password")
	// ErrGroupNotFound means no group has that name.
	ErrGroupNotFound = errors.New("group not found")
	// ErrGroupExists means the group name is taken.
	ErrGroupExists = errors.New("group already exists")
	// ErrPasswordRequired means login was attempted without a password.
	ErrPasswordRequired = errors.New("a password is required")
)

// Guest is the session after logout: an unprivileged user with no
// account, who gets the "others" permission bits everywhere.
var Guest = User{Name: "guest", UID: 65534, GID: 65534, Group: "guest"}

// HashPassword returns hex(SHA-256(salt + ":" + password)).
func HashPassword(password, salt string) string {
	h := sha256.Sum256([]byte(salt + ":" + password))
	return hex.EncodeToString(h[:])
}

// newSalt returns 8 bytes from the seeded source as hex.
func (m *Manager) newSalt() string {
	b := make([]byte, 8)
	for i := range b {
		b[i] = byte(m.rng.Uint32())
	}
	return hex.EncodeToString(b)
}

// Login authenticates a user by password and makes it the session's user.
func (m *Manager) Login(name, password string) (User, error) {
	if password == "" {
		return User{}, ErrPasswordRequired
	}
	u, ok := m.users[name]
	if !ok {
		m.Log(fmt.Sprintf("Authentication failed: user '%s' not found", name))
		return User{}, ErrUserNotFound
	}
	if HashPassword(password, u.Salt) != u.Hash {
		m.Log(fmt.Sprintf("Authentication failed: wrong password for user '%s'", name))
		return User{}, ErrInvalidPassword
	}
	m.session = u
	m.applyCred()
	m.Log(fmt.Sprintf("Authenticated. User: '%s' | Group: '%s' | Mode: %s", u.Name, u.Group, m.CurrentMode()))
	return u, nil
}

// Logout ends the session: until the next login the session is the
// unprivileged guest.
func (m *Manager) Logout() User {
	prev := m.session
	m.session = Guest
	m.applyCred()
	m.Log(fmt.Sprintf("Session closed for '%s'. Now 'guest' | Mode: %s", prev.Name, m.CurrentMode()))
	return prev
}

// AddUser creates an account in group (created if missing). An empty
// password becomes "password".
func (m *Manager) AddUser(name, group, password string) (User, error) {
	if _, exists := m.users[name]; exists {
		return User{}, ErrUserExists
	}
	g, ok := m.groups[group]
	if !ok {
		var err error
		if g, err = m.AddGroup(group); err != nil {
			return User{}, err
		}
	}
	if password == "" {
		password = "password"
	}
	salt := m.newSalt()
	u := User{Name: name, UID: m.nextUID(), GID: g.GID, Group: g.Name, Salt: salt, Hash: HashPassword(password, salt)}
	m.users[name] = u
	if err := m.save(); err != nil {
		delete(m.users, name)
		return User{}, fmt.Errorf("saving the account database: %w", err)
	}
	m.Log(fmt.Sprintf("New user: '%s' (UID: %d, group: '%s')", name, u.UID, g.Name))
	return u, nil
}

// AddGroup creates a group.
func (m *Manager) AddGroup(name string) (Group, error) {
	if _, exists := m.groups[name]; exists {
		return Group{}, ErrGroupExists
	}
	g := Group{Name: name, GID: m.nextGID()}
	m.groups[name] = g
	if err := m.save(); err != nil {
		delete(m.groups, name)
		return Group{}, fmt.Errorf("saving the account database: %w", err)
	}
	m.Log(fmt.Sprintf("New group: '%s' (GID: %d)", name, g.GID))
	return g, nil
}

// LookupUser returns the account called name.
func (m *Manager) LookupUser(name string) (User, error) {
	u, ok := m.users[name]
	if !ok {
		return User{}, fmt.Errorf("%w: %s", ErrUserNotFound, name)
	}
	return u, nil
}

// LookupGroup returns the group called name.
func (m *Manager) LookupGroup(name string) (Group, error) {
	g, ok := m.groups[name]
	if !ok {
		return Group{}, fmt.Errorf("%w: %s", ErrGroupNotFound, name)
	}
	return g, nil
}

// UserName returns the name of uid, or the number when no account has it.
func (m *Manager) UserName(uid uint16) string { return m.userName(uid) }

// GroupName returns the name of gid, or the number when no group has it.
func (m *Manager) GroupName(gid uint16) string { return m.groupName(gid) }

// Users returns every account, by UID.
func (m *Manager) Users() []User {
	out := make([]User, 0, len(m.users))
	for _, u := range m.users {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UID < out[j].UID })
	return out
}

// Groups returns every group, by GID.
func (m *Manager) Groups() []Group {
	out := make([]Group, 0, len(m.groups))
	for _, g := range m.groups {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].GID < out[j].GID })
	return out
}

func (m *Manager) nextUID() uint16 {
	next := uint16(1000)
	for _, u := range m.users {
		if u.UID >= next {
			next = u.UID + 1
		}
	}
	return next
}

func (m *Manager) nextGID() uint16 {
	next := uint16(1000)
	for _, g := range m.groups {
		if g.GID >= next {
			next = g.GID + 1
		}
	}
	return next
}
