package security

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

var (
	// ErrNotEncrypted is returned when attempting to decrypt an unencrypted file.
	ErrNotEncrypted = errors.New("data is not encrypted")
	// ErrAlreadyEncrypted is returned when attempting to encrypt an already encrypted file.
	ErrAlreadyEncrypted = errors.New("file is already encrypted")
	// ErrDecryptionFailed is returned when decryption fails or key is wrong.
	ErrDecryptionFailed = errors.New("decryption failed: incorrect key or corrupted data")
)

const encHeader = "ENC:"

// EncryptData encrypts plaintext with AES-256 in CTR mode using a key-derived hash.
// Output format: ENC:<16-byte-iv-hex>:<ciphertext>
func EncryptData(plaintext []byte, key string) ([]byte, error) {
	keyHash := sha256.Sum256([]byte(key))
	block, err := aes.NewCipher(keyHash[:])
	if err != nil {
		return nil, err
	}

	ivHash := sha256.Sum256([]byte("practice-os:iv:" + key))
	iv := ivHash[:aes.BlockSize]

	stream := cipher.NewCTR(block, iv)
	ciphertext := make([]byte, len(plaintext))
	stream.XORKeyStream(ciphertext, plaintext)

	var buf bytes.Buffer
	buf.WriteString(encHeader)
	buf.WriteString(hex.EncodeToString(iv))
	buf.WriteString(":")
	buf.Write(ciphertext)

	return buf.Bytes(), nil
}

// DecryptData decrypts data encrypted with EncryptData using the corresponding key.
func DecryptData(data []byte, key string) ([]byte, error) {
	if !IsEncrypted(data) {
		return nil, ErrNotEncrypted
	}

	parts := bytes.SplitN(data, []byte(":"), 3)
	if len(parts) < 3 {
		return nil, ErrDecryptionFailed
	}

	iv, err := hex.DecodeString(string(parts[1]))
	if err != nil || len(iv) != aes.BlockSize {
		return nil, ErrDecryptionFailed
	}

	ciphertext := parts[2]
	keyHash := sha256.Sum256([]byte(key))
	block, err := aes.NewCipher(keyHash[:])
	if err != nil {
		return nil, err
	}

	stream := cipher.NewCTR(block, iv)
	plaintext := make([]byte, len(ciphertext))
	stream.XORKeyStream(plaintext, ciphertext)

	return plaintext, nil
}

// IsEncrypted returns true if the data starts with the encryption marker.
func IsEncrypted(data []byte) bool {
	return bytes.HasPrefix(data, []byte(encHeader))
}

// FormatCipherPreview formats a representative hex string like "0x8F4A12B...".
func FormatCipherPreview(data []byte) string {
	raw := data
	if idx := bytes.LastIndex(data, []byte(":")); idx != -1 && idx+1 < len(data) {
		raw = data[idx+1:]
	}
	hexStr := strings.ToUpper(hex.EncodeToString(raw))
	if len(hexStr) > 8 {
		hexStr = hexStr[:8] + "..."
	}
	return "0x" + hexStr
}

// IsFileEncrypted checks if path p is marked as encrypted in the security manager.
func (m *Manager) IsFileEncrypted(p string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.encryptedFiles[CleanPath(p)]
}

// SetFileEncrypted updates the encryption status for path p.
func (m *Manager) SetFileEncrypted(p string, encrypted bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p = CleanPath(p)
	if encrypted {
		m.encryptedFiles[p] = true
	} else {
		delete(m.encryptedFiles, p)
	}
}
