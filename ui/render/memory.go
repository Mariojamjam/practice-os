package render

import (
	"fmt"
	"strings"

	"github.com/Mariojamjam/practice-os/core/config"
	"github.com/Mariojamjam/practice-os/core/memory"
	"github.com/Mariojamjam/practice-os/ui/shell"
)

func createProcessResult(b *strings.Builder, r shell.CreateProcessResult) {
	if r.Process.Type == memory.TypeCritical && r.ReservedSeg != nil {
		seg := r.ReservedSeg
		fmt.Fprintf(b, "- Alocado de forma contígua na Área Reservada: [%s até %s] (%s)\n",
			formatMB(seg.Start), formatMB(seg.Start+seg.Size), formatKB(seg.Size))
		return
	}

	ps := r.PageSize
	p := r.Process
	b.WriteString("[CRIAÇÃO DE PROCESSO NÃO CRÍTICO - MEMÓRIA VIRTUAL]\n")
	fmt.Fprintf(b, "Processo            : %s (PID %d)\n", p.Name, p.PID)
	fmt.Fprintf(b, "Tamanho do Processo : %s (%d Bytes)\n", config.FormatSize(p.Size), p.Size)
	fmt.Fprintf(b, "Tamanho da Página   : %s (%d Bytes)\n", config.FormatSize(ps), ps)
	fmt.Fprintf(b, "Cálculo de Páginas  : %s / %s = %s -> Requer %d %s (%s).\n\n",
		config.FormatSize(p.Size), config.FormatSize(ps),
		formatRatio(p.Size, ps), len(p.Pages), pluralWord(len(p.Pages), "Página Lógica", "Páginas Lógicas"),
		pageRangeLabel(len(p.Pages)))

	b.WriteString("--- ANÁLISE DE FRAGMENTAÇÃO INTERNA ---\n")
	var wastedPage int
	hasWaste := false
	for _, pe := range p.Pages {
		pct := float64(pe.UsedBytes) * 100 / float64(ps)
		if pe.UsedBytes == ps {
			fmt.Fprintf(b, "Página Lógica %d : %d Bytes ocupados (100%%)\n", pe.LogicalPage, pe.UsedBytes)
		} else {
			fmt.Fprintf(b, "Página Lógica %d : %d Bytes ocupados (%s%% de uso)\n",
				pe.LogicalPage, pe.UsedBytes, trimFloat(pct))
			wastedPage = pe.LogicalPage
			hasWaste = true
		}
	}
	if hasWaste {
		fmt.Fprintf(b, "Fragmentação Interna Total: %d Bytes de desperdício na Página Lógica %d.\n",
			r.InternalFrag, wastedPage)
	} else {
		fmt.Fprintf(b, "Fragmentação Interna Total: 0 Bytes de desperdício.\n")
	}
	b.WriteString("Status: Tabela de Páginas gerada sem alocar molduras na RAM (Alocação por demanda).\n")
}

func terminateProcessResult(b *strings.Builder, r shell.TerminateProcessResult) {
	if r.Process.Type == memory.TypeCritical && r.FreedSegment != nil {
		seg := r.FreedSegment
		fmt.Fprintf(b, "[ENCERRAMENTO DE PROCESSO CRÍTICO] Processo '%s' finalizado.\n", r.Process.Name)
		fmt.Fprintf(b, "Área de %s no intervalo [%s a %s] liberada na Área Reservada da RAM.\n",
			formatKB(seg.Size), formatMB(seg.Start), formatMB(seg.Start+seg.Size))
		return
	}
	fmt.Fprintf(b, "[ENCERRAMENTO DE PROCESSO] Processo '%s' (PID %d) finalizado.\n", r.Process.Name, r.Process.PID)
	fmt.Fprintf(b, "Molduras liberadas na RAM Dinâmica: %d | Páginas removidas do Swap: %d.\n",
		r.FreedFrames, r.RemovedSwaps)
}

func memoryStatusResult(b *strings.Builder, r shell.MemoryStatusResult) {
	if r.ShowReserved {
		reservedStatus(b, r.Reserved)
	}
	if r.ShowReserved && r.ShowVirtual {
		b.WriteByte('\n')
	}
	if r.ShowVirtual {
		virtualStatus(b, r.Virtual)
	}
}

