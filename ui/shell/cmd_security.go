package shell

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/pflag"

	"github.com/Mariojamjam/practice-os/core/fs"
	"github.com/Mariojamjam/practice-os/core/security"
)

// securityCommands are the security and access control commands (Stage 3).
var securityCommands = map[string]command{
	"login": {
		usage: "login --user USER --password PASS",
		flags: func(fl *pflag.FlagSet) {
			fl.String("user", "", "username to authenticate")
			fl.String("password", "", "user password")
		},
		args: [2]int{0, 1},
		run: func(s *Shell, fl *pflag.FlagSet, args []string) (Result, error) {
			user, _ := fl.GetString("user")
			if user == "" && len(args) == 1 {
				user = args[0]
			}
			if user == "" {
				return nil, errors.New("--user is required")
			}
			pwd, _ := fl.GetString("password")
			if pwd == "" {
				return nil, fmt.Errorf("%w: login --user %s --password PASSWORD", security.ErrPasswordRequired, user)
			}
			u, err := s.k.Security.Login(user, pwd)
			if err != nil {
				return nil, err
			}
			return LoginResult{
				User:  u.Name,
				Group: u.Group,
				Mode:  string(s.k.Security.CurrentMode()),
			}, nil
		},
	},
	"logout": {
		usage: "logout",
		run: func(s *Shell, _ *pflag.FlagSet, _ []string) (Result, error) {
			prev := s.k.Security.Logout()
			return MessageResult{
				Text: fmt.Sprintf("Session closed for '%s'. Now 'guest' | Mode: %s", prev.Name, s.k.Security.CurrentMode()),
			}, nil
		},
	},
	"whoami": {
		usage: "whoami",
		run: func(s *Shell, _ *pflag.FlagSet, _ []string) (Result, error) {
			u := s.k.Security.CurrentUser()
			return WhoamiResult{
				User:  u.Name,
				Group: u.Group,
				Mode:  string(s.k.Security.CurrentMode()),
			}, nil
		},
	},
	"useradd": {
		usage: "useradd USER [--group GROUP] [--password PASS]",
		flags: func(fl *pflag.FlagSet) {
			fl.String("group", "users", "primary group for the user")
			fl.String("password", "", "user password")
		},
		args: [2]int{1, 1},
		run: func(s *Shell, fl *pflag.FlagSet, args []string) (Result, error) {
			if err := s.k.Security.RequireKernelMode("useradd"); err != nil {
				return nil, err
			}
			group, _ := fl.GetString("group")
			pwd, _ := fl.GetString("password")
			u, err := s.k.Security.AddUser(args[0], group, pwd)
			if err != nil {
				return nil, err
			}
			return MessageResult{
				Text: fmt.Sprintf("User '%s' created (UID: %d, group: '%s').", u.Name, u.UID, u.Group),
			}, nil
		},
	},
	"groupadd": {
		usage: "groupadd GROUP",
		args:  [2]int{1, 1},
		run: func(s *Shell, _ *pflag.FlagSet, args []string) (Result, error) {
			if err := s.k.Security.RequireKernelMode("groupadd"); err != nil {
				return nil, err
			}
			g, err := s.k.Security.AddGroup(args[0])
			if err != nil {
				return nil, err
			}
			return MessageResult{
				Text: fmt.Sprintf("Group '%s' created (GID: %d).", g.Name, g.GID),
			}, nil
		},
	},
	"chmod": {
		usage: "chmod MODE PATH",
		args:  [2]int{2, 2},
		run: func(s *Shell, _ *pflag.FlagSet, args []string) (Result, error) {
			mode, err := fs.ParseMode(args[0])
			if err != nil {
				return nil, err
			}
			if err := s.k.FS.Chmod(args[1], mode); err != nil {
				return nil, err
			}
			s.k.Security.Log(fmt.Sprintf("Permissions of '%s' changed to %s (%s) by '%s'",
				args[1], mode, mode.Octal(), s.k.Security.CurrentUser().Name))
			return nil, nil
		},
	},
	"chown": {
		usage: "chown USER[:GROUP] PATH",
		args:  [2]int{2, 2},
		run: func(s *Shell, _ *pflag.FlagSet, args []string) (Result, error) {
			if err := s.k.Security.RequireKernelMode("chown"); err != nil {
				return nil, err
			}
			n, err := s.k.FS.Stat(args[1])
			if err != nil {
				return nil, err
			}
			userName, groupName, hasGroup := strings.Cut(args[0], ":")
			uid, gid := n.UID, n.GID
			if userName != "" {
				u, err := s.k.Security.LookupUser(userName)
				if err != nil {
					return nil, err
				}
				uid = u.UID
			}
			if hasGroup && groupName != "" {
				g, err := s.k.Security.LookupGroup(groupName)
				if err != nil {
					return nil, err
				}
				gid = g.GID
			}
			if err := s.k.FS.Chown(args[1], uid, gid); err != nil {
				return nil, err
			}
			s.k.Security.Log(fmt.Sprintf("Owner of '%s' changed to %s:%s", n.Path,
				s.k.Security.UserName(uid), s.k.Security.GroupName(gid)))
			return nil, nil
		},
	},
	"encrypt_file": {
		usage: "encrypt_file PATH --key KEY",
		flags: func(fl *pflag.FlagSet) {
			fl.String("key", "", "cryptographic secret key")
		},
		args: [2]int{1, 1},
		run: func(s *Shell, fl *pflag.FlagSet, args []string) (Result, error) {
			key, _ := fl.GetString("key")
			if key == "" {
				return nil, errors.New("--key is required")
			}
			n, err := s.k.FS.Stat(args[0])
			if err != nil {
				return nil, err
			}
			data, err := s.k.FS.Read(n.Path)
			if err != nil {
				return nil, err
			}
			cipher, err := security.EncryptData(data, key)
			if err != nil {
				return nil, err
			}
			if err := s.k.FS.ReplaceContent(n.Path, cipher, true); err != nil {
				return nil, err
			}
			preview := security.FormatCipherPreview(cipher)
			return EncryptResult{
				Path:      n.Path,
				CipherHex: preview,
			}, nil
		},
	},
	"decrypt_file": {
		usage: "decrypt_file PATH --key KEY",
		flags: func(fl *pflag.FlagSet) {
			fl.String("key", "", "cryptographic secret key")
		},
		args: [2]int{1, 1},
		run: func(s *Shell, fl *pflag.FlagSet, args []string) (Result, error) {
			key, _ := fl.GetString("key")
			if key == "" {
				return nil, errors.New("--key is required")
			}
			n, err := s.k.FS.Stat(args[0])
			if err != nil {
				return nil, err
			}
			cipher, err := s.k.FS.Read(n.Path)
			if err != nil {
				return nil, err
			}
			plain, err := security.DecryptData(cipher, key)
			if err != nil {
				return nil, err
			}
			if err := s.k.FS.ReplaceContent(n.Path, plain, false); err != nil {
				return nil, err
			}
			return DecryptResult{Path: n.Path}, nil
		},
	},
	"antivirus_scan": {
		usage: "antivirus_scan [PATH]",
		args:  [2]int{0, 1},
		run: func(s *Shell, _ *pflag.FlagSet, args []string) (Result, error) {
			target := "/"
			if len(args) == 1 {
				target = args[0]
			}
			report, err := s.k.Security.Scan(s.k.FS, s.k.Device, target)
			if err != nil {
				return nil, err
			}
			return ScanResult{
				FilesAnalyzed: report.FilesAnalyzed,
				Entries:       report.Entries,
			}, nil
		},
	},
	"corrupt_block": {
		usage: "corrupt_block BLOCK",
		args:  [2]int{1, 1},
		run: func(s *Shell, _ *pflag.FlagSet, args []string) (Result, error) {
			if err := s.k.Security.RequireKernelMode("corrupt_block"); err != nil {
				return nil, err
			}
			b, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid block number %q", args[0])
			}
			bs := s.k.FS.BlockSize()
			badData := make([]byte, bs)
			for i := range badData {
				badData[i] = 0xDE
			}
			if err := s.k.Security.CorruptBlock(s.k.Device, b, badData); err != nil {
				return nil, err
			}
			return MessageResult{
				Text: fmt.Sprintf("Physical block %d overwritten directly.", b),
			}, nil
		},
	},
	"corrupt_file": {
		usage: "corrupt_file PATH",
		args:  [2]int{1, 1},
		run: func(s *Shell, _ *pflag.FlagSet, args []string) (Result, error) {
			if err := s.k.Security.RequireKernelMode("corrupt_file"); err != nil {
				return nil, err
			}
			b, err := s.k.Security.CorruptFile(s.k.FS, s.k.Device, args[0])
			if err != nil {
				return nil, err
			}
			return MessageResult{
				Text: fmt.Sprintf("Physical block %d of '%s' modified directly (official hash not updated).", b, args[0]),
			}, nil
		},
	},
	"sec_status": {
		usage: "sec_status",
		run: func(s *Shell, _ *pflag.FlagSet, _ []string) (Result, error) {
			u := s.k.Security.CurrentUser()
			res := SecurityStatusResult{
				CurrentUser:   u.Name,
				CurrentGroup:  u.Group,
				Mode:          s.k.Security.CurrentMode(),
				Users:         s.k.Security.Users(),
				Groups:        s.k.Security.Groups(),
				TrackedBlocks: s.k.Security.BlockHashesCount(),
			}
			if res.Mode == security.ModeKernel {
				res.AuditLog = s.k.Security.AuditLog()
			}
			return res, nil
		},
	},
}
