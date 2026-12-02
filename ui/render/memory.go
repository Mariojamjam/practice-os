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
		fmt.Fprintf(b, "- Allocated contiguously in the reserved area: [%s to %s] (%s)\n",
			formatMB(seg.Start), formatMB(seg.Start+seg.Size), formatKB(seg.Size))
		return
	}

	ps := r.PageSize
	p := r.Process
	b.WriteString("[NORMAL PROCESS CREATION - VIRTUAL MEMORY]\n")
	fmt.Fprintf(b, "Process        : %s (PID %d)\n", p.Name, p.PID)
	fmt.Fprintf(b, "Process size   : %s (%d bytes)\n", config.FormatSize(p.Size), p.Size)
	fmt.Fprintf(b, "Page size      : %s (%d bytes)\n", config.FormatSize(ps), ps)
	fmt.Fprintf(b, "Page count     : %s / %s = %s -> needs %d %s (%s).\n\n",
		config.FormatSize(p.Size), config.FormatSize(ps),
		formatRatio(p.Size, ps), len(p.Pages), pluralWord(len(p.Pages), "logical page", "logical pages"),
		pageRangeLabel(len(p.Pages)))

	b.WriteString("--- INTERNAL FRAGMENTATION ---\n")
	var wastedPage int
	hasWaste := false
	for _, pe := range p.Pages {
		pct := float64(pe.UsedBytes) * 100 / float64(ps)
		if pe.UsedBytes == ps {
			fmt.Fprintf(b, "Logical page %d : %d bytes used (100%%)\n", pe.LogicalPage, pe.UsedBytes)
		} else {
			fmt.Fprintf(b, "Logical page %d : %d bytes used (%s%% used)\n",
				pe.LogicalPage, pe.UsedBytes, trimFloat(pct))
			wastedPage = pe.LogicalPage
			hasWaste = true
		}
	}
	if hasWaste {
		fmt.Fprintf(b, "Total internal fragmentation: %d bytes wasted in logical page %d.\n",
			r.InternalFrag, wastedPage)
	} else {
		fmt.Fprintf(b, "Total internal fragmentation: 0 bytes wasted.\n")
	}
	b.WriteString("Status: page table created without allocating RAM frames (demand paging).\n")
}