func reservedStatus(b *strings.Builder, st memory.ReservedStatusReport) {
	fmt.Fprintf(b, "--- MAPA DA ÁREA CRÍTICA/RESERVADA DA RAM (Total: %s - Alocação Fixa) ---\n",
		config.FormatSize(st.TotalSize))
	renderReservedMap(b, st.Segments, st.FreeHoleCount > 1)
	b.WriteString("\n--- DIAGNÓSTICO DE FRAGMENTAÇÃO EXTERNA ---\n")
	fmt.Fprintf(b, "Total de Memória Livre na Área Reservada : %s (%s)\n",
		formatKB(st.FreeSize), formatMB(st.FreeSize))
	fmt.Fprintf(b, "Maior Bloco Contíguo Disponível          : %s (%s)\n",
		formatKB(st.LargestFreeSize), formatMB(st.LargestFreeSize))
	switch {
	case st.ExternalFrag:
		fmt.Fprintf(b, "Fragmentação Externa Detectada           : SIM (%d fragmentos não contíguos)\n", st.FreeHoleCount)
		fmt.Fprintf(b, "Status: Uma requisição contígua acima de %s falhará por ausência de bloco único.\n",
			formatKB(st.LargestFreeSize))
	case st.FreeSize == 0:
		b.WriteString("Fragmentação Externa Detectada           : NÃO (área reservada totalmente ocupada)\n")
	default:
		b.WriteString("Fragmentação Externa Detectada           : NÃO (espaço livre contíguo)\n")
	}
}

func renderReservedMap(b *strings.Builder, segs []memory.ReservedSegment, fragmented bool) {
	nameW := len("Bloco Livre Contíguo")
	freeIdx := 0
	labels := make([]string, len(segs))
	for i, s := range segs {
		if s.Occupied {
			labels[i] = s.ProcessName
		} else if fragmented {
			freeIdx++
			labels[i] = fmt.Sprintf("FRAGMENTO LIVRE %d", freeIdx)
		} else {
			labels[i] = "Bloco Livre Contíguo"
		}
		if len(labels[i]) > nameW {
			nameW = len(labels[i])
		}
	}
	for i, s := range segs {
		tag := "[LIVRE]"
		if s.Occupied {
			tag = "[OCUPADO]"
		} else if fragmented {
			tag = "[LIVRE - LACUNA]"
		}
		fmt.Fprintf(b, "[%s - %s] : %-*s (%s) %s\n",
			formatMB(s.Start), formatMB(s.Start+s.Size), nameW, labels[i], formatKB(s.Size), tag)
	}
}

func virtualStatus(b *strings.Builder, st memory.VirtualStatusReport) {
	fmt.Fprintf(b, "--- MAPA DA MEMÓRIA VIRTUAL E RAM DINÂMICA (Total: %s - %d Molduras de %s) ---\n",
		config.FormatSize(st.DynamicSize), st.TotalFrames, config.FormatSize(st.PageSize))
	fmt.Fprintf(b, "Algoritmo de Substituição: %s | Hits: %d | Page Faults: %d | Swaps (Out/In): %d / %d\n",
		strings.ToUpper(string(st.Algorithm)), st.PageHits, st.PageFaults, st.SwapOuts, st.SwapIns)
	pct := 0.0
	if st.TotalFrames > 0 {
		pct = float64(st.UsedFrames) * 100 / float64(st.TotalFrames)
	}
	fmt.Fprintf(b, "Ocupação de Molduras: %d / %d ocupadas (%s%%)\n", st.UsedFrames, st.TotalFrames, trimFloat(pct))
	for _, f := range st.Frames {
		if !f.Occupied {
			fmt.Fprintf(b, "Moldura %d : [LIVRE]\n", f.Frame)
		} else {
			fmt.Fprintf(b, "Moldura %d : %s (PID %d) - Página Lógica %d\n",
				f.Frame, f.ProcessName, f.PID, f.LogicalPage)
		}
	}
	if len(st.Processes) > 0 {
		b.WriteString("\nProcessos em Memória Virtual:\n")
		for _, p := range st.Processes {
			inRAM := 0
			inSwap := 0
			for _, pe := range p.Pages {
				if pe.Present {
					inRAM++
				} else if pe.InSwap {
					inSwap++
				}
			}
			fmt.Fprintf(b, "- %s (PID %d): %s | %d páginas (%d na RAM, %d no Swap) | Frag. Interna: %d Bytes\n",
				p.Name, p.PID, config.FormatSize(p.Size), len(p.Pages), inRAM, inSwap, p.InternalFrag)
		}
	}
	fmt.Fprintf(b, "Área de Swap (Disco): %d página(s)\n", len(st.SwapEntries))
	for _, sw := range st.SwapEntries {
		fmt.Fprintf(b, "- PID %d (%s) : Página Lógica %d\n", sw.PID, sw.ProcessName, sw.LogicalPage)
	}
	fmt.Fprintf(b, "Fragmentação Interna Total: %d Bytes\n", st.InternalFrag)
}

