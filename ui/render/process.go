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
		return "Alta"
	case p == 2:
		return "Baixa"
	default:
		return "Muito Baixa"
	}
}

func processCreateResult(b *strings.Builder, r shell.ProcessCreateResult) {
	p := r.PCB
	fmt.Fprintf(b, "[CRIAÇÃO DE PROCESSO] PID: %d | Nome: %s | Prioridade: %d (%s)\n",
		p.PID, p.Name, p.Priority, priorityLabel(p.Priority))
	if p.Type == memory.TypeCritical && r.MemoryResult.ReservedSeg != nil {
		seg := r.MemoryResult.ReservedSeg
		fmt.Fprintf(b, "Alocação      : Área Reservada Contígua [%s até %s] (%s)\n",
			formatMB(seg.Start), formatMB(seg.Start+seg.Size), formatKB(seg.Size))
	} else {
		fmt.Fprintf(b, "Alocação      : Memória Virtual Paginada (Tabela de Páginas criada: %d páginas)\n",
			len(r.MemoryResult.Process.Pages))
	}
	switch p.Syscall.Mode {
	case process.SyscallScheduled:
		fmt.Fprintf(b, "Syscall/I/O   : Agendada (%s) para t=%dms (Duração do Bloqueio: %dms)\n",
			p.Syscall.Name, p.Syscall.TriggerAtMs, p.Syscall.DurationMs)
	case process.SyscallRandom:
		fmt.Fprintf(b, "Syscall/I/O   : Evento Aleatório Habilitado (disparo previsto em t=%dms, duração: %dms)\n",
			p.Syscall.TriggerAtMs, p.Syscall.DurationMs)
	default:
		b.WriteString("Syscall/I/O   : Nenhuma\n")
	}
	fmt.Fprintf(b, "Burst CPU     : %dms | Chegada: %dms\n", p.BurstMs, p.ArrivalMs)
	fmt.Fprintf(b, "Estado Inicial: %s\n", p.State)
}

func simulationResult(b *strings.Builder, r shell.SimulationResult) {
	for i, s := range r.Steps {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(b, "--- STEP %d (t=%dms) | Executando PID %d ---\n", s.StepNum, s.TimeMs, s.PID)
		if s.MemStep == nil {
			fmt.Fprintf(b, "CPU executa instrução em memória contígua reservada (%s).\n", s.ProcessName)
			continue
		}
		ms := s.MemStep
		if ms.Hit {
			fmt.Fprintf(b, "CPU acessa: Página Lógica %02d -> [RAM: Moldura %02d - HIT] | Histórico %s: Pág %02d atualizada (t=%dms)\n",
				s.LogicalPage, ms.Frame, strings.ToUpper(string(r.Algorithm)), s.LogicalPage, s.TimeMs)
		} else {
			fmt.Fprintf(b, "CPU acessa: Página Lógica %02d -> [PAGE FAULT!]\n", s.LogicalPage)
			if ms.Replaced && ms.Victim != nil {
				fmt.Fprintf(b, "Substituição %s: Página Lógica %02d do PID %d (não usada há %dms) removida para o Swap.\n",
					strings.ToUpper(string(r.Algorithm)), ms.Victim.LogicalPage, ms.Victim.PID, ms.Victim.AgeMs)
			}
			fmt.Fprintf(b, "Página Lógica %02d alocada na Moldura %02d.\n", s.LogicalPage, ms.Frame)
		}
	}

	if len(r.RAMFrames) > 0 {
		b.WriteString("\n[RESUMO DA GERÊNCIA DE MEMÓRIA (RAM DINÂMICA)]\n")
		b.WriteString("+------------------+---------------+-------------------+---------------------+\n")
		b.WriteString("| Moldura RAM (F)  | Processo/Pág  | Estado de Acesso  | Último Acesso (LRU) |\n")
		b.WriteString("+------------------+---------------+-------------------+---------------------+\n")
		for _, f := range r.RAMFrames {
			frameCol := fmt.Sprintf("Moldura %02d", f.Frame)
			procCol := fmt.Sprintf("PID %d / P%d", f.PID, f.LogicalPage)
			timeCol := fmt.Sprintf("t = %d ms", f.LastAccessMs)
			fmt.Fprintf(b, "| %-16s | %-13s | %-17s | %-19s |\n", frameCol, procCol, f.AccessState, timeCol)
		}
		b.WriteString("+------------------+---------------+-------------------+---------------------+\n")
	}

	if r.Syscall != nil {
		sc := r.Syscall
		fmt.Fprintf(b, "\n--- CONTINUAÇÃO DA EXECUÇÃO (t=%dms) ---\n", sc.TriggerMs)
		fmt.Fprintf(b, "[SYSCALL DETECTADA]: PID %d atingiu a instrução '%s' agendada para t=%dms!\n",
			sc.PID, sc.SyscallName, sc.TriggerMs)
		fmt.Fprintf(b, "- Mudança de Estado: EXECUTANDO -> BLOQUEADO (%s).\n", sc.Reason)
		fmt.Fprintf(b, "- Tempo de Retorno Previsto do Bloqueio: %dms (Desbloqueio em t=%dms).\n",
			sc.DurationMs, sc.UnblockAtMs)
		b.WriteString("- CPU liberada -> Escalonador seleciona próximo processo da Fila de Pronto.\n")
	} else if r.Completed {
		fmt.Fprintf(b, "\n[PROCESSO CONCLUÍDO]: PID %d (%s) finalizou seu Burst de CPU -> Estado: CONCLUÍDO.\n",
			r.PID, r.ProcessName)
	}
}

