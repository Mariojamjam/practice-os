package memory

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// CreateProcessResult describes a newly created process (reserved or paged).
type CreateProcessResult struct {
	Process      Process
	PageSize     int64
	ReservedSeg  *ReservedSegment
	InternalFrag int64
}

// TerminateResult describes resources freed when ending a process.
type TerminateResult struct {
	Process      Process
	FreedSegment *ReservedSegment
	FreedFrames  int
	RemovedSwaps int
}

// TranslateResult is the outcome of converting a logical page (and optional
// offset) into a physical frame in dynamic RAM.
type TranslateResult struct {
	ProcessName string
	PID         int
	LogicalPage int
	Offset      int64
	PageSize    int64
	Hit         bool
	Frame       int
	Physical    int64
	InSwap      bool
}

// VictimInfo identifies the evicted page during replacement.
type VictimInfo struct {
	PID           int
	ProcessName   string
	LogicalPage   int
	Frame         int
	AgeMs         int64
	LoadedAt      int64
	IdleAccesses  int64
	SecondChances []string
	// WrittenToSwap is true when the page was dirty (or had no copy) and
	// was written to SwapSlot; a clean page is just dropped.
	WrittenToSwap bool
	SwapSlot      int64
}

// StepResult is the full execution trace of a simulated CPU memory reference.
type StepResult struct {
	ProcessName  string
	PID          int
	Instruction  string
	LogicalPage  int
	Hit          bool
	Frame        int
	Replaced     bool
	RestoredSwap bool
	Algorithm    PageAlgorithm
	Victim       *VictimInfo
	WriteAccess  bool
}

// SwapSummary lists one page currently stored in Swap.
type SwapSummary struct {
	PID         int
	ProcessName string
	LogicalPage int
	Slot        int64
}

// VirtualStatusReport summarizes dynamic RAM, page tables, swap, and stats.
type VirtualStatusReport struct {
	DynamicSize  int64
	PageSize     int64
	TotalFrames  int
	UsedFrames   int
	FreeFrames   int
	Algorithm    PageAlgorithm
	PageHits     int
	PageFaults   int
	SwapOuts     int
	SwapIns      int
	InternalFrag int64
	Frames       []FrameSlot
	Processes    []*Process
	SwapEntries  []SwapSummary
}

// PageTableReport returns all page entries for a single normal process.
type PageTableReport struct {
	Process      Process
	PageSize     int64
	InternalFrag int64
	ClockMs      int64
}

// CreateProcess registers a process of type critical (contiguous in reserved
// RAM) or normal (demand-paged in virtual memory).
func (m *Manager) CreateProcess(name string, procType ProcessType, size int64) (CreateProcessResult, error) {
	if name == "" {
		return CreateProcessResult{}, fmt.Errorf("%w: process name cannot be empty", ErrInvalidType)
	}
	if _, exists := m.processes[name]; exists {
		return CreateProcessResult{}, fmt.Errorf("%w: %s", ErrProcessExists, name)
	}
	if size <= 0 {
		return CreateProcessResult{}, fmt.Errorf("%w: size must be positive", ErrInvalidSize)
	}
	if procType == "" {
		procType = TypeNormal
	}
	if procType != TypeCritical && procType != TypeNormal {
		return CreateProcessResult{}, fmt.Errorf("%w: %q (valid: critical, normal)", ErrInvalidType, procType)
	}

	pid := m.nextPID
	if procType == TypeCritical {
		seg, err := m.allocReserved(name, pid, size)
		if err != nil {
			return CreateProcessResult{}, err
		}
		m.nextPID++
		p := &Process{
			PID:           pid,
			Name:          name,
			Type:          TypeCritical,
			Size:          size,
			ReservedStart: seg.Start,
		}
		m.processes[name] = p
		return CreateProcessResult{
			Process:     *p,
			PageSize:    m.cfg.PageSize,
			ReservedSeg: &seg,
		}, nil
	}

	m.nextPID++
	ps := m.cfg.PageSize
	numPages := int((size + ps - 1) / ps)
	pages := make([]PageEntry, numPages)
	var internalFrag int64
	remaining := size
	for i := range pages {
		used := min(remaining, ps)
		remaining -= used
		internalFrag += ps - used
		pages[i] = PageEntry{
			LogicalPage: i,
			Frame:       -1,
			UsedBytes:   used,
		}
	}

	p := &Process{
		PID:          pid,
		Name:         name,
		Type:         TypeNormal,
		Size:         size,
		Pages:        pages,
		InternalFrag: internalFrag,
	}
	m.processes[name] = p
	return CreateProcessResult{
		Process:      *p,
		PageSize:     ps,
		InternalFrag: internalFrag,
	}, nil
}