func memoryCompactResult(b *strings.Builder, r shell.MemoryCompactResult) {
	b.WriteString("[EXECUTANDO COMPACTAÇÃO DA ÁREA RESERVADA DA RAM]\n")
	if len(r.Moves) == 0 {
		b.WriteString("Nenhuma realocação necessária: blocos ocupados já estão contíguos.\n")
	} else {
		b.WriteString("Realocando blocos contíguos para eliminar a fragmentação externa...\n")
		for _, mv := range r.Moves {
			fmt.Fprintf(b, "- Mapeamento de '%s': [%s a %s] -> Ajustado para: [%s a %s]\n",
				mv.ProcessName, formatMB(mv.FromStart), formatMB(mv.FromEnd), formatMB(mv.ToStart), formatMB(mv.ToEnd))
		}
	}
	b.WriteString("\n--- MAPA APÓS COMPACTAÇÃO ---\n")
	renderReservedMap(b, r.After.Segments, r.After.ExternalFrag)
	fmt.Fprintf(b, "Resultado: Fragmentação externa eliminada. Maior bloco contíguo: %s.\n",
		formatKB(r.After.LargestFreeSize))
}

func translateAddressResult(b *strings.Builder, r shell.TranslateAddressResult) {
	b.WriteString("[TRADUÇÃO DE ENDEREÇO: PÁGINA LÓGICA -> MOLDURA FÍSICA]\n")
	if r.Hit {
		fmt.Fprintf(b, "Solicitação: Página Lógica %d (%s) -> Mapeada na Moldura Física %d (RAM Dinâmica) [HIT]\n",
			r.LogicalPage, r.ProcessName, r.Frame)
		if r.Offset > 0 {
			fmt.Fprintf(b, "Endereço Físico: %d (Moldura %d * %d + Deslocamento %d)\n",
				r.Physical, r.Frame, r.PageSize, r.Offset)
		}
		return
	}
	fmt.Fprintf(b, "Solicitação: Página Lógica %d (%s) -> Página ausente na RAM [MISS / PAGE FAULT]\n",
		r.LogicalPage, r.ProcessName)
	if r.InSwap {
		b.WriteString("Localização atual: Em Swap (Disco).\n")
	} else {
		b.WriteString("Localização atual: Não alocada na RAM (Alocação por demanda).\n")
	}
}

