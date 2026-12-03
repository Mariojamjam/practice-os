package security

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"github.com/Mariojamjam/practice-os/core/fs"
	"github.com/Mariojamjam/practice-os/core/fs/alloc"
	"github.com/Mariojamjam/practice-os/core/storage/device"
)

// Signature is a byte pattern the simulated antivirus recognizes.
type Signature struct {
	Name    string
	Pattern string
}

// Signatures are matched exactly, byte for byte, like an antivirus'
// signature database. The EICAR string is the industry's harmless test
// file; the others are markers invented for the simulator, long and
// specific enough not to appear in ordinary text.
var Signatures = []Signature{
	{"EICAR-Test-File", `X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`},
	{"Sim.Ransomware.Locker", "PRACTICE-OS-SIM:RANSOMWARE:ENCRYPT-ALL-FILES"},
	{"Sim.Rootkit.SyscallHook", "PRACTICE-OS-SIM:ROOTKIT:HOOK-SYSCALL-TABLE"},
	{"Sim.Trojan.Backdoor", "PRACTICE-OS-SIM:TROJAN:OPEN-BACKDOOR"},
}

// ScanFileEntry is the integrity report for one file, or for a directory or
// metadata area that failed the check.
type ScanFileEntry struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Details string `json:"details,omitempty"`
}

// ScanReport is the outcome of a security and integrity audit scan.
type ScanReport struct {
	FilesAnalyzed int             `json:"files_analyzed"`
	Entries       []ScanFileEntry `json:"entries"`
}

// Alerts counts the entries that are not OK.
func (r ScanReport) Alerts() int {
	n := 0
	for _, e := range r.Entries {
		if e.Status != statusOK && e.Status != statusEncrypted {
			n++
		}
	}
	return n
}

const (
	statusOK        = "[OK - intact]"
	statusEncrypted = "[OK - encrypted and intact]"
	statusTampered  = "[ALERT] Block hash differs from the official record!"
	statusMalware   = "[ALERT] Malicious signature detected!"
	statusUnread    = "[ALERT] File system metadata cannot be read!"
	detailTampered  = "Possible unauthorized direct modification of the disk block."
)