// TerminateProcess finishes a process and releases its RAM frames/segment and swap pages.
func (m *Manager) TerminateProcess(name string) (TerminateResult, error) {
	p, ok := m.processes[name]
	if !ok {
		return TerminateResult{}, fmt.Errorf("%w: %s", ErrProcessNotFound, name)
	}
	snap := *p
	delete(m.processes, name)

	if p.Type == TypeCritical {
		seg, err := m.freeReserved(name)
		if err != nil {
			return TerminateResult{}, err
		}
		return TerminateResult{
			Process:      snap,
			FreedSegment: &seg,
		}, nil
	}

	freedFrames := 0
	for _, pe := range p.Pages {
		if pe.Present && pe.Frame >= 0 && pe.Frame < len(m.frames) {
			m.frames[pe.Frame] = FrameSlot{Frame: pe.Frame}
			freedFrames++
		}
	}

	removedSwaps := 0
	prefix := fmt.Sprintf("%d:", p.PID)
	for k, e := range m.swap {
		if strings.HasPrefix(k, prefix) {
			m.swapUsed[e.Slot] = false
			delete(m.swap, k)
			removedSwaps++
		}
	}

	return TerminateResult{
		Process:      snap,
		FreedFrames:  freedFrames,
		RemovedSwaps: removedSwaps,
	}, nil
}

// TranslateAddress translates a logical page (and optional offset) of procName
// into its current physical frame in dynamic RAM without triggering paging.
func (m *Manager) TranslateAddress(procName string, logicalPage int, offset int64) (TranslateResult, error) {
	p, ok := m.processes[procName]
	if !ok {
		return TranslateResult{}, fmt.Errorf("%w: %s", ErrProcessNotFound, procName)
	}
	if p.Type != TypeNormal {
		return TranslateResult{}, fmt.Errorf("process '%s' uses contiguous reserved memory, not paging", procName)
	}
	if logicalPage < 0 || logicalPage >= len(p.Pages) {
		return TranslateResult{}, fmt.Errorf("%w: %d (valid: 0..%d)", ErrInvalidPage, logicalPage, len(p.Pages)-1)
	}
	if offset < 0 || offset >= m.cfg.PageSize {
		return TranslateResult{}, fmt.Errorf("%w: %d (valid: 0..%d)", ErrInvalidOffset, offset, m.cfg.PageSize-1)
	}

	pe := p.Pages[logicalPage]
	res := TranslateResult{
		ProcessName: p.Name,
		PID:         p.PID,
		LogicalPage: logicalPage,
		Offset:      offset,
		PageSize:    m.cfg.PageSize,
		Hit:         pe.Present,
		Frame:       pe.Frame,
		InSwap:      pe.InSwap,
	}
	if pe.Present {
		res.Physical = int64(pe.Frame)*m.cfg.PageSize + offset
	}
	return res, nil
}

// ExecuteStep simulates a CPU memory instruction on a virtual-memory process,
// resolving hits or handling page faults via swap and page replacement.
func (m *Manager) ExecuteStep(procName, instruction string, pageOverride *int) (StepResult, error) {
	p, ok := m.processes[procName]
	if !ok {
		return StepResult{}, fmt.Errorf("%w: %s", ErrProcessNotFound, procName)
	}
	if p.Type != TypeNormal {
		return StepResult{}, fmt.Errorf("process '%s' uses contiguous reserved memory, not paging", procName)
	}

	page := 0
	if pageOverride != nil {
		page = *pageOverride
	} else {
		parsed, err := ParsePageFromInstruction(instruction)
		if err != nil {
			return StepResult{}, err
		}
		page = parsed
	}

	upper := strings.ToUpper(instruction)
	writeAccess := strings.Contains(upper, "STORE") || strings.Contains(upper, "WRITE") || strings.Contains(upper, "MODIFY")
	return m.accessPage(p, page, instruction, m.clockMs+1, writeAccess)
}