func executeStepResult(b *strings.Builder, r shell.ExecuteStepResult) {
	b.WriteString("[CPU - REFERÊNCIA DE MEMÓRIA EM EXECUÇÃO]\n")
	fmt.Fprintf(b, "%s requisita acesso à Página Lógica %d...\n", r.ProcessName, r.LogicalPage)
	if r.Hit {
		fmt.Fprintf(b, "- Consulta Tabela de Páginas -> Página Lógica %d presente na Moldura Física %d [HIT]\n",
			r.LogicalPage, r.Frame)
		return
	}

	fmt.Fprintf(b, "- Consulta Tabela de Páginas -> Página Lógica %d NÃO ESTÁ NA RAM!\n\n", r.LogicalPage)
	fmt.Fprintf(b, "[PAGE FAULT DETECTADO]: Página Lógica %d ausente na RAM!\n", r.LogicalPage)

	if r.Replaced && r.Victim != nil {
		algLabel := strings.ToUpper(string(r.Algorithm))
		if r.Algorithm == memory.AlgSecondChance {
			algLabel = "Segunda Chance"
		}
		fmt.Fprintf(b, "Memória RAM cheia. Executando Substituição de Página (Algoritmo %s):\n", algLabel)
		switch r.Algorithm {
		case memory.AlgSecondChance:
			for _, sc := range r.Victim.SecondChances {
				fmt.Fprintf(b, "- Segunda chance concedida (Bit R=1->0): %s.\n", sc)
			}
			fmt.Fprintf(b, "- Selecionada vítima com Bit R=0: Página Lógica %d do PID %d (%s).\n",
				r.Victim.LogicalPage, r.Victim.PID, r.Victim.ProcessName)
		case memory.AlgFIFO:
			fmt.Fprintf(b, "- Analisando fila de entrada: Página Lógica %d do PID %d (%s) foi carregada primeiro (ticket #%d).\n",
				r.Victim.LogicalPage, r.Victim.PID, r.Victim.ProcessName, r.Victim.LoadedAt)
		default:
			fmt.Fprintf(b, "- Analisando histórico de acesso: Página Lógica %d do PID %d (%s) não é usada há %dms (Mais antiga).\n",
				r.Victim.LogicalPage, r.Victim.PID, r.Victim.ProcessName, r.Victim.AgeMs)
		}
		fmt.Fprintf(b, "- Removendo Página Lógica %d do PID %d da RAM -> Salvando no Swap (Disco).\n",
			r.Victim.LogicalPage, r.Victim.PID)
	}
	if r.RestoredSwap {
		fmt.Fprintf(b, "- Trazendo Página Lógica %d do %s do Swap (Disco) para a Moldura Física %d (RAM Dinâmica).\n",
			r.LogicalPage, r.ProcessName, r.Frame)
	} else {
		fmt.Fprintf(b, "- Carregando Página Lógica %d do %s na Moldura Física %d (RAM Dinâmica).\n",
			r.LogicalPage, r.ProcessName, r.Frame)
	}
	fmt.Fprintf(b, "- Tabela de Páginas atualizada: Página Lógica %d ---> Moldura Física %d.\n",
		r.LogicalPage, r.Frame)
}

func pageTableResult(b *strings.Builder, r shell.PageTableResult) {
	fmt.Fprintf(b, "[TABELA DE PÁGINAS: %s (PID %d)]\n", r.Process.Name, r.Process.PID)
	fmt.Fprintf(b, "Tamanho: %s | Página: %s | Frag. Interna: %d Bytes\n",
		config.FormatSize(r.Process.Size), config.FormatSize(r.PageSize), r.InternalFrag)
	for _, pe := range r.Process.Pages {
		loc := "Não alocada"
		if pe.Present {
			loc = fmt.Sprintf("Moldura %d", pe.Frame)
		} else if pe.InSwap {
			loc = "Swap (Disco)"
		}
		fmt.Fprintf(b, "Página %d | Presente: %-5v | Local: %-12s | Uso: %d B | R=%v M=%v | Último acesso: %dms\n",
			pe.LogicalPage, pe.Present, loc, pe.UsedBytes, pe.Referenced, pe.Dirty, pe.LastAccessMs)
	}
}

func formatMB(bytes int64) string {
	mb := float64(bytes) / float64(config.MB)
	return fmt.Sprintf("%.1f MB", mb)
}

func formatKB(bytes int64) string {
	kb := bytes / int64(config.KB)
	if bytes%int64(config.KB) == 0 {
		return fmt.Sprintf("%d KB", kb)
	}
	return fmt.Sprintf("%d B", bytes)
}

func formatRatio(a, b int64) string {
	return trimFloat(float64(a) / float64(b))
}

func trimFloat(v float64) string {
	s := fmt.Sprintf("%.1f", v)
	return strings.TrimSuffix(s, ".0")
}

func pluralWord(n int, singular, pl string) string {
	if n == 1 {
		return singular
	}
	return pl
}

func pageRangeLabel(n int) string {
	if n <= 0 {
		return "nenhuma"
	}
	if n == 1 {
		return "Página 0"
	}
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf("%d", i)
	}
	return "Páginas " + strings.Join(parts[:n-1], ", ") + " e " + parts[n-1]
}