func mutexResult(b *strings.Builder, r shell.MutexResult) {
	fmt.Fprintf(b, "[CONCORRÊNCIA DE THREADS EM PID %d]\n", r.PID)
	if r.Action == "unlock" {
		fmt.Fprintf(b, "[t=%dms] Thread %s (PID %d) libera Região Crítica ('%s').\n",
			r.TimeMs, r.TID, r.PID, r.MutexName)
		if r.WokenTID != "" {
			fmt.Fprintf(b, "        Mutex transferido -> Thread %s (PID %d): BLOQUEADO -> PRONTO (adquire o Mutex).\n",
				r.WokenTID, r.WokenPID)
		} else {
			b.WriteString("        Mutex [LIVRE].\n")
		}
		return
	}

	fmt.Fprintf(b, "[t=%dms] Thread %s (PID %d) tenta acessar Região Crítica ('%s').\n",
		r.TimeMs, r.TID, r.PID, r.MutexName)
	if r.Acquired {
		fmt.Fprintf(b, "        Mutex [LIVRE] -> %s adquire o Mutex [BLOQUEADO].\n", r.TID)
	} else {
		fmt.Fprintf(b, "        Mutex [BLOQUEADO por %s]!\n", r.HeldByTID)
		fmt.Fprintf(b, "        - Mudança de Estado de %s: EXECUTANDO -> BLOQUEADO (Aguardando Mutex).\n", r.TID)
	}
}

func mutexStatusResult(b *strings.Builder, r shell.MutexStatusResult) {
	b.WriteString("[STATUS DE MUTEXES]\n")
	if len(r.Mutexes) == 0 {
		b.WriteString("Nenhum mutex registrado.\n")
		return
	}
	for _, mx := range r.Mutexes {
		if !mx.Locked {
			fmt.Fprintf(b, "- %s : [LIVRE]\n", mx.Name)
			continue
		}
		var waiters []string
		for _, w := range mx.WaitQueue {
			waiters = append(waiters, fmt.Sprintf("%s (PID %d)", w.TID, w.PID))
		}
		if len(waiters) == 0 {
			fmt.Fprintf(b, "- %s : [BLOQUEADO por %s (PID %d)] | Fila de espera: vazia\n",
				mx.Name, mx.OwnerTID, mx.OwnerPID)
		} else {
			fmt.Fprintf(b, "- %s : [BLOQUEADO por %s (PID %d)] | Fila de espera: [%s]\n",
				mx.Name, mx.OwnerTID, mx.OwnerPID, strings.Join(waiters, ", "))
		}
	}
}