// AccessPageAt performs a dynamic page reference for procName at simulated
// timestamp atMs (milliseconds), updating RAM frames, swap, and replacement
// metadata (LRU timestamp, Second Chance bit R, FIFO tick).
func (m *Manager) AccessPageAt(procName string, logicalPage int, atMs int64, writeAccess bool) (StepResult, error) {
	p, ok := m.processes[procName]
	if !ok {
		return StepResult{}, fmt.Errorf("%w: %s", ErrProcessNotFound, procName)
	}
	if p.Type != TypeNormal {
		return StepResult{}, fmt.Errorf("process '%s' uses contiguous reserved memory, not paging", procName)
	}
	return m.accessPage(p, logicalPage, fmt.Sprintf("ACCESS page %d", logicalPage), atMs, writeAccess)
}

func (m *Manager) accessPage(p *Process, page int, instruction string, atMs int64, writeAccess bool) (StepResult, error) {
	if page < 0 || page >= len(p.Pages) {
		return StepResult{}, fmt.Errorf("%w: %d (valid: 0..%d)", ErrInvalidPage, page, len(p.Pages)-1)
	}

	if atMs > m.clockMs {
		m.clockMs = atMs
	}
	m.accessTick++

	pe := &p.Pages[page]
	if pe.Present {
		m.pageHits++
		pe.LastUse = m.accessTick
		pe.LastAccessMs = m.clockMs
		pe.Referenced = true
		if writeAccess {
			m.store(pe.Frame, pe)
		}
		return StepResult{
			ProcessName: p.Name,
			PID:         p.PID,
			Instruction: instruction,
			LogicalPage: page,
			Hit:         true,
			Frame:       pe.Frame,
			Algorithm:   m.cfg.Algorithm,
			WriteAccess: writeAccess,
		}, nil
	}

	// Page fault path: find a frame first (evicting if RAM is full), then
	// fill it from swap or with the page's initial image.
	freeFrame := m.findFreeFrame()
	var victim *VictimInfo
	if freeFrame < 0 {
		v, err := m.evictFrame()
		if err != nil {
			return StepResult{}, err
		}
		victim, freeFrame = &v, v.Frame
	}
	m.pageFaults++
	restored, err := m.loadPage(freeFrame, p, pe)
	if err != nil {
		return StepResult{}, err
	}
	m.bindFrame(freeFrame, p, pe)
	if writeAccess {
		m.store(freeFrame, pe)
	}
	if victim == nil {
		return StepResult{
			ProcessName:  p.Name,
			PID:          p.PID,
			Instruction:  instruction,
			LogicalPage:  page,
			Hit:          false,
			Frame:        freeFrame,
			RestoredSwap: restored,
			Algorithm:    m.cfg.Algorithm,
			WriteAccess:  writeAccess,
		}, nil
	}

	return StepResult{
		ProcessName:  p.Name,
		PID:          p.PID,
		Instruction:  instruction,
		LogicalPage:  page,
		Hit:          false,
		Frame:        freeFrame,
		Replaced:     true,
		RestoredSwap: restored,
		Algorithm:    m.cfg.Algorithm,
		Victim:       victim,
		WriteAccess:  writeAccess,
	}, nil
}

func swapKey(pid, page int) string { return fmt.Sprintf("%d:%d", pid, page) }

// loadPage fills frame with page pe of p: from its swap slot when it has
// one (a swap-in), otherwise with the page's initial image, a header naming
// it followed by zeros.
func (m *Manager) loadPage(frame int, p *Process, pe *PageEntry) (bool, error) {
	if e, ok := m.swap[swapKey(p.PID, pe.LogicalPage)]; ok {
		data, err := m.swapDev.Read(e.Slot)
		if err != nil {
			return false, err
		}
		copy(m.ram[frame], data)
		m.swapIns++
		return true, nil
	}
	clear(m.ram[frame])
	copy(m.ram[frame], fmt.Sprintf("%s page %d\n", p.Name, pe.LogicalPage))
	return false, nil
}

