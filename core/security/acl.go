package security

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

var (
	// ErrPermissionDenied is returned when an action is not authorized by the ACL.
	ErrPermissionDenied = errors.New("permission denied")
	// ErrNotOwner is returned when a non-owner attempts to chmod a file.
	ErrNotOwner = errors.New("only the file owner or root can change permissions")
)

// InitNodeAccess initializes the ACL entry for a newly created file or directory.
func (m *Manager) InitNodeAccess(p string, isDir bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	p = CleanPath(p)
	owner := m.currentUser.Username
	group := m.currentUser.Group

	var perm Perm = 0644
	if isDir {
		perm = 0755
	}

	// System path convention: /sistema default is root:admin 0750
	if strings.HasPrefix(p, "/sistema") {
		owner = "root"
		group = "admin"
		perm = 0750
	}

	m.acl[p] = AccessEntry{
		Owner:       owner,
		Group:       group,
		Permissions: perm,
	}
}

// RemoveNodeAccess deletes the ACL entry for a removed file or directory.
func (m *Manager) RemoveNodeAccess(p string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	p = CleanPath(p)
	delete(m.acl, p)
	delete(m.encryptedFiles, p)
}

// MoveNodeAccess updates the ACL entry path after a rename or move.
func (m *Manager) MoveNodeAccess(src, dst string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	src = CleanPath(src)
	dst = CleanPath(dst)
	if entry, ok := m.acl[src]; ok {
		delete(m.acl, src)
		m.acl[dst] = entry
	}
	if enc, ok := m.encryptedFiles[src]; ok {
		delete(m.encryptedFiles, src)
		m.encryptedFiles[dst] = enc
	}
}

// SetPermissions updates the permissions mode of a path.
func (m *Manager) SetPermissions(p string, perm Perm) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	p = CleanPath(p)
	entry, ok := m.acl[p]
	if !ok {
		entry = m.defaultEntryFor(p)
	}

	// Only root or the owner can change permissions
	if m.mode != ModeKernel && m.currentUser.Username != "root" && m.currentUser.Username != entry.Owner {
		return ErrNotOwner
	}

	entry.Permissions = perm
	m.acl[p] = entry
	m.logAuditLocked(fmt.Sprintf("Permissões de '%s' alteradas para %s (%s) por '%s'", p, perm.String(), perm.Octal(), m.currentUser.Username))
	return nil
}

// SetOwner updates the owner and optionally group of a path (root only).
func (m *Manager) SetOwner(p string, owner, group string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.mode != ModeKernel && m.currentUser.Username != "root" {
		return &PrivilegeError{Op: "chown", Mode: m.mode}
	}

	p = CleanPath(p)
	entry, ok := m.acl[p]
	if !ok {
		entry = m.defaultEntryFor(p)
	}

	if owner != "" {
		if _, exists := m.users[owner]; !exists {
			return ErrUserNotFound
		}
		entry.Owner = owner
	}
	if group != "" {
		if _, exists := m.groups[group]; !exists {
			return ErrGroupNotFound
		}
		entry.Group = group
	}

	m.acl[p] = entry
	m.logAuditLocked(fmt.Sprintf("Proprietário de '%s' alterado para %s:%s por '%s'", p, entry.Owner, entry.Group, m.currentUser.Username))
	return nil
}

// GetAccess returns the access entry for path p.
func (m *Manager) GetAccess(p string) (AccessEntry, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	p = CleanPath(p)
	entry, ok := m.acl[p]
	if !ok {
		return m.defaultEntryFor(p), false
	}
	return entry, true
}

func (m *Manager) defaultEntryFor(p string) AccessEntry {
	if p == "/" {
		return AccessEntry{Owner: "root", Group: "admin", Permissions: 0755}
	}
	if strings.HasPrefix(p, "/sistema") {
		return AccessEntry{Owner: "root", Group: "admin", Permissions: 0750}
	}
	// Inherit parent if known
	parent := path.Dir(p)
	if parentEntry, ok := m.acl[parent]; ok {
		return AccessEntry{Owner: parentEntry.Owner, Group: parentEntry.Group, Permissions: 0644}
	}
	return AccessEntry{Owner: "root", Group: "admin", Permissions: 0644}
}

// CheckAccess audits and enforces the ACL for a requested action on path p.
func (m *Manager) CheckAccess(p string, action Action) (*ACLCheckResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	p = CleanPath(p)
	entry, ok := m.acl[p]
	if !ok {
		entry = m.defaultEntryFor(p)
	}

	user := m.currentUser.Username
	userGroup := m.currentUser.Group
	permStr := fmt.Sprintf("%s (%s)", entry.Permissions.String(), entry.Permissions.Octal())
	actionDesc := fmt.Sprintf("%s por '%s' (Grupo: %s)", action, user, userGroup)

	res := &ACLCheckResult{
		Object:     p,
		Owner:      entry.Owner,
		Group:      entry.Group,
		PermStr:    permStr,
		Action:     actionDesc,
		ActionType: action,
		User:       user,
		UserGroup:  userGroup,
		Granted:    false,
	}

	// Superuser / Kernel Mode has full access
	if m.mode == ModeKernel || user == "root" {
		res.Granted = true
		return res, nil
	}

	perm := entry.Permissions
	var reqBit Perm
	switch action {
	case ActionRead:
		reqBit = 0400
	case ActionWrite:
		reqBit = 0200
	case ActionExecute:
		reqBit = 0100
	}

	// Check Owner, Group, or Others
	switch {
	case user == entry.Owner:
		res.Granted = (perm & reqBit) != 0
	case userGroup == entry.Group:
		res.Granted = (perm & (reqBit >> 3)) != 0
	default:
		res.Granted = (perm & (reqBit >> 6)) != 0
	}

	if !res.Granted {
		res.DenialNote = fmt.Sprintf("[NEGADO]: O usuário '%s' não possui permissão de %s no objeto '%s'.\nTentativa não autorizada registrada nos logs do sistema.",
			user, strings.ToLower(string(action)), p)
		m.logAuditLocked(fmt.Sprintf("Acesso negado: %s em '%s' pelo usuário '%s' (Grupo: %s)", action, p, user, userGroup))
		return res, &ACLError{Check: *res}
	}

	return res, nil
}