func scheduleResult(b *strings.Builder, r shell.ScheduleResult) {
	b.WriteString("Fila de Pronto Inicial:\n")
	for _, g := range r.InitialQueues {
		var items []string
		for _, it := range g.Processes {
			items = append(items, fmt.Sprintf("PID %d (Burst %dms)", it.PID, it.BurstMs))
		}
		if r.Algorithm == process.SchedRR {
			fmt.Fprintf(b, "- Fila Round-Robin : [%s]\n", strings.Join(items, ", "))
		} else {
			fmt.Fprintf(b, "- Prioridade %d (%s): [%s]\n", g.Priority, priorityLabel(g.Priority), strings.Join(items, ", "))
		}
	}

	b.WriteString("\n--- LINHA DO TEMPO DA CPU ---\n")
	for _, ev := range r.Timeline {
		switch ev.Kind {
		case process.EventIOUnblock:
			fmt.Fprintf(b, "[%dms]       Evento E/S: PID %d encerra %s -> Estado BLOQUEADO -> PRONTO\n",
				ev.TimeMs, ev.PID, ev.SyscallName)
		case process.EventIdle:
			fmt.Fprintf(b, "[%dms - %dms] CPU Ociosa (aguardando desbloqueio de E/S)\n", ev.StartMs, ev.EndMs)
		case process.EventSlice:
			prefix := fmt.Sprintf("[%dms - %dms]", ev.StartMs, ev.EndMs)
			switch ev.Reason {
			case process.SliceQuantum:
				if r.Algorithm == process.SchedRR {
					fmt.Fprintf(b, "%-11s Executando PID %d | Quantum %dms expirou -> Volta p/ Fila RR\n",
						prefix, ev.PID, ev.QuantumMs)
				} else {
					fmt.Fprintf(b, "%-11s Executando PID %d | Quantum %dms expirou -> Volta p/ Fila P%d\n",
						prefix, ev.PID, ev.QuantumMs, ev.Priority)
				}
			case process.SliceSyscall:
				fmt.Fprintf(b, "%-11s Executando PID %d | Dispara Syscall (%s) -> Estado BLOQUEADO (até t=%dms)\n",
					prefix, ev.PID, ev.SyscallName, ev.UnblockAtMs)
			case process.SlicePreempted:
				fmt.Fprintf(b, "%-11s Executando PID %d | Preemptado por PID %d -> Volta p/ Fila P%d\n",
					prefix, ev.PID, ev.PreemptedBy, ev.Priority)
			case process.SliceCompleted:
				suffix := ""
				if ev.QueueEmpty {
					suffix = fmt.Sprintf(" (Fila P%d VAZIA)", ev.Priority)
				}
				fmt.Fprintf(b, "%-11s Executando PID %d | PID %d CONCLUÍDO!%s\n",
					prefix, ev.PID, ev.PID, suffix)
			}
		}
	}

	b.WriteString("\n================ METRICAS FINAIS DO ESCALONADOR ================\n")
	b.WriteString("+----------+------------+---------------+-------------------+---------------------+\n")
	b.WriteString("| Processo | Prioridade | Tempo Chegada | Tempo Espera (WT) | Turnaround Time(TAT)|\n")
	b.WriteString("+----------+------------+---------------+-------------------+---------------------+\n")
	for _, m := range r.Metrics {
		fmt.Fprintf(b, "| PID %-4d |     %-6d | %7d ms    | %10d ms     | %11d ms      |\n",
			m.PID, m.Priority, m.ArrivalMs, m.WaitMs, m.TurnaroundMs)
	}
	b.WriteString("+----------+------------+---------------+-------------------+---------------------+\n\n")
	fmt.Fprintf(b, "* Tempo Médio de Espera (AWT)  : %.2f ms\n", r.AvgWaitMs)
	fmt.Fprintf(b, "* Tempo Médio de Retorno (ATT) : %.2f ms\n", r.AvgTurnaroundMs)
	fmt.Fprintf(b, "* Trocas de Contexto Totais    : %d trocas\n", r.ContextSwitches)
	fmt.Fprintf(b, "* Utilização Global da CPU     : %s%%\n", trimFloat(r.CPUUtilization))
	fmt.Fprintf(b, "* Paginação durante execução   : %d hits | %d page faults\n", r.PageHits, r.PageFaults)
	b.WriteString("================================================================\n")
}

func processListResult(b *strings.Builder, r shell.ProcessListResult) {
	fmt.Fprintf(b, "[TABELA DE PROCESSOS] Relógio CPU: t=%dms\n", r.ClockMs)
	if len(r.Processes) == 0 {
		b.WriteString("Nenhum processo registrado.\n")
		return
	}
	for _, p := range r.Processes {
		extra := ""
		if p.State == process.StateBlocked {
			extra = fmt.Sprintf(" (até t=%dms: %s)", p.UnblockAtMs, p.BlockedReason)
		}
		fmt.Fprintf(b, "- PID %-3d | %-18s | Tipo: %-8s | Prio: %d | Burst: %dms (rest: %dms) | Estado: %s%s\n",
			p.PID, p.Name, p.Type, p.Priority, p.BurstMs, p.RemainingMs, p.State, extra)
	}
	if len(r.Threads) > 0 {
		b.WriteString("\nThreads ativas:\n")
		for _, th := range r.Threads {
			wait := ""
			if th.WaitingMutex != "" {
				wait = fmt.Sprintf(" (aguardando Mutex '%s')", th.WaitingMutex)
			}
			fmt.Fprintf(b, "- %s (PID %d / %s) : %s%s\n", th.TID, th.PID, th.ProcessName, th.State, wait)
		}
	}
}