// store simulates a write to the page in frame: it changes the page's
// bytes and sets its dirty bit.
func (m *Manager) store(frame int, pe *PageEntry) {
	const at = 64
	copy(m.ram[frame][at:], fmt.Sprintf("written at access %d", m.accessTick))
	pe.Dirty = true
}

// ParsePageFromInstruction extracts the logical page index from an instruction
// string such as "LOAD_DATA page 2" or "STORE page 1".
func ParsePageFromInstruction(instruction string) (int, error) {
	fields := strings.Fields(instruction)
	for i := len(fields) - 1; i >= 0; i-- {
		tok := strings.Trim(fields[i], ".,;:()[]")
		if n, err := strconv.Atoi(tok); err == nil {
			return n, nil
		}
	}
	return 0, fmt.Errorf("%w: could not find logical page number in %q", ErrInvalidPage, instruction)
}

func (m *Manager) findFreeFrame() int {
	for i, f := range m.frames {
		if !f.Occupied {
			return i
		}
	}
	return -1
}

func (m *Manager) bindFrame(frame int, p *Process, pe *PageEntry) {
	m.frames[frame] = FrameSlot{
		Frame:       frame,
		Occupied:    true,
		PID:         p.PID,
		ProcessName: p.Name,
		LogicalPage: pe.LogicalPage,
	}
	pe.Frame = frame
	pe.Present = true
	pe.Referenced = true
	pe.Dirty = false // the frame now matches swap or the initial image
	pe.LoadedAt = m.accessTick
	pe.LastUse = m.accessTick
	pe.LastAccessMs = m.clockMs
}

// evictFrame frees the frame of a victim page. A dirty page, or one that
// was modified but never saved, is written to its swap slot; a clean page
// is dropped, since swap (or its initial image) already holds its bytes.
func (m *Manager) evictFrame() (VictimInfo, error) {
	var victimFrame int
	var secondChances []string

	switch m.cfg.Algorithm {
	case AlgFIFO:
		victimFrame = m.pickVictimFIFO()
	case AlgSecondChance:
		victimFrame, secondChances = m.pickVictimSecondChance()
	default: // AlgLRU
		victimFrame = m.pickVictimLRU()
	}

	slot := m.frames[victimFrame]
	victimProc := m.processes[slot.ProcessName]
	victimPage := &victimProc.Pages[slot.LogicalPage]

	info := VictimInfo{
		PID:           victimProc.PID,
		ProcessName:   victimProc.Name,
		LogicalPage:   victimPage.LogicalPage,
		Frame:         victimFrame,
		IdleAccesses:  m.accessTick - victimPage.LastUse,
		LoadedAt:      victimPage.LoadedAt,
		SecondChances: secondChances,
		SwapSlot:      -1,
	}

	if victimPage.Dirty {
		key := swapKey(victimProc.PID, victimPage.LogicalPage)
		e, ok := m.swap[key]
		if !ok {
			slot := slices.Index(m.swapUsed, false)
			if slot < 0 {
				return VictimInfo{}, fmt.Errorf("%w: %d pages", ErrSwapFull, len(m.swapUsed))
			}
			e = SwapEntry{PID: victimProc.PID, ProcessName: victimProc.Name, LogicalPage: victimPage.LogicalPage, Slot: int64(slot)}
		}
		if err := m.swapDev.Write(e.Slot, m.ram[victimFrame]); err != nil {
			return VictimInfo{}, err
		}
		m.swapUsed[e.Slot] = true
		m.swap[key] = e
		m.swapOuts++
		info.WrittenToSwap, info.SwapSlot = true, e.Slot
	}
	_, victimPage.InSwap = m.swap[swapKey(victimProc.PID, victimPage.LogicalPage)]
	victimPage.Present = false
	victimPage.Frame = -1
	victimPage.Referenced = false
	victimPage.Dirty = false
	m.frames[victimFrame] = FrameSlot{Frame: victimFrame}
	return info, nil
}

