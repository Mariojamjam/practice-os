package security

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Mariojamjam/practice-os/core/fs"
)

// The account database lives in the file system, as in Unix: /etc/passwd
// ("name:uid:gid") and /etc/group ("name:gid") are readable by everyone,
// /etc/shadow ("name:salt:hash") only by root. The files are written when
// an account or group is first added; until then the only account is the
// built-in root.
const (
	etcDir     = "/etc"
	passwdPath = "/etc/passwd"
	groupPath  = "/etc/group"
	shadowPath = "/etc/shadow"
)

// save writes the account database to the mounted file system.
func (m *Manager) save() error {
	if m.fs == nil {
		return nil
	}
	var passwd, group, shadow strings.Builder
	for _, u := range m.Users() {
		fmt.Fprintf(&passwd, "%s:%d:%d\n", u.Name, u.UID, u.GID)
		fmt.Fprintf(&shadow, "%s:%s:%s\n", u.Name, u.Salt, u.Hash)
	}
	for _, g := range m.Groups() {
		fmt.Fprintf(&group, "%s:%d\n", g.Name, g.GID)
	}
	return m.fs.AsRoot(func() error {
		if _, err := m.fs.Stat(etcDir); errors.Is(err, fs.ErrNotFound) {
			if err := m.fs.Mkdir(etcDir); err != nil {
				return err
			}
		}
		for _, file := range []struct {
			path string
			data string
			mode fs.Mode
		}{
			{passwdPath, passwd.String(), fs.DefaultFileMode},
			{groupPath, group.String(), fs.DefaultFileMode},
			{shadowPath, shadow.String(), 0o600},
		} {
			if err := writeFile(m.fs, file.path, []byte(file.data)); err != nil {
				return err
			}
			if err := m.fs.Chmod(file.path, file.mode); err != nil {
				return err
			}
		}
		return nil
	})
}

func writeFile(f *fs.FS, p string, data []byte) error {
	err := f.Overwrite(p, data)
	if errors.Is(err, fs.ErrNotFound) {
		return f.Create(p, data)
	}
	return err
}

// Load reads the account database from the mounted file system. A file
// system without /etc/passwd keeps the built-in accounts.
func (m *Manager) Load() error {
	if m.fs == nil {
		return nil
	}
	return m.fs.AsRoot(func() error {
		passwd, err := m.fs.Read(passwdPath)
		if errors.Is(err, fs.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		group, err := m.fs.Read(groupPath)
		if err != nil {
			return err
		}
		shadow, err := m.fs.Read(shadowPath)
		if err != nil {
			return err
		}
		groups := map[string]Group{}
		byGID := map[uint16]string{}
		for _, f := range records(group, 2) {
			gid, err := parseID(f[1])
			if err != nil {
				return fmt.Errorf("%s: %w", groupPath, err)
			}
			groups[f[0]] = Group{Name: f[0], GID: gid}
			byGID[gid] = f[0]
		}
		secrets := map[string][2]string{}
		for _, f := range records(shadow, 3) {
			secrets[f[0]] = [2]string{f[1], f[2]}
		}
		users := map[string]User{}
		for _, f := range records(passwd, 3) {
			uid, err := parseID(f[1])
			if err != nil {
				return fmt.Errorf("%s: %w", passwdPath, err)
			}
			gid, err := parseID(f[2])
			if err != nil {
				return fmt.Errorf("%s: %w", passwdPath, err)
			}
			s := secrets[f[0]]
			users[f[0]] = User{Name: f[0], UID: uid, GID: gid, Group: byGID[gid], Salt: s[0], Hash: s[1]}
		}
		m.users, m.groups = users, groups
		if u, ok := users[m.session.Name]; ok {
			m.session = u
		}
		return nil
	})
}

// records splits data into lines of exactly n colon-separated fields,
// skipping malformed lines.
func records(data []byte, n int) [][]string {
	var out [][]string
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Split(line, ":"); len(f) == n && f[0] != "" {
			out = append(out, f)
		}
	}
	return out
}

func parseID(s string) (uint16, error) {
	v, err := strconv.ParseUint(s, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("invalid id %q", s)
	}
	return uint16(v), nil
}
