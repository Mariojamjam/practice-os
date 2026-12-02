package tui

import (
	"strings"

	"github.com/Mariojamjam/practice-os/ui/render"
	"github.com/Mariojamjam/practice-os/ui/shell"
)

// The Security, Memory and Processes tabs show the same reports as
// sec_status, memory_status and ps / mutex_status, kept up to date after
// every command. They only read state, so drawing them changes nothing.

func (a *App) securityView(w int) string {
	return a.report(w, shell.SecurityStatus(a.k))
}

func (a *App) memoryView(w int) string {
	return a.report(w, shell.MemoryStatus(a.k))
}

func (a *App) processView(w int) string {
	return a.report(w, shell.ProcessList(a.k), shell.MutexStatusResult{Mutexes: a.k.Process.Mutexes()})
}

func (a *App) report(w int, results ...shell.Result) string {
	var parts []string
	for _, r := range results {
		parts = append(parts, strings.TrimRight(render.Result(r, render.Options{ASCII: a.opts.ASCII}), "\n"))
	}
	return clip(strings.Join(parts, "\n\n"), w)
}