// pickVictimLRU evicts the page whose last use is the oldest in the global
// access sequence. The sequence counts every reference, whichever command
// made it, so recency never depends on how commands advance the clock.
func (m *Manager) pickVictimLRU() int {
	bestFrame := 0
	var best int64 = 1<<62 - 1
	for i, f := range m.frames {
		p := m.processes[f.ProcessName]
		pe := p.Pages[f.LogicalPage]
		if pe.LastUse < best {
			best = pe.LastUse
			bestFrame = i
		}
	}
	return bestFrame
}

func (m *Manager) pickVictimFIFO() int {
	bestFrame := 0
	var bestTick int64 = 1<<62 - 1
	for i, f := range m.frames {
		p := m.processes[f.ProcessName]
		pe := p.Pages[f.LogicalPage]
		if pe.LoadedAt < bestTick {
			bestTick = pe.LoadedAt
			bestFrame = i
		}
	}
	return bestFrame
}

func (m *Manager) pickVictimSecondChance() (int, []string) {
	n := len(m.frames)
	var spared []string
	for {
		idx := m.clockHand % n
		f := m.frames[idx]
		p := m.processes[f.ProcessName]
		pe := &p.Pages[f.LogicalPage]
		m.clockHand = (idx + 1) % n
		if pe.Referenced {
			pe.Referenced = false
			spared = append(spared, fmt.Sprintf("%s page %d (frame %d)", f.ProcessName, f.LogicalPage, idx))
			continue
		}
		return idx, spared
	}
}

// VirtualStatus returns dynamic RAM occupancy, process page tables, swap, and fragmentation.
func (m *Manager) VirtualStatus() VirtualStatusReport {
	frames := make([]FrameSlot, len(m.frames))
	copy(frames, m.frames)
	used := 0
	for _, f := range frames {
		if f.Occupied {
			used++
		}
	}

	var procs []*Process
	var totalInternal int64
	for _, p := range m.Processes() {
		if p.Type == TypeNormal {
			cp := *p
			cp.Pages = append([]PageEntry(nil), p.Pages...)
			procs = append(procs, &cp)
			totalInternal += p.InternalFrag
		}
	}

	var swaps []SwapSummary
	for _, sw := range m.swap {
		swaps = append(swaps, SwapSummary{
			PID:         sw.PID,
			ProcessName: sw.ProcessName,
			LogicalPage: sw.LogicalPage,
			Slot:        sw.Slot,
		})
	}
	sort.Slice(swaps, func(i, j int) bool {
		if swaps[i].PID != swaps[j].PID {
			return swaps[i].PID < swaps[j].PID
		}
		return swaps[i].LogicalPage < swaps[j].LogicalPage
	})

	return VirtualStatusReport{
		DynamicSize:  m.cfg.DynamicSize,
		PageSize:     m.cfg.PageSize,
		TotalFrames:  len(frames),
		UsedFrames:   used,
		FreeFrames:   len(frames) - used,
		Algorithm:    m.cfg.Algorithm,
		PageHits:     m.pageHits,
		PageFaults:   m.pageFaults,
		SwapOuts:     m.swapOuts,
		SwapIns:      m.swapIns,
		InternalFrag: totalInternal,
		Frames:       frames,
		Processes:    procs,
		SwapEntries:  swaps,
	}
}

// PageTable returns the page table details for procName.
func (m *Manager) PageTable(procName string) (PageTableReport, error) {
	p, ok := m.processes[procName]
	if !ok {
		return PageTableReport{}, fmt.Errorf("%w: %s", ErrProcessNotFound, procName)
	}
	if p.Type != TypeNormal {
		return PageTableReport{}, fmt.Errorf("process '%s' uses contiguous reserved memory, not paging", procName)
	}
	cp := *p
	cp.Pages = append([]PageEntry(nil), p.Pages...)
	return PageTableReport{
		Process:      cp,
		PageSize:     m.cfg.PageSize,
		InternalFrag: p.InternalFrag,
		ClockMs:      m.clockMs,
	}, nil
}
