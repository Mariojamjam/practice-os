package security

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/Mariojamjam/practice-os/core/fs"
	"github.com/Mariojamjam/practice-os/core/storage/device"
)

// MaliciousSignatures defines patterns recognized by the simulated antivirus.
var MaliciousSignatures = []string{
	"MALWARE",
	"EICAR",
	"VIRUS",
	"TROJAN",
	"ROOTKIT",
	"RANSOMWARE",
	"X5O!P%@AP[4\\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*",
}

// ScanFileEntry is the integrity report for one file.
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

// HashData returns the hex-encoded SHA-256 of data.
func HashData(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// RegisterBlock records the official authorized cryptographic hash of a physical block.
func (m *Manager) RegisterBlock(block int64, data []byte, blockSize int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if blockSize <= 0 || len(data) >= blockSize {
		m.blockHashes[block] = HashData(data)
		return
	}
	padded := make([]byte, blockSize)
	copy(padded, data)
	m.blockHashes[block] = HashData(padded)
}

// GetBlockHash returns the registered hash for a block.
func (m *Manager) GetBlockHash(block int64) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	h, ok := m.blockHashes[block]
	return h, ok
}

// BlockHashesCount returns the number of tracked blocks.
func (m *Manager) BlockHashesCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.blockHashes)
}

// Scan walks the file system, checking physical block integrity against official
// hash manifests, detecting tampering, scanning for malicious signatures, and verifying encryption.
func (m *Manager) Scan(f *fs.FS, dev device.Device, rootPath string) (ScanReport, error) {
	var files []fs.Node
	err := f.Walk(func(n fs.Node) error {
		if n.Kind == fs.KindFile {
			files = append(files, n)
		}
		return nil
	})
	if err != nil {
		return ScanReport{}, err
	}

	report := ScanReport{
		FilesAnalyzed: len(files),
		Entries:       make([]ScanFileEntry, 0, len(files)),
	}

	for _, file := range files {
		ino, err := f.Inode(file)
		if err != nil {
			continue
		}

		blocks := f.Allocator().Blocks(ino)
		corrupted := false

		// Check physical block integrity against registered hashes
		for _, b := range blocks {
			data, err := dev.Read(b)
			if err != nil {
				continue
			}
			currHash := HashData(data)
			regHash, exists := m.GetBlockHash(b)
			if exists && currHash != regHash {
				corrupted = true
				break
			}
		}

		if corrupted {
			report.Entries = append(report.Entries, ScanFileEntry{
				Path:    file.Path,
				Status:  "[ALERTA] Hash do bloco difere do registro oficial!",
				Details: "Possível modificação direta não autorizada no bloco do disco.",
			})
			continue
		}

		// Read file content to check for malicious signatures or encryption
		content, err := f.Read(file.Path)
		if err != nil {
			content = nil
		}

		// Scan for malicious signatures
		contentUpper := strings.ToUpper(string(content))
		hasMalware := false
		for _, sig := range MaliciousSignatures {
			if strings.Contains(contentUpper, sig) {
				hasMalware = true
				break
			}
		}

		if hasMalware {
			report.Entries = append(report.Entries, ScanFileEntry{
				Path:    file.Path,
				Status:  "[ALERTA] Assinatura maliciosa detectada!",
				Details: "Assinatura de ameaça identificada no arquivo.",
			})
			continue
		}

		// Check encryption status
		if m.IsFileEncrypted(file.Path) || IsEncrypted(content) {
			report.Entries = append(report.Entries, ScanFileEntry{
				Path:   file.Path,
				Status: "[OK - Criptografado e Íntegro]",
			})
		} else {
			report.Entries = append(report.Entries, ScanFileEntry{
				Path:   file.Path,
				Status: "[OK - Íntegro]",
			})
		}
	}

	return report, nil
}

// CorruptBlock directly modifies a block on the device without updating the official hash,
// simulating unauthorized tampering or physical bit rot.
func (m *Manager) CorruptBlock(dev device.Device, block int64, badData []byte) error {
	return dev.Write(block, badData)
}

// CorruptFile directly tampers with the first data block of a file on device,
// bypassing the file system security registrar.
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

	targetBlock := blocks[0]
	data, err := dev.Read(targetBlock)
	if err != nil {
		return -1, err
	}

	// Tamper with data: invert bytes or append bad payload
	tampered := bytes.Clone(data)
	if len(tampered) > 0 {
		tampered[0] ^= 0xFF
	} else {
		tampered = []byte("TAMPERED_UNAUTHORIZED_DATA")
	}

	if err := dev.Write(targetBlock, tampered); err != nil {
		return -1, err
	}

	m.LogAudit(fmt.Sprintf("ALERTA: Modificação direta não autorizada no bloco %d do arquivo '%s'", targetBlock, filePath))
	return targetBlock, nil
}
