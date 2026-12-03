// Package demo embeds the built-in scenarios, one per mechanism (the
// course specification's examples among them), named by what they show
// and grouped by block: file system, I/O and storage, security, memory and
// processes.
//
// Each block is a directory of scripts, run in the order of their numeric
// file-name prefix ("01-directory-tree.txt" is the scenario
// "directory-tree"). A script's "# preset: NAME" comment picks its
// configuration (stage1 when absent), and an optional "# flags: ..."
// comment refines it with command-line settings such as --device ssd.
package demo

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/Mariojamjam/practice-os/ui/script"
)

//go:embed scripts
var scripts embed.FS

// DefaultPreset is used by scripts without a "# preset:" comment.
const DefaultPreset = "stage1"

// Block is a group of scenarios about one subsystem.
type Block struct {
	// Key names the block on the command line, e.g. "fs".
	Key string
	// Title is the block's display name.
	Title string
}

// Blocks lists the blocks in presentation order.
var Blocks = []Block{
	{"fs", "File system"},
	{"io", "I/O and storage"},
	{"security", "Security"},
	{"memory", "Memory"},
	{"process", "Processes"},
}

// Demo is one embedded scenario.
type Demo struct {
	// Name is the script name without its order prefix, e.g.
	// "indexed-allocation".
	Name string
	// Block is the key of the block the scenario belongs to.
	Block string
	// Title is the first comment line, describing the scenario.
	Title string
	// Preset is the configuration the scenario runs with.
	Preset string
	// Flags are command-line settings applied on top of the preset.
	Flags []string
	// Source is the script text.
	Source string
}

// Commands returns the scenario's commands.
func (d Demo) Commands() []string { return script.Lines(d.Source) }

// Setup describes the scenario's configuration, e.g. "preset stage2" or
// "preset stage1 --device ssd".
func (d Demo) Setup() string {
	return strings.Join(append([]string{"preset", d.Preset}, d.Flags...), " ")
}

// All returns every scenario, block by block in presentation order.
func All() []Demo {
	var out []Demo
	for _, b := range Blocks {
		out = append(out, InBlock(b.Key)...)
	}
	return out
}

// InBlock returns the scenarios of block key, in presentation order.
func InBlock(key string) []Demo {
	dir := path.Join("scripts", key)
	entries, err := fs.ReadDir(scripts, dir)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []Demo
	for _, e := range entries {
		data, err := scripts.ReadFile(path.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, parse(key, e.Name(), string(data)))
	}
	return out
}

// Find returns the scenario with the given name.
func Find(name string) (Demo, error) {
	for _, d := range All() {
		if d.Name == name {
			return d, nil
		}
	}
	return Demo{}, fmt.Errorf("unknown demo %q (available: %s)", name, available())
}

// Select returns the scenarios an argument names: one scenario, every
// scenario of a block, or all of them.
func Select(arg string) ([]Demo, error) {
	if arg == "all" {
		return All(), nil
	}
	for _, b := range Blocks {
		if b.Key == arg {
			return InBlock(b.Key), nil
		}
	}
	for _, d := range All() {
		if d.Name == arg {
			return []Demo{d}, nil
		}
	}
	return nil, fmt.Errorf("unknown demo %q (available: %s)", arg, available())
}

func available() string {
	var names []string
	for _, b := range Blocks {
		names = append(names, b.Key)
	}
	for _, d := range All() {
		names = append(names, d.Name)
	}
	return strings.Join(names, ", ") + ", or all"
}

// parse reads a script named like "01-directory-tree.txt".
func parse(block, file, src string) Demo {
	name := strings.TrimSuffix(file, ".txt")
	if prefix, rest, ok := strings.Cut(name, "-"); ok && strings.Trim(prefix, "0123456789") == "" {
		name = rest
	}
	d := Demo{Name: name, Block: block, Source: src, Preset: script.Preset(src)}
	if d.Preset == "" {
		d.Preset = DefaultPreset
	}
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "# preset:") {
			continue
		}
		if flags, ok := strings.CutPrefix(line, "# flags:"); ok {
			d.Flags = strings.Fields(flags)
			continue
		}
		if title, ok := strings.CutPrefix(line, "#"); ok && d.Title == "" {
			d.Title = strings.TrimSpace(title)
		}
		if !strings.HasPrefix(line, "#") {
			break
		}
	}
	return d
}