func terminateProcessResult(b *strings.Builder, r shell.TerminateProcessResult) {
	if r.Process.Type == memory.TypeCritical && r.FreedSegment != nil {
		seg := r.FreedSegment
		fmt.Fprintf(b, "[CRITICAL PROCESS TERMINATED] Process '%s' ended.\n", r.Process.Name)
		fmt.Fprintf(b, "%s freed in the reserved area at [%s to %s].\n",
			formatKB(seg.Size), formatMB(seg.Start), formatMB(seg.Start+seg.Size))
		return
	}
	fmt.Fprintf(b, "[PROCESS TERMINATED] Process '%s' (PID %d) ended.\n", r.Process.Name, r.Process.PID)
	fmt.Fprintf(b, "Frames freed in dynamic RAM: %d | Pages removed from swap: %d.\n",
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
	fmt.Fprintf(b, "--- RESERVED RAM AREA MAP (Total: %s - contiguous allocation) ---\n",
		config.FormatSize(st.TotalSize))
	renderReservedMap(b, st.Segments, st.FreeHoleCount > 1)
	b.WriteString("\n--- EXTERNAL FRAGMENTATION ---\n")
	fmt.Fprintf(b, "Free memory in the reserved area : %s (%s)\n",
		formatKB(st.FreeSize), formatMB(st.FreeSize))
	fmt.Fprintf(b, "Largest contiguous free block    : %s (%s)\n",
		formatKB(st.LargestFreeSize), formatMB(st.LargestFreeSize))
	switch {
	case st.ExternalFrag:
		fmt.Fprintf(b, "External fragmentation           : YES (%d non-contiguous holes)\n", st.FreeHoleCount)
		fmt.Fprintf(b, "Status: a contiguous request larger than %s will fail: no single hole fits it.\n",
			formatKB(st.LargestFreeSize))
	case st.FreeSize == 0:
		b.WriteString("External fragmentation           : NO (reserved area is full)\n")
	default:
		b.WriteString("External fragmentation           : NO (free space is contiguous)\n")
	}
}

func renderReservedMap(b *strings.Builder, segs []memory.ReservedSegment, fragmented bool) {
	nameW := len("Contiguous free block")
	freeIdx := 0
	labels := make([]string, len(segs))
	for i, s := range segs {
		if s.Occupied {
			labels[i] = s.ProcessName
		} else if fragmented {
			freeIdx++
			labels[i] = fmt.Sprintf("FREE HOLE %d", freeIdx)
		} else {
			labels[i] = "Contiguous free block"
		}
		if len(labels[i]) > nameW {
			nameW = len(labels[i])
		}
	}
	for i, s := range segs {
		tag := "[FREE]"
		if s.Occupied {
			tag = "[USED]"
		} else if fragmented {
			tag = "[FREE - HOLE]"
		}
		fmt.Fprintf(b, "[%s - %s] : %-*s (%s) %s\n",
			formatMB(s.Start), formatMB(s.Start+s.Size), nameW, labels[i], formatKB(s.Size), tag)
	}
}

func virtualStatus(b *strings.Builder, st memory.VirtualStatusReport) {
	fmt.Fprintf(b, "--- VIRTUAL MEMORY AND DYNAMIC RAM (Total: %s - %d frames of %s) ---\n",
		config.FormatSize(st.DynamicSize), st.TotalFrames, config.FormatSize(st.PageSize))
	fmt.Fprintf(b, "Replacement algorithm: %s | Hits: %d | Page faults: %d | Swaps (out/in): %d / %d\n",
		strings.ToUpper(string(st.Algorithm)), st.PageHits, st.PageFaults, st.SwapOuts, st.SwapIns)
	pct := 0.0
	if st.TotalFrames > 0 {
		pct = float64(st.UsedFrames) * 100 / float64(st.TotalFrames)
	}
	fmt.Fprintf(b, "Frames in use: %d / %d (%s%%)\n", st.UsedFrames, st.TotalFrames, trimFloat(pct))
	for _, f := range st.Frames {
		if !f.Occupied {
			fmt.Fprintf(b, "Frame %d : [FREE]\n", f.Frame)
		} else {
			fmt.Fprintf(b, "Frame %d : %s (PID %d) - logical page %d\n",
				f.Frame, f.ProcessName, f.PID, f.LogicalPage)
		}
	}
	if len(st.Processes) > 0 {
		b.WriteString("\nProcesses in virtual memory:\n")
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
			fmt.Fprintf(b, "- %s (PID %d): %s | %d pages (%d in RAM, %d in swap) | internal fragmentation: %d bytes\n",
				p.Name, p.PID, config.FormatSize(p.Size), len(p.Pages), inRAM, inSwap, p.InternalFrag)
		}
	}
	fmt.Fprintf(b, "Swap area (disk): %d page(s)\n", len(st.SwapEntries))
	for _, sw := range st.SwapEntries {
		fmt.Fprintf(b, "- PID %d (%s) : logical page %d (slot %d)\n", sw.PID, sw.ProcessName, sw.LogicalPage, sw.Slot)
	}
	fmt.Fprintf(b, "Total internal fragmentation: %d bytes\n", st.InternalFrag)
}

func memoryCompactResult(b *strings.Builder, r shell.MemoryCompactResult) {
	b.WriteString("[COMPACTING THE RESERVED RAM AREA]\n")
	if len(r.Moves) == 0 {
		b.WriteString("Nothing to move: the used blocks are already contiguous.\n")
	} else {
		b.WriteString("Relocating segments to remove external fragmentation...\n")
		for _, mv := range r.Moves {
			fmt.Fprintf(b, "- '%s': [%s to %s] -> moved to [%s to %s]\n",
				mv.ProcessName, formatMB(mv.FromStart), formatMB(mv.FromEnd), formatMB(mv.ToStart), formatMB(mv.ToEnd))
		}
	}
	b.WriteString("\n--- MAP AFTER COMPACTION ---\n")
	renderReservedMap(b, r.After.Segments, r.After.ExternalFrag)
	if r.After.LargestFreeSize == 0 {
		b.WriteString("Result: the reserved area is full; there is no free space to consolidate.\n")
		return
	}
	fmt.Fprintf(b, "Result: external fragmentation removed. Largest contiguous block: %s.\n",
		formatKB(r.After.LargestFreeSize))
}

func translateAddressResult(b *strings.Builder, r shell.TranslateAddressResult) {
	b.WriteString("[ADDRESS TRANSLATION: LOGICAL PAGE -> PHYSICAL FRAME]\n")
	if r.Hit {
		fmt.Fprintf(b, "Request: logical page %d (%s) -> mapped to physical frame %d (dynamic RAM) [HIT]\n",
			r.LogicalPage, r.ProcessName, r.Frame)
		if r.Offset > 0 {
			fmt.Fprintf(b, "Physical address: %d (frame %d * %d + offset %d)\n",
				r.Physical, r.Frame, r.PageSize, r.Offset)
		}
		return
	}
	fmt.Fprintf(b, "Request: logical page %d (%s) -> not in RAM [MISS / PAGE FAULT]\n",
		r.LogicalPage, r.ProcessName)
	if r.InSwap {
		b.WriteString("Current location: swap (disk).\n")
	} else {
		b.WriteString("Current location: never loaded (demand paging).\n")
	}
}