// HashData returns the hex-encoded SHA-256 of data.
func HashData(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// RegisterBlock records data as the official content of block, padded with
// zeros to blockSize as the device stores it.
func (m *Manager) RegisterBlock(block int64, data []byte, blockSize int) {
	if len(data) < blockSize {
		padded := make([]byte, blockSize)
		copy(padded, data)
		data = padded
	}
	m.blockHashes[block] = HashData(data)
}

// BlockHashesCount returns the number of tracked blocks.
func (m *Manager) BlockHashesCount() int {
	return len(m.blockHashes)
}

// tracked is a device whose writes are the official ones.
type tracked struct {
	device.Device
	m *Manager
}

func (t *tracked) Write(b int64, data []byte) error {
	if err := t.Device.Write(b, data); err != nil {
		return err
	}
	t.m.RegisterBlock(b, data, t.BlockSize())
	return nil
}

// Track wraps dev so that every write through it, data and metadata alike
// (directories, inodes, the FAT), records the block's official hash. The
// file system is built on the tracked device; writes straight to dev are
// what the antivirus reports as tampering.
func (m *Manager) Track(dev device.Device) device.Device {
	return &tracked{Device: dev, m: m}
}

// intact reports whether every block in blocks still has its official
// content. Blocks never written through the tracked device are not judged.
func (m *Manager) intact(blocks []int64) (bool, error) {
	dev := m.fs.Device()
	for _, b := range blocks {
		want, ok := m.blockHashes[b]
		if !ok {
			continue
		}
		data, err := dev.Read(b)
		if err != nil {
			return false, err
		}
		if HashData(data) != want {
			return false, nil
		}
	}
	return true, nil
}

// Scan audits the subtree at p: each file's blocks (inode and data) and each
// directory's block are compared with their official hashes, and the
// content of intact files is matched against Signatures. A tampered or
// unreadable directory is reported and its contents are skipped, since
// they can no longer be trusted. Scanning "/" also checks the allocation
// table of linked allocation. The scan runs with superuser credentials.
func (m *Manager) Scan(p string) (ScanReport, error) {
	var report ScanReport
	err := m.fs.AsRoot(func() error {
		start, err := m.fs.Stat(p)
		if err != nil {
			return err
		}
		if start.Path == "/" {
			if err := m.scanReserved(&report); err != nil {
				return err
			}
		}
		return m.scanNode(start, &report)
	})
	if err != nil {
		return ScanReport{}, err
	}
	m.Log(fmt.Sprintf("Antivirus scan of '%s' by '%s': %d files, %d alerts", p, m.session.Name, report.FilesAnalyzed, report.Alerts()))
	return report, nil
}

func (m *Manager) scanReserved(report *ScanReport) error {
	res, ok := m.fs.Allocator().(alloc.Reserver)
	if !ok {
		return nil
	}
	var blocks []int64
	for b := range res.ReservedBlocks() {
		blocks = append(blocks, b)
	}
	slices.Sort(blocks)
	ok, err := m.intact(blocks)
	if err != nil {
		return err
	}
	if !ok {
		report.Entries = append(report.Entries, ScanFileEntry{Path: "[allocation table]", Status: statusTampered, Details: detailTampered})
	}
	return nil
}

// corrupt reports whether err comes from unreadable file system metadata.
func corrupt(err error) bool {
	return errors.Is(err, fs.ErrCorrupt) || errors.Is(err, alloc.ErrCorrupt)
}

func (m *Manager) scanNode(n fs.Node, report *ScanReport) error {
	if n.Kind == fs.KindFile {
		report.FilesAnalyzed++
	}
	blocks, err := m.fs.NodeBlocks(n)
	if corrupt(err) {
		report.Entries = append(report.Entries, ScanFileEntry{Path: n.Path, Status: statusUnread, Details: err.Error()})
		return nil
	}
	if err != nil {
		return err
	}
	ok, err := m.intact(blocks)
	if err != nil {
		return err
	}
	if n.Kind == fs.KindDir {
		if !ok {
			report.Entries = append(report.Entries, ScanFileEntry{Path: n.Path, Status: statusTampered, Details: detailTampered})
			return nil
		}
		children, err := m.fs.List(n.Path)
		if corrupt(err) {
			report.Entries = append(report.Entries, ScanFileEntry{Path: n.Path, Status: statusUnread, Details: err.Error()})
			return nil
		}
		if err != nil {
			return err
		}
		for _, c := range children {
			if err := m.scanNode(c, report); err != nil {
				return err
			}
		}
		return nil
	}

	entry := ScanFileEntry{Path: n.Path, Status: statusOK}
	switch {
	case !ok:
		entry.Status, entry.Details = statusTampered, detailTampered
	case n.Encrypted:
		entry.Status = statusEncrypted
	default:
		content, err := m.fs.Read(n.Path)
		if corrupt(err) {
			entry.Status, entry.Details = statusUnread, err.Error()
			break
		}
		if err != nil {
			return err
		}
		for _, sig := range Signatures {
			if bytes.Contains(content, []byte(sig.Pattern)) {
				entry.Status, entry.Details = statusMalware, "Signature: "+sig.Name+"."
				break
			}
		}
	}
	report.Entries = append(report.Entries, entry)
	return nil
}

// Tampered returns the official hash of every block that belongs to the
// file system (nodes and allocation table) but no longer holds its official
// content. Kernel work that rewrites blocks, such as compaction, uses it to
// keep the evidence with KeepEvidence.
func (m *Manager) Tampered() (map[int64]string, error) {
	out := map[int64]string{}
	var owned []int64
	if res, ok := m.fs.Allocator().(alloc.Reserver); ok {
		for b := range res.ReservedBlocks() {
			owned = append(owned, b)
		}
	}
	err := m.fs.AsRoot(func() error {
		return m.fs.Walk(func(n fs.Node) error {
			blocks, err := m.fs.NodeBlocks(n)
			owned = append(owned, blocks...)
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	for _, b := range owned {
		if ok, err := m.intact([]int64{b}); err != nil {
			return nil, err
		} else if !ok {
			out[b] = m.blockHashes[b]
		}
	}
	return out, nil
}

// KeepEvidence restores the official hashes of tampered blocks after they
// were rewritten, at the blocks they were moved to (blocks that did not
// move keep their place). Without it, rewriting a tampered block through
// the file system would make its content official.
func (m *Manager) KeepEvidence(tampered map[int64]string, moves []fs.Move) {
	to := map[int64]int64{}
	for _, mv := range moves {
		for i, from := range mv.From {
			if i < len(mv.To) {
				to[from] = mv.To[i]
			}
		}
	}
	for b, h := range tampered {
		if nb, moved := to[b]; moved {
			b = nb
		}
		m.blockHashes[b] = h
	}
}

// CorruptBlock writes badData straight to block of dev (the raw device,
// not the tracked one), simulating unauthorized tampering or bit rot.
func (m *Manager) CorruptBlock(dev device.Device, block int64, badData []byte) error {
	if err := dev.Write(block, badData); err != nil {
		return err
	}
	m.Log(fmt.Sprintf("ALERT: unauthorized direct modification of block %d", block))
	return nil
}

// CorruptFile flips the first byte of the first data block of filePath
// straight on dev (the raw device), bypassing the integrity record.
func (m *Manager) CorruptFile(f *fs.FS, dev device.Device, filePath string) (int64, error) {
	node, err := f.Stat(filePath)
	if err != nil {
		return -1, err
	}
	if node.Kind != fs.KindFile {
		return -1, fmt.Errorf("'%s' is a directory", filePath)
	}
	ino, err := f.Inode(node)
	if err != nil {
		return -1, err
	}
	blocks := f.Allocator().Blocks(ino)
	if len(blocks) == 0 {
		return -1, fmt.Errorf("file '%s' has no allocated data blocks", filePath)
	}
	target := blocks[0]
	data, err := dev.Read(target)
	if err != nil {
		return -1, err
	}
	data[0] ^= 0xFF
	if err := dev.Write(target, data); err != nil {
		return -1, err
	}
	m.Log(fmt.Sprintf("ALERT: unauthorized direct modification of block %d of '%s'", target, filePath))
	return target, nil
}
