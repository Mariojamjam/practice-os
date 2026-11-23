package memory

import (
	"fmt"
	"sort"
)

// ReservedStatusReport summarizes the reserved contiguous memory area and any
// external fragmentation detected.
type ReservedStatusReport struct {
	TotalSize       int64
	OccupiedSize    int64
	FreeSize        int64
	LargestFreeSize int64
	FreeHoleCount   int
	ExternalFrag    bool
	Segments        []ReservedSegment
}

// CompactMove records one critical process relocated during compaction.
type CompactMove struct {
	ProcessName string
	PID         int
	Size        int64
	FromStart   int64
	FromEnd     int64
	ToStart     int64
	ToEnd       int64
}

// CompactReport summarizes the outcome of reserved-area compaction.
type CompactReport struct {
	Moves  []CompactMove
	Before ReservedStatusReport
	After  ReservedStatusReport
}

func (m *Manager) allocReserved(name string, pid int, size int64) (ReservedSegment, error) {
	for i, seg := range m.reserved {
		if !seg.Occupied && seg.Size >= size {
			allocated := ReservedSegment{
				Start:       seg.Start,
				Size:        size,
				Occupied:    true,
				ProcessName: name,
				PID:         pid,
			}
			rem := seg.Size - size
			replacement := []ReservedSegment{allocated}
			if rem > 0 {
				replacement = append(replacement, ReservedSegment{
					Start: seg.Start + size,
					Size:  rem,
				})
			}
			tail := append([]ReservedSegment(nil), m.reserved[i+1:]...)
			m.reserved = append(m.reserved[:i], replacement...)
			m.reserved = append(m.reserved, tail...)
			return allocated, nil
		}
	}

	st := m.ReservedStatus()
	if st.FreeSize >= size {
		return ReservedSegment{}, fmt.Errorf(
			"%w: %d bytes livres em %d fragmentos (maior bloco contíguo: %d bytes, requisitado: %d bytes); execute compactação",
			ErrOutOfReserved, st.FreeSize, st.FreeHoleCount, st.LargestFreeSize, size,
		)
	}
	return ReservedSegment{}, fmt.Errorf(
		"%w: espaço livre total (%d bytes) menor que o requisitado (%d bytes)",
		ErrOutOfReserved, st.FreeSize, size,
	)
}

func (m *Manager) freeReserved(name string) (ReservedSegment, error) {
	idx := -1
	for i, seg := range m.reserved {
		if seg.Occupied && seg.ProcessName == name && !seg.KernelBase {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ReservedSegment{}, fmt.Errorf("%w: %s", ErrProcessNotFound, name)
	}
	freed := m.reserved[idx]
	m.reserved[idx].Occupied = false
	m.reserved[idx].ProcessName = ""
	m.reserved[idx].PID = 0
	m.coalesceReserved()
	return freed, nil
}

func (m *Manager) coalesceReserved() {
	if len(m.reserved) == 0 {
		return
	}
	sort.Slice(m.reserved, func(i, j int) bool { return m.reserved[i].Start < m.reserved[j].Start })
	out := []ReservedSegment{m.reserved[0]}
	for _, seg := range m.reserved[1:] {
		last := &out[len(out)-1]
		if !last.Occupied && !seg.Occupied && last.Start+last.Size == seg.Start {
			last.Size += seg.Size
		} else {
			out = append(out, seg)
		}
	}
	m.reserved = out
}

// ReservedStatus inspects the reserved area and reports external fragmentation.
func (m *Manager) ReservedStatus() ReservedStatusReport {
	segs := make([]ReservedSegment, len(m.reserved))
	copy(segs, m.reserved)

	var occupied, free, largest int64
	freeHoles := 0
	for _, s := range segs {
		if s.Occupied {
			occupied += s.Size
		} else {
			free += s.Size
			freeHoles++
			if s.Size > largest {
				largest = s.Size
			}
		}
	}

	return ReservedStatusReport{
		TotalSize:       m.cfg.ReservedSize,
		OccupiedSize:    occupied,
		FreeSize:        free,
		LargestFreeSize: largest,
		FreeHoleCount:   freeHoles,
		ExternalFrag:    freeHoles > 1,
		Segments:        segs,
	}
}

// CompactReserved relocates critical processes into a single contiguous region
// right after the OS base kernel, consolidating all free space into one block.
func (m *Manager) CompactReserved() CompactReport {
	before := m.ReservedStatus()

	var compacted []ReservedSegment
	var moves []CompactMove
	var cursor int64

	for _, seg := range m.reserved {
		if !seg.Occupied {
			continue
		}
		if seg.Start != cursor && !seg.KernelBase {
			moves = append(moves, CompactMove{
				ProcessName: seg.ProcessName,
				PID:         seg.PID,
				Size:        seg.Size,
				FromStart:   seg.Start,
				FromEnd:     seg.Start + seg.Size,
				ToStart:     cursor,
				ToEnd:       cursor + seg.Size,
			})
			if p, ok := m.processes[seg.ProcessName]; ok {
				p.ReservedStart = cursor
			}
		}
		seg.Start = cursor
		compacted = append(compacted, seg)
		cursor += seg.Size
	}

	if cursor < m.cfg.ReservedSize {
		compacted = append(compacted, ReservedSegment{
			Start: cursor,
			Size:  m.cfg.ReservedSize - cursor,
		})
	}
	m.reserved = compacted

	return CompactReport{
		Moves:  moves,
		Before: before,
		After:  m.ReservedStatus(),
	}
}