func executeStepResult(b *strings.Builder, r shell.ExecuteStepResult) {
	b.WriteString("[CPU - MEMORY REFERENCE]\n")
	fmt.Fprintf(b, "%s accesses logical page %d...\n", r.ProcessName, r.LogicalPage)
	if r.Hit {
		fmt.Fprintf(b, "- Page table lookup -> logical page %d is in physical frame %d [HIT]\n",
			r.LogicalPage, r.Frame)
		return
	}

	fmt.Fprintf(b, "- Page table lookup -> logical page %d is NOT IN RAM!\n\n", r.LogicalPage)
	fmt.Fprintf(b, "[PAGE FAULT]: logical page %d is missing from RAM!\n", r.LogicalPage)

	if r.Replaced && r.Victim != nil {
		algLabel := strings.ToUpper(string(r.Algorithm))
		if r.Algorithm == memory.AlgSecondChance {
			algLabel = "Second Chance"
		}
		fmt.Fprintf(b, "RAM is full. Running page replacement (%s):\n", algLabel)
		switch r.Algorithm {
		case memory.AlgSecondChance:
			for _, sc := range r.Victim.SecondChances {
				fmt.Fprintf(b, "- Second chance given (R bit 1->0): %s.\n", sc)
			}
			fmt.Fprintf(b, "- Victim with R bit 0: logical page %d of PID %d (%s).\n",
				r.Victim.LogicalPage, r.Victim.PID, r.Victim.ProcessName)
		case memory.AlgFIFO:
			fmt.Fprintf(b, "- Load order: logical page %d of PID %d (%s) was loaded first (ticket #%d).\n",
				r.Victim.LogicalPage, r.Victim.PID, r.Victim.ProcessName, r.Victim.LoadedAt)
		default:
			fmt.Fprintf(b, "- Access history: logical page %d of PID %d (%s) is the least recently used (not referenced in the last %d memory accesses).\n",
				r.Victim.LogicalPage, r.Victim.PID, r.Victim.ProcessName, r.Victim.IdleAccesses)
		}
		if r.Victim.WrittenToSwap {
			fmt.Fprintf(b, "- Evicting logical page %d of PID %d from RAM -> modified (dirty), written to swap slot %d (disk).\n",
				r.Victim.LogicalPage, r.Victim.PID, r.Victim.SwapSlot)
		} else {
			fmt.Fprintf(b, "- Evicting logical page %d of PID %d from RAM -> clean, dropped without writing (its bytes are already on disk).\n",
				r.Victim.LogicalPage, r.Victim.PID)
		}
	}
	if r.RestoredSwap {
		fmt.Fprintf(b, "- Bringing logical page %d of %s from swap (disk) into physical frame %d (dynamic RAM).\n",
			r.LogicalPage, r.ProcessName, r.Frame)
	} else {
		fmt.Fprintf(b, "- Loading logical page %d of %s into physical frame %d (dynamic RAM).\n",
			r.LogicalPage, r.ProcessName, r.Frame)
	}
	fmt.Fprintf(b, "- Page table updated: logical page %d ---> physical frame %d.\n",
		r.LogicalPage, r.Frame)
}

func pageTableResult(b *strings.Builder, r shell.PageTableResult) {
	fmt.Fprintf(b, "[PAGE TABLE: %s (PID %d)]\n", r.Process.Name, r.Process.PID)
	fmt.Fprintf(b, "Size: %s | Page: %s | Internal fragmentation: %d bytes\n",
		config.FormatSize(r.Process.Size), config.FormatSize(r.PageSize), r.InternalFrag)
	for _, pe := range r.Process.Pages {
		loc := "not loaded"
		if pe.Present {
			loc = fmt.Sprintf("frame %d", pe.Frame)
		} else if pe.InSwap {
			loc = "swap (disk)"
		}
		fmt.Fprintf(b, "Page %d | Present: %-5v | Location: %-12s | Used: %d B | R=%v M=%v | Last access: %dms\n",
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
		return "none"
	}
	if n == 1 {
		return "page 0"
	}
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf("%d", i)
	}
	return "pages " + strings.Join(parts[:n-1], ", ") + " and " + parts[n-1]
}
