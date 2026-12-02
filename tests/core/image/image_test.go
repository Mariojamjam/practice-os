package image_test

import (
	"bytes"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/fs"
	"github.com/Mariojamjam/practice-os/core/fs/diag"
	"github.com/Mariojamjam/practice-os/core/image"
	"github.com/Mariojamjam/practice-os/core/kernel"
	"github.com/Mariojamjam/practice-os/core/memory"
	"github.com/Mariojamjam/practice-os/core/process"
	"github.com/Mariojamjam/practice-os/core/security"
	"github.com/Mariojamjam/practice-os/core/storage/hdd"
)

func build(t *testing.T, edit func(*config.Config)) *kernel.Kernel {
	t.Helper()
	cfg := config.Default()
	edit(&cfg)
	k, err := kernel.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f := k.FS
	for _, step := range []error{
		f.Mkdir("/docs"),
		f.Create("/docs/a.txt", []byte("hello")),
		f.Create("/big", bytes.Repeat([]byte("x"), 9000)),
		f.Chdir("/docs"),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	k.Flush()
	return k
}

func roundTrip(t *testing.T, k *kernel.Kernel) *kernel.Kernel {
	t.Helper()
	var buf bytes.Buffer
	if err := image.Save(k, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"version": 2`) {
		t.Error("image has no version")
	}
	got, err := image.Load(&buf)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func report(t *testing.T, k *kernel.Kernel) diag.Report {
	t.Helper()
	var r diag.Report
	if err := k.Inspect(func() (err error) { r, err = diag.Analyze(k.FS); return err }); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRoundTrip(t *testing.T) {
	cases := map[string]func(*config.Config){
		"hdd":   func(c *config.Config) { c.IO.Head, c.Disk.Tracks = 3, 40 },
		"ssd":   func(c *config.Config) { c.IO.Device = config.DeviceSSD },
		"raid5": func(c *config.Config) { c.IO.Device = config.DeviceRAID },
		"raid1-ssds": func(c *config.Config) {
			c.IO.Device, c.RAID.Level, c.RAID.Member = config.DeviceRAID, 1, config.DeviceSSD
		},
		"linked":     func(c *config.Config) { c.FS.Alloc = config.AllocLinked },
		"contiguous": func(c *config.Config) { c.FS.Alloc = config.AllocContiguous },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			k := build(t, edit)
			k.Defer, k.Trace = true, true
			if _, err := k.FS.Read("/big"); err != nil { // leaves requests queued
				t.Fatal(err)
			}
			got := roundTrip(t, k)
			// Compare the queues before reading anything from the loaded copy.
			if !reflect.DeepEqual(got.Pending(), k.Pending()) {
				t.Error("queued requests differ after loading")
			}

			if got.FS.Getwd() != "/docs" || !got.Defer || !got.Trace || got.Config != k.Config {
				t.Errorf("cwd %q defer %v trace %v", got.FS.Getwd(), got.Defer, got.Trace)
			}
			if data, err := got.FS.Read("a.txt"); err != nil || string(data) != "hello" {
				t.Errorf("a.txt = %q, %v", data, err)
			}
			if !reflect.DeepEqual(report(t, got), report(t, k)) {
				t.Error("disk map differs after loading")
			}
			for i, s := range k.SSDs() {
				if !reflect.DeepEqual(got.SSDs()[i].Wear(), s.Wear()) {
					t.Errorf("SSD %d wear differs", i)
				}
			}
			if h, ok := k.Device.(*hdd.HDD); ok && got.Device.(*hdd.HDD).Head() != h.Head() {
				t.Error("head position differs")
			}
		})
	}
}

func TestFailedDiskSurvives(t *testing.T) {
	k := build(t, func(c *config.Config) { c.IO.Device = config.DeviceRAID })
	r, _ := k.RAID()
	if err := r.Fail(1); err != nil {
		t.Fatal(err)
	}
	got := roundTrip(t, k)
	gr, _ := got.RAID()
	if !gr.Failed(1) {
		t.Fatal("failed disk restored as healthy")
	}
	if data, err := got.FS.Read("/docs/a.txt"); err != nil || string(data) != "hello" {
		t.Errorf("degraded read after loading: %q, %v", data, err)
	}
	if _, err := gr.Rebuild(); err != nil {
		t.Error(err)
	}
}

func TestFiles(t *testing.T) {
	k := build(t, func(*config.Config) {})
	path := filepath.Join(t.TempDir(), "disk.img")
	if err := image.SaveFile(k, path); err != nil {
		t.Fatal(err)
	}
	got, err := image.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := got.FS.Stat("/big"); err != nil {
		t.Error(err)
	}
	if _, err := image.LoadFile(filepath.Join(t.TempDir(), "missing.img")); err == nil {
		t.Error("missing file: want error")
	}
}

func TestInvalidImages(t *testing.T) {
	for name, doc := range map[string]string{
		"not json":       "hello",
		"wrong version":  `{"version": 99}`,
		"bad config":     `{"version": 2, "config": {"disk": {"block_size": 3}}}`,
		"device missing": `{"version": 2, "config": ` + defaultConfigJSON(t) + `, "device": {"kind": "ssd"}}`,
	} {
		if _, err := image.Load(strings.NewReader(doc)); !errors.Is(err, image.ErrInvalid) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func defaultConfigJSON(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := image.Save(build(t, func(*config.Config) {}), &buf); err != nil {
		t.Fatal(err)
	}
	s := buf.String()
	start := strings.Index(s, `"config": `) + len(`"config": `)
	end := strings.Index(s, `,
 "defer"`)
	return s[start:end]
}

func TestSecurityRoundTrip(t *testing.T) {
	k := build(t, func(*config.Config) {})
	if err := k.FS.Chmod("/docs/a.txt", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := k.FS.ReplaceContent("/docs/a.txt", []byte("sealed"), true); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Security.AddUser("alice", "devs", "pwd123"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Security.Login("alice", "pwd123"); err != nil {
		t.Fatal(err)
	}

	got := roundTrip(t, k)
	if got.Security.CurrentUser().Name != "alice" || got.Security.CurrentMode() != security.ModeUser {
		t.Errorf("session = %s (%s)", got.Security.CurrentUser().Name, got.Security.CurrentMode())
	}
	if got.FS.Cred().UID != got.Security.CurrentUser().UID {
		t.Errorf("file system runs as UID %d", got.FS.Cred().UID)
	}
	var n fs.Node
	err := got.Inspect(func() error {
		var err error
		n, err = got.FS.Stat("/docs/a.txt")
		return err
	})
	if err != nil || n.Mode != 0o700 || !n.Encrypted {
		t.Errorf("Stat = %+v, %v", n, err)
	}
	// The account came back from /etc on the saved disk, password included.
	got.Security.Logout()
	if _, err := got.Security.Login("alice", "pwd123"); err != nil {
		t.Errorf("login after load: %v", err)
	}
}

func TestMemoryRoundTrip(t *testing.T) {
	k := build(t, func(c *config.Config) {
		c.Memory.DynamicSize = config.Size(8 * config.KB)
	})
	if _, err := k.Memory.CreateProcess("Kernel_Drv", memory.TypeCritical, 512*config.KB); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Memory.CreateProcess("Browser", memory.TypeNormal, 10*config.KB); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Memory.ExecuteStep("Browser", "LOAD_DATA page 1", nil); err != nil {
		t.Fatal(err)
	}

	got := roundTrip(t, k)
	tr, err := got.Memory.TranslateAddress("Browser", 1, 0)
	if err != nil || !tr.Hit || tr.Frame != 0 {
		t.Fatalf("expected Browser page 1 hit on frame 0 after roundtrip, got %+v, %v", tr, err)
	}
	if _, ok := got.Memory.Process("Kernel_Drv"); !ok {
		t.Error("expected Kernel_Drv process to survive roundtrip")
	}
}

func TestProcessRoundTrip(t *testing.T) {
	k := build(t, func(*config.Config) {})
	sc, err := process.ParseSyscall("read_disk at 3ms (duration: 4ms)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Process.Create(process.CreateOptions{Name: "App_Web", BurstMs: 8, Priority: 1, Syscall: sc}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Process.LockMutex("App_Web", "T1", "Buffer_Video"); err != nil {
		t.Fatal(err)
	}

	got := roundTrip(t, k)
	pcb, ok := got.Process.Process("App_Web")
	if !ok || pcb.Priority != 1 || pcb.Syscall.DurationMs != 4 {
		t.Fatalf("unexpected App_Web after roundtrip: %+v, %v", pcb, ok)
	}
	mxs := got.Process.Mutexes()
	if len(mxs) != 1 || !mxs[0].Locked || mxs[0].OwnerTID != "T1" {
		t.Fatalf("unexpected mutexes after roundtrip: %+v", mxs)
	}
}
