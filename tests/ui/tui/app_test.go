package tui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/kernel"
	"github.com/Mariojamjam/practice-os/ui/tui"
)

func newApp(t *testing.T, edit func(*config.Config)) (*tui.App, *kernel.Kernel) {
	t.Helper()
	cfg := config.Default()
	edit(&cfg)
	k, err := kernel.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return tui.New(k, tui.Options{}), k
}

func key(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

func typeText(a *tui.App, s string) {
	for _, r := range s {
		a.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func logHas(a *tui.App, want string) bool {
	return strings.Contains(strings.Join(a.Log(), "\n"), want)
}

func TestCommandsRunThroughTheShell(t *testing.T) {
	a, k := newApp(t, func(*config.Config) {})
	typeText(a, "mkdir /docs")
	a.Update(key(tea.KeyEnter))
	if a.Input() != "" {
		t.Errorf("input not cleared: %q", a.Input())
	}
	if _, err := k.FS.Stat("/docs"); err != nil {
		t.Fatalf("mkdir did not run: %v", err)
	}
	a.Exec("create /docs/a.txt --size 10KB")
	a.Exec("tree")
	a.Exec("rm /nope")
	for _, want := range []string{"> mkdir /docs", "> tree", "a.txt (10 KB) [FILE]", "error: /nope: no such file or directory"} {
		if !logHas(a, want) {
			t.Errorf("log is missing %q", want)
		}
	}
	if !logHas(a, "2048 bytes are internal fragmentation") {
		t.Error("no explanation after create")
	}
	a.Exec("   ")
	if logHas(a, "> \n") {
		t.Error("blank lines must not be logged")
	}
}

func TestTabs(t *testing.T) {
	a, _ := newApp(t, func(*config.Config) {})
	if got := strings.Join(a.Tabs(), ","); got != "FS,I/O,RAID/SSD,Security,Memory,Processes" || a.Tab() != tui.TabFS {
		t.Fatalf("tabs %s, active %s", got, a.Tab())
	}
	a.Update(key(tea.KeyTab))
	if a.Tab() != tui.TabIO {
		t.Errorf("after tab: %s", a.Tab())
	}
	for range len(a.Tabs()) - 1 {
		a.Update(key(tea.KeyTab))
	}
	if a.Tab() != tui.TabFS {
		t.Errorf("tab must wrap around: %s", a.Tab())
	}
	a.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if a.Tab() != tui.TabProcesses {
		t.Errorf("after shift+tab: %s", a.Tab())
	}
}

func TestHistory(t *testing.T) {
	a, _ := newApp(t, func(*config.Config) {})
	a.Exec("pwd")
	a.Exec("ls /")
	a.Update(key(tea.KeyUp))
	if a.Input() != "ls /" {
		t.Errorf("up: %q", a.Input())
	}
	a.Update(key(tea.KeyUp))
	a.Update(key(tea.KeyUp)) // stays on the oldest entry
	if a.Input() != "pwd" {
		t.Errorf("up twice: %q", a.Input())
	}
	a.Update(key(tea.KeyDown))
	a.Update(key(tea.KeyDown))
	if a.Input() != "" {
		t.Errorf("down past the newest entry: %q", a.Input())
	}
}

// Drawing the tabs reads the file system; it must not queue simulated I/O.
func TestRefreshLeavesNoIO(t *testing.T) {
	for _, device := range config.Devices {
		t.Run(device, func(t *testing.T) {
			a, k := newApp(t, func(c *config.Config) { c.IO.Device = device })
			a.Exec("io_defer on")
			a.Exec("create /f --size 4KB")
			before := pending(k)
			if before == 0 {
				t.Fatal("create queued nothing")
			}
			a.Exec("pwd")
			a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
			_ = a.View()
			if after := pending(k); after != before {
				t.Errorf("pending requests %d -> %d", before, after)
			}
		})
	}
}

func pending(k *kernel.Kernel) int {
	n := 0
	for _, f := range k.Pending() {
		n += len(f.Requests)
	}
	return n
}

func TestRAIDFailureIsLogged(t *testing.T) {
	a, _ := newApp(t, func(c *config.Config) { c.IO.Device = config.DeviceRAID })
	a.Exec("create /f --size 8KB")
	a.Exec("fail_disk 2")
	a.Exec("read_file /f")
	if !logHas(a, "rebuilt by XOR") {
		t.Error("degraded read not reported")
	}
	a.Exec("rebuild")
	if !logHas(a, "Disk 2 replaced") {
		t.Error("rebuild not reported")
	}
}

// The log scrolls with the mouse wheel and shift+arrows, for keyboards
// without page keys.
func TestScrollLog(t *testing.T) {
	const welcome = "Welcome to practice-os"
	visible := func(a *tui.App) bool { return strings.Contains(a.View().Content, welcome) }
	scroll := func(name string, up, down tea.Msg) {
		t.Run(name, func(t *testing.T) {
			a, _ := newApp(t, func(*config.Config) {})
			a.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
			for range 20 {
				a.Exec("pwd")
			}
			if visible(a) {
				t.Fatal("welcome line still visible: the log is not long enough")
			}
			for range 100 {
				a.Update(up)
			}
			if !visible(a) {
				t.Error("scrolling up did not reach the top of the log")
			}
			for range 100 {
				a.Update(down)
			}
			if visible(a) {
				t.Error("scrolling down did not leave the top of the log")
			}
		})
	}
	scroll("wheel", tea.MouseWheelMsg{Button: tea.MouseWheelUp}, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	scroll("shift+arrows", tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift}, tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift})

	a, _ := newApp(t, func(*config.Config) {})
	if a.View().MouseMode != tea.MouseModeCellMotion {
		t.Error("mouse events are not enabled")
	}
}

func TestQuit(t *testing.T) {
	a, _ := newApp(t, func(*config.Config) {})
	_, cmd := a.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("ctrl+c returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("ctrl+c does not quit")
	}
}

func TestViewInEveryTab(t *testing.T) {
	for _, preset := range config.Presets() {
		cfg, err := config.Load(config.Options{Dir: t.TempDir(), Overrides: config.Overrides{Preset: &preset}})
		if err != nil {
			t.Fatal(err)
		}
		k, err := kernel.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		a := tui.New(k, tui.Options{ASCII: true})
		a.Exec("create /f --size 10KB")
		for range a.Tabs() {
			if a.View().Content == "" {
				t.Errorf("%s: empty view on tab %s", preset, a.Tab())
			}
			a.Update(key(tea.KeyTab))
		}
	}
}

func TestASCIIViewIsPureASCII(t *testing.T) {
	cfg := config.Default()
	cfg.IO.Device = config.DeviceRAID
	k, err := kernel.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a := tui.New(k, tui.Options{ASCII: true, Animation: "off"})
	a.Exec("create /f --size 8KB")
	a.Exec("fail_disk 2")
	a.Exec("sched --queue 9,2,14")
	for range a.Tabs() {
		for _, r := range ansiStrip(a.View().Content) {
			if r > 127 {
				t.Fatalf("tab %s draws non-ASCII %q", a.Tab(), r)
			}
		}
		a.Update(key(tea.KeyTab))
	}
}

// ansiStrip removes terminal escape sequences.
func ansiStrip(s string) string {
	var b strings.Builder
	esc := false
	for _, r := range s {
		switch {
		case r == 0x1b:
			esc = true
		case esc && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'):
			esc = false
		case !esc:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestStateTabs(t *testing.T) {
	a, _ := newApp(t, func(*config.Config) {})
	for _, line := range []string{
		`create_process --name Editor --size 8KB --type normal`,
		`mutex_lock --process Editor --thread T1 --mutex m`,
	} {
		typeText(a, line)
		a.Update(key(tea.KeyEnter))
	}
	want := map[string]string{
		tui.TabSecurity:  "Active user: 'root'",
		tui.TabMemory:    "Editor",
		tui.TabProcesses: "m : [LOCKED by T1",
	}
	for range a.Tabs() {
		a.Update(key(tea.KeyTab))
		if w, ok := want[a.Tab()]; ok && !strings.Contains(ansiStrip(a.View().Content), w) {
			t.Errorf("%s tab lacks %q:\n%s", a.Tab(), w, ansiStrip(a.View().Content))
		}
	}
}
