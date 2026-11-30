package shell

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/pflag"

	"github.com/Mariojamjam/practice-os/core/process"
)

// processCommands are the Stage 5 process, thread, mutex, and scheduler commands.
var processCommands = map[string]command{
	"run_simulation": {
		usage: "run_simulation --process NAME [--steps N] [--pages P1,P2,...]",
		flags: func(fl *pflag.FlagSet) {
			fl.String("process", "", "process name")
			fl.Int("steps", 1, "number of 1ms execution steps")
			fl.String("pages", "", "optional comma-separated logical pages to reference")
		},
		args: [2]int{0, 1},
		run: func(s *Shell, fl *pflag.FlagSet, args []string) (Result, error) {
			name, _ := fl.GetString("process")
			if name == "" && len(args) == 1 {
				name = args[0]
			}
			if name == "" {
				return nil, errors.New("--process is required")
			}
			steps, _ := fl.GetInt("steps")
			pagesStr, _ := fl.GetString("pages")
			var explicit []int
			if strings.TrimSpace(pagesStr) != "" {
				for _, part := range strings.Split(pagesStr, ",") {
					p, err := strconv.Atoi(strings.TrimSpace(part))
					if err != nil {
						return nil, fmt.Errorf("invalid page number %q in --pages", part)
					}
					explicit = append(explicit, p)
				}
			}
			res, err := s.k.Process.RunSimulation(name, steps, explicit)
			if err != nil {
				return nil, err
			}
			return SimulationResult{SimulationResult: res}, nil
		},
	},
	"create_thread": {
		usage: "create_thread --process NAME --name TID",
		flags: func(fl *pflag.FlagSet) {
			fl.String("process", "", "parent process name")
			fl.String("name", "", "thread identifier (e.g. T1)")
		},
		run: func(s *Shell, fl *pflag.FlagSet, _ []string) (Result, error) {
			proc, _ := fl.GetString("process")
			tid, _ := fl.GetString("name")
			if proc == "" || tid == "" {
				return nil, errors.New("--process and --name are required")
			}
			th, err := s.k.Process.CreateThread(proc, tid)
			if err != nil {
				return nil, err
			}
			return MessageResult{
				Text: fmt.Sprintf("Thread %s criada no processo '%s' (PID %d) | Estado: %s", th.TID, th.ProcessName, th.PID, th.State),
			}, nil
		},
	},
	"mutex_lock": {
		usage: "mutex_lock --process NAME --thread TID --mutex RESOURCE",
		flags: func(fl *pflag.FlagSet) {
			fl.String("process", "", "process name")
			fl.String("thread", "", "thread identifier (e.g. T1)")
			fl.String("mutex", "", "mutex / critical section resource name")
		},
		run: func(s *Shell, fl *pflag.FlagSet, _ []string) (Result, error) {
			proc, _ := fl.GetString("process")
			tid, _ := fl.GetString("thread")
			mx, _ := fl.GetString("mutex")
			if proc == "" || tid == "" || mx == "" {
				return nil, errors.New("--process, --thread and --mutex are required")
			}
			ev, err := s.k.Process.LockMutex(proc, tid, mx)
			if err != nil {
				return nil, err
			}
			return MutexResult{MutexEvent: ev}, nil
		},
	},
	"mutex_unlock": {
		usage: "mutex_unlock --process NAME --thread TID --mutex RESOURCE",
		flags: func(fl *pflag.FlagSet) {
			fl.String("process", "", "process name")
			fl.String("thread", "", "thread identifier (e.g. T1)")
			fl.String("mutex", "", "mutex / critical section resource name")
		},
		run: func(s *Shell, fl *pflag.FlagSet, _ []string) (Result, error) {
			proc, _ := fl.GetString("process")
			tid, _ := fl.GetString("thread")
			mx, _ := fl.GetString("mutex")
			if proc == "" || tid == "" || mx == "" {
				return nil, errors.New("--process, --thread and --mutex are required")
			}
			ev, err := s.k.Process.UnlockMutex(proc, tid, mx)
			if err != nil {
				return nil, err
			}
			return MutexResult{MutexEvent: ev}, nil
		},
	},
	"mutex_status": {
		usage: "mutex_status",
		run: func(s *Shell, _ *pflag.FlagSet, _ []string) (Result, error) {
			return MutexStatusResult{Mutexes: s.k.Process.Mutexes()}, nil
		},
	},
	"schedule": {
		usage: "schedule [--algorithm Priority_RR|RR|Priority] [--quantum 2ms]",
		flags: func(fl *pflag.FlagSet) {
			fl.String("algorithm", "", "scheduling policy: Priority_RR, RR or Priority")
			fl.String("quantum", "", "Round-Robin quantum duration (e.g. 2ms)")
		},
		run: func(s *Shell, fl *pflag.FlagSet, _ []string) (Result, error) {
			algStr, _ := fl.GetString("algorithm")
			qStr, _ := fl.GetString("quantum")
			var qMs int64
			if qStr != "" {
				parsed, err := process.ParseDurationMs(qStr)
				if err != nil {
					return nil, err
				}
				qMs = parsed
			}
			rep, err := s.k.Process.Schedule(process.ScheduleAlgorithm(algStr), qMs)
			if err != nil {
				return nil, err
			}
			return ScheduleResult{ScheduleReport: rep}, nil
		},
	},
	"ps": {
		usage: "ps",
		run: func(s *Shell, _ *pflag.FlagSet, _ []string) (Result, error) {
			return ProcessListResult{
				ClockMs:   s.k.Process.ClockMs(),
				Processes: s.k.Process.Processes(),
				Threads:   s.k.Process.Threads(),
			}, nil
		},
	},
}
