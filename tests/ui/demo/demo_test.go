package demo_test

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Mariojamjam/practice-os/ui/cli"
	"github.com/Mariojamjam/practice-os/ui/demo"
)

var update = flag.Bool("update", false, "rewrite the golden files with the current output")

// TestGolden runs every embedded scenario through "practice-os demo NAME",
// so its preset and flags apply, and compares the transcript with
// testdata/NAME.golden. Regenerate with: go test ./tests/ui/demo -update
func TestGolden(t *testing.T) {
	demos := demo.All()
	if len(demos) == 0 {
		t.Fatal("no embedded scenarios")
	}
	for _, d := range demos {
		t.Run(d.Name, func(t *testing.T) {
			cmd := cli.NewRootCmd()
			var out strings.Builder
			cmd.SetArgs([]string{"demo", d.Name})
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			golden := filepath.Join("testdata", d.Name+".golden")
			if *update {
				if err := os.WriteFile(golden, []byte(out.String()), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			if out.String() != string(want) {
				t.Errorf("output differs from %s\n--- got ---\n%s\n--- want ---\n%s", golden, out.String(), want)
			}
		})
	}
}

func TestFind(t *testing.T) {
	tests := []struct {
		name, block, preset, title string
		flags                      []string
	}{
		{"directory-tree", "fs", "stage1", "Directory tree", nil},
		{"block-size", "fs", "stage1", "Block size", []string{"--block-size", "512B", "--blocks", "128"}},
		{"raid5-recovery", "io", "stage2", "RAID 5", nil},
		{"raid4-dedicated-parity", "io", "stage2", "RAID 4", []string{"--raid-level", "4"}},
		{"ssd-wear-leveling", "io", "stage1", "SSD", []string{"--device", "ssd"}},
		{"auth-and-acl", "security", "stage3", "Authentication", nil},
		{"reserved-compaction", "memory", "stage4", "Reserved contiguous", nil},
		{"deadlock", "process", "stage5", "Deadlock", nil},
	}
	for _, tt := range tests {
		d, err := demo.Find(tt.name)
		if err != nil {
			t.Errorf("Find(%s): %v", tt.name, err)
			continue
		}
		if d.Block != tt.block || d.Preset != tt.preset || !strings.Contains(d.Title, tt.title) ||
			!slices.Equal(d.Flags, tt.flags) || len(d.Commands()) == 0 {
			t.Errorf("Find(%s) = %+v", tt.name, d)
		}
	}
	if d, _ := demo.Find("ssd-wear-leveling"); d.Setup() != "preset stage1 --device ssd" {
		t.Errorf("Setup() = %q", d.Setup())
	}
	if _, err := demo.Find("2.2"); err == nil {
		t.Error("numbers are not demo names")
	}
	if _, err := demo.Find("nope"); err == nil || !strings.Contains(err.Error(), "directory-tree") {
		t.Errorf("unknown demo: %v", err)
	}
}

func TestSelect(t *testing.T) {
	fs, err := demo.Select("fs")
	if err != nil || len(fs) == 0 || fs[0].Name != "directory-tree" {
		t.Fatalf("Select(fs) = %v, %v", fs, err)
	}
	for _, d := range fs {
		if d.Block != "fs" {
			t.Errorf("Select(fs) returned %s from block %s", d.Name, d.Block)
		}
	}
	all, err := demo.Select("all")
	if err != nil || len(all) != len(demo.All()) {
		t.Fatalf("Select(all) = %d demos, %v", len(all), err)
	}
	// All runs block by block, in the order of demo.Blocks, and names are
	// unique so each one can be selected on its own.
	var order []string
	seen := map[string]bool{}
	for _, d := range all {
		if seen[d.Name] {
			t.Errorf("duplicate demo name %s", d.Name)
		}
		seen[d.Name] = true
		if len(order) == 0 || order[len(order)-1] != d.Block {
			order = append(order, d.Block)
		}
	}
	var want []string
	for _, b := range demo.Blocks {
		want = append(want, b.Key)
	}
	if !slices.Equal(order, want) {
		t.Errorf("block order = %v, want %v", order, want)
	}
	one, err := demo.Select("raid5-recovery")
	if err != nil || len(one) != 1 || one[0].Name != "raid5-recovery" {
		t.Errorf("Select(raid5-recovery) = %v, %v", one, err)
	}
	if _, err := demo.Select("nope"); err == nil || !strings.Contains(err.Error(), "security") {
		t.Errorf("unknown selection: %v", err)
	}
}
