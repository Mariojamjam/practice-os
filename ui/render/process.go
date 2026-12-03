package render

import (
	"fmt"
	"strings"

	"github.com/Mariojamjam/practice-os/core/memory"
	"github.com/Mariojamjam/practice-os/core/process"
	"github.com/Mariojamjam/practice-os/ui/shell"
)

func priorityLabel(p int) string {
	switch {
	case p <= 1:
		return "high"
	case p == 2:
		return "low"
	default:
		return "very low"
	}
}

func processCreateResult(b *strings.Builder, r shell.ProcessCreateResult) {
	p := r.PCB
	fmt.Fprintf(b, "[PROCESS CREATED] PID: %d | Name: %s | Priority: %d (%s)\n",
		p.PID, p.Name, p.Priority, priorityLabel(p.Priority))
	if p.Type == memory.TypeCritical && r.MemoryResult.ReservedSeg != nil {
		seg := r.MemoryResult.ReservedSeg
		fmt.Fprintf(b, "Memory        : contiguous reserved area [%s to %s] (%s)\n",
			formatMB(seg.Start), formatMB(seg.Start+seg.Size), formatKB(seg.Size))
	} else {
		fmt.Fprintf(b, "Memory        : paged virtual memory (page table created: %d pages)\n",
			len(r.MemoryResult.Process.Pages))
	}
	switch p.Syscall.Mode {
	case process.SyscallScheduled:
		fmt.Fprintf(b, "Syscall/I/O   : %s scheduled at t=%dms of CPU time (blocks for %dms)\n",
			p.Syscall.Name, p.Syscall.TriggerAtMs, p.Syscall.DurationMs)
	case process.SyscallRandom:
		fmt.Fprintf(b, "Syscall/I/O   : random event enabled (fires at t=%dms of CPU time, blocks for %dms)\n",
			p.Syscall.TriggerAtMs, p.Syscall.DurationMs)
	default:
		b.WriteString("Syscall/I/O   : none\n")
	}
	fmt.Fprintf(b, "CPU burst     : %dms | Arrival: %dms\n", p.BurstMs, p.ArrivalMs)
	fmt.Fprintf(b, "Initial state : %s\n", p.State)
}

func simulationResult(b *strings.Builder, r shell.SimulationResult) {
	for i, s := range r.Steps {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(b, "--- STEP %d (t=%dms) | Running PID %d ---\n", s.StepNum, s.TimeMs, s.PID)
		if s.MemStep == nil {
			fmt.Fprintf(b, "CPU runs an instruction in contiguous reserved memory (%s).\n", s.ProcessName)
			continue
		}
		ms := s.MemStep
		if ms.Hit {
			fmt.Fprintf(b, "CPU accesses logical page %02d -> [RAM: frame %02d - HIT] | %s history: page %02d updated (t=%dms)\n",
				s.LogicalPage, ms.Frame, strings.ToUpper(string(r.Algorithm)), s.LogicalPage, s.TimeMs)
		} else {
			fmt.Fprintf(b, "CPU accesses logical page %02d -> [PAGE FAULT!]\n", s.LogicalPage)
			if ms.Replaced && ms.Victim != nil {
				where := "dropped (clean)"
				if ms.Victim.WrittenToSwap {
					where = "written to swap (dirty)"
				}
				fmt.Fprintf(b, "%s replacement: logical page %02d of PID %d (unused for the last %d accesses) %s.\n",
					strings.ToUpper(string(r.Algorithm)), ms.Victim.LogicalPage, ms.Victim.PID, ms.Victim.IdleAccesses, where)
			}
			fmt.Fprintf(b, "Logical page %02d loaded into frame %02d.\n", s.LogicalPage, ms.Frame)
		}
	}

	if len(r.RAMFrames) > 0 {
		b.WriteString("\n[DYNAMIC RAM SUMMARY]\n")
		b.WriteString("+------------------+---------------+-------------------+---------------------+\n")
		b.WriteString("| RAM frame (F)    | Process/page  | Access            | Last access (LRU)   |\n")
		b.WriteString("+------------------+---------------+-------------------+---------------------+\n")
		for _, f := range r.RAMFrames {
			frameCol := fmt.Sprintf("Frame %02d", f.Frame)
			procCol := fmt.Sprintf("PID %d / P%d", f.PID, f.LogicalPage)
			timeCol := fmt.Sprintf("t = %d ms", f.LastAccessMs)
			fmt.Fprintf(b, "| %-16s | %-13s | %-17s | %-19s |\n", frameCol, procCol, f.AccessState, timeCol)
		}
		b.WriteString("+------------------+---------------+-------------------+---------------------+\n")
	}

	if r.Syscall != nil {
		sc := r.Syscall
		fmt.Fprintf(b, "\n--- EXECUTION CONTINUES (t=%dms) ---\n", sc.TriggerMs)
		fmt.Fprintf(b, "[SYSCALL]: PID %d reached its '%s' call at t=%dms!\n",
			sc.PID, sc.SyscallName, sc.TriggerMs)
		fmt.Fprintf(b, "- State change: RUNNING -> BLOCKED (%s).\n", sc.Reason)
		if sc.IODetail != "" {
			fmt.Fprintf(b, "- Request sent to the storage device: %s.\n", sc.IODetail)
		}
		fmt.Fprintf(b, "- Blocked for %dms (unblocks at t=%dms).\n",
			sc.DurationMs, sc.UnblockAtMs)
		b.WriteString("- CPU released -> the scheduler picks the next process from the ready queue.\n")
	} else if r.Completed {
		fmt.Fprintf(b, "\n[PROCESS FINISHED]: PID %d (%s) used up its CPU burst -> state: TERMINATED.\n",
			r.PID, r.ProcessName)
	}
}

