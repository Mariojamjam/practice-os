package shell

import (
	"errors"
	"fmt"

	"github.com/spf13/pflag"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/memory"
	"github.com/Mariojamjam/practice-os/core/process"
)

// memoryCommands are the Stage 4 memory management commands.
var memoryCommands = map[string]command{
	"create_process": {
		usage: `create_process --name NAME [--size SIZE] [--type critical|normal] [--burst 8ms] [--priority 1] [--syscall "read_disk at 3ms (duration: 4ms)"|random] [--arrival 0ms]`,
		flags: func(fl *pflag.FlagSet) {
			fl.String("name", "", "process name")
			fl.String("size", "", "process size (e.g. 512KB, 10KB)")
			fl.String("type", "normal", "process type: critical or normal")
			fl.String("burst", "", "CPU burst duration (e.g. 8ms)")
			fl.Int("priority", 2, "process priority (1 = highest)")
			fl.String("syscall", "", `embedded I/O syscall profile (e.g. "read_disk at 3ms (duration: 4ms)" or "random")`)
			fl.String("arrival", "0ms", "arrival time (e.g. 0ms)")
		},
		args: [2]int{0, 1},
		run: func(s *Shell, fl *pflag.FlagSet, args []string) (Result, error) {
			name, _ := fl.GetString("name")
			if name == "" && len(args) == 1 {
				name = args[0]
			}
			if name == "" {
				return nil, errors.New("--name is required")
			}
			typStr, _ := fl.GetString("type")
			procType := memory.ProcessType(typStr)
			if procType == memory.TypeCritical && s.k.Security != nil {
				if err := s.k.Security.RequireKernelMode("create_process --type critical"); err != nil {
					return nil, err
				}
			}

			stage5Mode := fl.Changed("burst") || fl.Changed("priority") || fl.Changed("syscall") || fl.Changed("arrival")
			sizeStr, _ := fl.GetString("size")
			var size int64
			if sizeStr != "" {
				parsed, err := config.ParseSize(sizeStr)
				if err != nil {
					return nil, err
				}
				size = parsed
			} else if !stage5Mode {
				return nil, errors.New("--size is required")
			}

			if !stage5Mode {
				res, err := s.k.Memory.CreateProcess(name, procType, size)
				if err != nil {
					return nil, err
				}
				if s.k.Process != nil {
					s.k.Process.RegisterFromMemory(res.Process)
				}
				return CreateProcessResult{CreateProcessResult: res}, nil
			}

			burstStr, _ := fl.GetString("burst")
			var burstMs int64 = 5
			if burstStr != "" {
				b, err := process.ParseDurationMs(burstStr)
				if err != nil {
					return nil, err
				}
				burstMs = b
			}
			arrivalStr, _ := fl.GetString("arrival")
			arrivalMs, err := process.ParseDurationMs(arrivalStr)
			if err != nil {
				return nil, err
			}
			prio, _ := fl.GetInt("priority")
			scStr, _ := fl.GetString("syscall")
			sc, err := process.ParseSyscall(scStr)
			if err != nil {
				return nil, err
			}

			res, err := s.k.Process.Create(process.CreateOptions{
				Name:      name,
				Type:      procType,
				Size:      size,
				BurstMs:   burstMs,
				Priority:  prio,
				ArrivalMs: arrivalMs,
				Syscall:   sc,
			})
			if err != nil {
				return nil, err
			}
			return ProcessCreateResult{CreateResult: res}, nil
		},
	},
	"terminate_process": {
		usage: "terminate_process --name NAME",
		flags: func(fl *pflag.FlagSet) {
			fl.String("name", "", "process name")
		},
		args: [2]int{0, 1},
		run: func(s *Shell, fl *pflag.FlagSet, args []string) (Result, error) {
			name, _ := fl.GetString("name")
			if name == "" && len(args) == 1 {
				name = args[0]
			}
			if name == "" {
				return nil, errors.New("--name is required")
			}
			if proc, ok := s.k.Memory.Process(name); ok && proc.Type == memory.TypeCritical && s.k.Security != nil {
				if err := s.k.Security.RequireKernelMode("terminate_process (critical)"); err != nil {
					return nil, err
				}
			}
			if pcb, ok := s.k.Process.Process(name); ok && pcb.State == process.StateDone {
				s.k.Process.Terminate(name)
				return MessageResult{Text: fmt.Sprintf("Process '%s' had already finished and its memory was freed then; its PCB was removed.", name)}, nil
			}
			res, err := s.k.Memory.TerminateProcess(name)
			if err != nil {
				return nil, err
			}
			if s.k.Process != nil {
				s.k.Process.Terminate(name)
			}
			return TerminateProcessResult{TerminateResult: res}, nil
		},
	},
	"memory_status": {
		usage: "memory_status [--reserved] [--virtual]",
		flags: func(fl *pflag.FlagSet) {
			fl.Bool("reserved", false, "show only the reserved contiguous area")
			fl.Bool("virtual", false, "show only dynamic virtual memory")
		},
		run: func(s *Shell, fl *pflag.FlagSet, _ []string) (Result, error) {
			resOnly, _ := fl.GetBool("reserved")
			virtOnly, _ := fl.GetBool("virtual")
			showRes := resOnly || !virtOnly
			showVirt := virtOnly || !resOnly
			return MemoryStatusResult{
				ShowReserved: showRes,
				ShowVirtual:  showVirt,
				Reserved:     s.k.Memory.ReservedStatus(),
				Virtual:      s.k.Memory.VirtualStatus(),
			}, nil
		},
	},
	"memory_compact": {
		usage: "memory_compact [--reserved]",
		flags: func(fl *pflag.FlagSet) {
			fl.Bool("reserved", true, "compact the reserved contiguous area")
		},
		run: func(s *Shell, _ *pflag.FlagSet, _ []string) (Result, error) {
			if s.k.Security != nil {
				if err := s.k.Security.RequireKernelMode("memory_compact"); err != nil {
					return nil, err
				}
			}
			rep := s.k.Memory.CompactReserved()
			return MemoryCompactResult{CompactReport: rep}, nil
		},
	},
	"translate_address": {
		usage: "translate_address --process NAME --page N [--offset BYTES]",
		flags: func(fl *pflag.FlagSet) {
			fl.String("process", "", "process name")
			fl.Int("page", -1, "logical page number")
			fl.Int64("offset", 0, "byte offset inside page")
		},
		run: func(s *Shell, fl *pflag.FlagSet, _ []string) (Result, error) {
			proc, _ := fl.GetString("process")
			if proc == "" {
				return nil, errors.New("--process is required")
			}
			page, _ := fl.GetInt("page")
			if page < 0 {
				return nil, errors.New("--page is required")
			}
			offset, _ := fl.GetInt64("offset")
			res, err := s.k.Memory.TranslateAddress(proc, page, offset)
			if err != nil {
				return nil, err
			}
			return TranslateAddressResult{TranslateResult: res}, nil
		},
	},
	"execute_step": {
		usage: `execute_step --process NAME [--instruction "LOAD_DATA page N"] [--page N]`,
		flags: func(fl *pflag.FlagSet) {
			fl.String("process", "", "process name")
			fl.String("instruction", "", "memory instruction text")
			fl.Int("page", -1, "explicit logical page override")
		},
		run: func(s *Shell, fl *pflag.FlagSet, _ []string) (Result, error) {
			proc, _ := fl.GetString("process")
			if proc == "" {
				return nil, errors.New("--process is required")
			}
			instr, _ := fl.GetString("instruction")
			pageFlag, _ := fl.GetInt("page")
			var pageOverride *int
			if fl.Changed("page") {
				pageOverride = &pageFlag
				if instr == "" {
					instr = fmt.Sprintf("ACCESS page %d", pageFlag)
				}
			} else if instr == "" {
				return nil, errors.New("--instruction or --page is required")
			}
			res, err := s.k.Memory.ExecuteStep(proc, instr, pageOverride)
			if err != nil {
				return nil, err
			}
			return ExecuteStepResult{StepResult: res}, nil
		},
	},
	"page_table": {
		usage: "page_table --process NAME",
		flags: func(fl *pflag.FlagSet) {
			fl.String("process", "", "process name")
		},
		args: [2]int{0, 1},
		run: func(s *Shell, fl *pflag.FlagSet, args []string) (Result, error) {
			proc, _ := fl.GetString("process")
			if proc == "" && len(args) == 1 {
				proc = args[0]
			}
			if proc == "" {
				return nil, errors.New("--process is required")
			}
			rep, err := s.k.Memory.PageTable(proc)
			if err != nil {
				return nil, err
			}
			return PageTableResult{PageTableReport: rep}, nil
		},
	},
	"set_page_alg": {
		usage: "set_page_alg lru|second_chance|fifo",
		args:  [2]int{1, 1},
		run: func(s *Shell, _ *pflag.FlagSet, args []string) (Result, error) {
			if s.k.Security != nil {
				if err := s.k.Security.RequireKernelMode("set_page_alg"); err != nil {
					return nil, err
				}
			}
			alg := memory.PageAlgorithm(args[0])
			if err := s.k.Memory.SetAlgorithm(alg); err != nil {
				return nil, err
			}
			return MessageResult{
				Text: fmt.Sprintf("Page replacement algorithm is now '%s'.", alg),
			}, nil
		},
	},
}