func mutexResult(b *strings.Builder, r shell.MutexResult) {
	fmt.Fprintf(b, "[THREAD CONCURRENCY IN PID %d]\n", r.PID)
	if r.Action == "unlock" {
		fmt.Fprintf(b, "[t=%dms] Thread %s (PID %d) leaves critical section ('%s').\n",
			r.TimeMs, r.TID, r.PID, r.MutexName)
		if r.WokenTID != "" {
			fmt.Fprintf(b, "        Mutex handed over -> thread %s (PID %d): BLOCKED -> READY (now owns the mutex).\n",
				r.WokenTID, r.WokenPID)
			if r.WokenProcReady {
				fmt.Fprintf(b, "        Process %s (PID %d) has a runnable thread again: BLOCKED -> READY.\n",
					r.WokenProc, r.WokenPID)
			}
		} else {
			b.WriteString("        Mutex [FREE].\n")
		}
		return
	}

	fmt.Fprintf(b, "[t=%dms] Thread %s (PID %d) tries to enter critical section ('%s').\n",
		r.TimeMs, r.TID, r.PID, r.MutexName)
	if r.Acquired {
		fmt.Fprintf(b, "        Mutex [FREE] -> %s acquires the mutex [LOCKED].\n", r.TID)
	} else {
		fmt.Fprintf(b, "        Mutex [LOCKED by %s]!\n", r.HeldByTID)
		fmt.Fprintf(b, "        - State change of %s: RUNNING -> BLOCKED (waiting for mutex).\n", r.TID)
		if r.ProcessBlocked {
			fmt.Fprintf(b, "        - Every thread of %s (PID %d) is waiting: the process is BLOCKED and leaves the ready queue.\n",
				r.ProcessName, r.PID)
		}
	}
}

func mutexStatusResult(b *strings.Builder, r shell.MutexStatusResult) {
	b.WriteString("[MUTEX STATUS]\n")
	if len(r.Mutexes) == 0 {
		b.WriteString("No mutexes.\n")
		return
	}
	for _, mx := range r.Mutexes {
		if !mx.Locked {
			fmt.Fprintf(b, "- %s : [FREE]\n", mx.Name)
			continue
		}
		var waiters []string
		for _, w := range mx.WaitQueue {
			waiters = append(waiters, fmt.Sprintf("%s (PID %d)", w.TID, w.PID))
		}
		if len(waiters) == 0 {
			fmt.Fprintf(b, "- %s : [LOCKED by %s (PID %d)] | wait queue: empty\n",
				mx.Name, mx.OwnerTID, mx.OwnerPID)
		} else {
			fmt.Fprintf(b, "- %s : [LOCKED by %s (PID %d)] | wait queue: [%s]\n",
				mx.Name, mx.OwnerTID, mx.OwnerPID, strings.Join(waiters, ", "))
		}
	}
}

func scheduleResult(b *strings.Builder, r shell.ScheduleResult) {
	b.WriteString("Initial ready queue:\n")
	for _, g := range r.InitialQueues {
		var items []string
		for _, it := range g.Processes {
			items = append(items, fmt.Sprintf("PID %d (Burst %dms)", it.PID, it.BurstMs))
		}
		if r.Algorithm == process.SchedRR {
			fmt.Fprintf(b, "- Round-Robin queue : [%s]\n", strings.Join(items, ", "))
		} else {
			fmt.Fprintf(b, "- Priority %d (%s): [%s]\n", g.Priority, priorityLabel(g.Priority), strings.Join(items, ", "))
		}
	}

	b.WriteString("\n--- CPU TIMELINE ---\n")
	for _, ev := range r.Timeline {
		switch ev.Kind {
		case process.EventIOUnblock:
			fmt.Fprintf(b, "[%dms]       I/O event: PID %d finishes %s -> BLOCKED -> READY\n",
				ev.TimeMs, ev.PID, ev.SyscallName)
		case process.EventIdle:
			fmt.Fprintf(b, "[%dms - %dms] CPU idle (waiting for I/O)\n", ev.StartMs, ev.EndMs)
		case process.EventSlice:
			prefix := fmt.Sprintf("[%dms - %dms]", ev.StartMs, ev.EndMs)
			switch ev.Reason {
			case process.SliceQuantum:
				if r.Algorithm == process.SchedRR {
					fmt.Fprintf(b, "%-11s Running PID %d | quantum %dms expired -> back to the RR queue\n",
						prefix, ev.PID, ev.QuantumMs)
				} else {
					fmt.Fprintf(b, "%-11s Running PID %d | quantum %dms expired -> back to queue P%d\n",
						prefix, ev.PID, ev.QuantumMs, ev.Priority)
				}
			case process.SliceSyscall:
				io := ""
				if ev.IODetail != "" {
					io = ", " + ev.IODetail
				}
				fmt.Fprintf(b, "%-11s Running PID %d | syscall (%s%s) -> BLOCKED (until t=%dms)\n",
					prefix, ev.PID, ev.SyscallName, io, ev.UnblockAtMs)
			case process.SlicePreempted:
				fmt.Fprintf(b, "%-11s Running PID %d | preempted by PID %d -> back to queue P%d\n",
					prefix, ev.PID, ev.PreemptedBy, ev.Priority)
			case process.SliceCompleted:
				suffix := ""
				if ev.QueueEmpty {
					suffix = fmt.Sprintf(" (queue P%d EMPTY)", ev.Priority)
				}
				fmt.Fprintf(b, "%-11s Running PID %d | PID %d TERMINATED!%s\n",
					prefix, ev.PID, ev.PID, suffix)
			}
		}
	}

	if len(r.Deadlock) > 0 {
		b.WriteString("\n[DEADLOCK]: no process can run; each one waits for a mutex that only a blocked thread can release.\n")
		for _, w := range r.Deadlock {
			fmt.Fprintf(b, "- PID %d (%s) waits for '%s', held by thread %s of PID %d.\n",
				w.PID, w.Name, w.Mutex, w.OwnerThread, w.OwnerPID)
		}
		b.WriteString("The scheduler stops; these processes have no metrics.\n")
	}

	b.WriteString("\n=================== FINAL SCHEDULER METRICS ===================\n")
	b.WriteString("+----------+------------+---------------+-------------------+---------------------+\n")
	b.WriteString("| Process  | Priority   | Arrival time  | Waiting time (WT) | Turnaround time(TAT)|\n")
	b.WriteString("+----------+------------+---------------+-------------------+---------------------+\n")
	for _, m := range r.Metrics {
		fmt.Fprintf(b, "| PID %-4d |     %-6d | %7d ms    | %10d ms     | %11d ms      |\n",
			m.PID, m.Priority, m.ArrivalMs, m.WaitMs, m.TurnaroundMs)
	}
	b.WriteString("+----------+------------+---------------+-------------------+---------------------+\n\n")
	fmt.Fprintf(b, "* Average waiting time (AWT)    : %.2f ms\n", r.AvgWaitMs)
	fmt.Fprintf(b, "* Average turnaround time (ATT) : %.2f ms\n", r.AvgTurnaroundMs)
	fmt.Fprintf(b, "* Context switches              : %d\n", r.ContextSwitches)
	fmt.Fprintf(b, "* CPU utilization               : %s%%\n", trimFloat(r.CPUUtilization))
	fmt.Fprintf(b, "* Paging during execution       : %d hits | %d page faults\n", r.PageHits, r.PageFaults)
	b.WriteString("================================================================\n")
}

func processListResult(b *strings.Builder, r shell.ProcessListResult) {
	fmt.Fprintf(b, "[PROCESS TABLE] CPU clock: t=%dms\n", r.ClockMs)
	if len(r.Processes) == 0 {
		b.WriteString("No processes.\n")
		return
	}
	for _, p := range r.Processes {
		extra := ""
		switch {
		case p.State == process.StateBlocked && p.WaitingMutex != "":
			extra = fmt.Sprintf(" (%s)", p.BlockedReason)
		case p.State == process.StateBlocked:
			extra = fmt.Sprintf(" (until t=%dms: %s)", p.UnblockAtMs, p.BlockedReason)
		}
		fmt.Fprintf(b, "- PID %-3d | %-18s | Type: %-8s | Prio: %d | Burst: %dms (left: %dms) | State: %s%s\n",
			p.PID, p.Name, p.Type, p.Priority, p.BurstMs, p.RemainingMs, p.State, extra)
	}
	if len(r.Threads) > 0 {
		b.WriteString("\nThreads:\n")
		for _, th := range r.Threads {
			wait := ""
			if th.WaitingMutex != "" {
				wait = fmt.Sprintf(" (waiting for mutex '%s')", th.WaitingMutex)
			}
			fmt.Fprintf(b, "- %s (PID %d / %s) : %s%s\n", th.TID, th.PID, th.ProcessName, th.State, wait)
		}
	}
}
