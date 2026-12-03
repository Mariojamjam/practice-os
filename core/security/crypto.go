package security

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrNotEncrypted is returned when decrypting a file that is not encrypted.
	ErrNotEncrypted = errors.New("file is not encrypted")
	// ErrAlreadyEncrypted is returned when encrypting a file twice.
	ErrAlreadyEncrypted = errors.New("file is already encrypted")
	// ErrDecryptionFailed is returned when the key is wrong or the
	// ciphertext was modified; the file is left unchanged.
	ErrDecryptionFailed = errors.New("decryption failed: wrong key or tampered data")
)

// Encrypted data is laid out as
//
//	"PENC" | IV (16 bytes) | AES-256-CTR ciphertext | HMAC-SHA256 tag (32 bytes)
//
// The tag authenticates the magic, the IV and the ciphertext
// (encrypt-then-MAC), so a wrong key or a modified byte is detected before
// anything is decrypted. The cipher and MAC keys are derived from the user's
// key with SHA-256 and distinct labels; a real system would use a slow key
// derivation function such as PBKDF2 or Argon2.
const (
	encMagic = "PENC"
	tagSize  = sha256.Size
)

func deriveKeys(key string) (encKey, macKey [32]byte) {
	return sha256.Sum256([]byte("practice-os:enc:" + key)), sha256.Sum256([]byte("practice-os:mac:" + key))
}

// EncryptData encrypts plaintext under key with the given 16-byte IV. An IV
// must never be reused with the same key: CTR mode would then leak the XOR
// of the two plaintexts.
func EncryptData(plaintext []byte, key string, iv []byte) ([]byte, error) {
	if len(iv) != aes.BlockSize {
		return nil, fmt.Errorf("IV must be %d bytes", aes.BlockSize)
	}
	encKey, macKey := deriveKeys(key)
	block, err := aes.NewCipher(encKey[:])
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(encMagic)+aes.BlockSize+len(plaintext)+tagSize)
	out = append(out, encMagic...)
	out = append(out, iv...)
	ct := make([]byte, len(plaintext))
	cipher.NewCTR(block, iv).XORKeyStream(ct, plaintext)
	out = append(out, ct...)
	mac := hmac.New(sha256.New, macKey[:])
	mac.Write(out)
	return mac.Sum(out), nil
}

// DecryptData verifies and decrypts data produced by EncryptData. It
// returns ErrDecryptionFailed when the key is wrong or the data was
// modified.
func DecryptData(data []byte, key string) ([]byte, error) {
	headerLen := len(encMagic) + aes.BlockSize
	if len(data) < headerLen+tagSize || !bytes.HasPrefix(data, []byte(encMagic)) {
		return nil, ErrDecryptionFailed
	}
	encKey, macKey := deriveKeys(key)
	body, tag := data[:len(data)-tagSize], data[len(data)-tagSize:]
	mac := hmac.New(sha256.New, macKey[:])
	mac.Write(body)
	if !hmac.Equal(tag, mac.Sum(nil)) {
		return nil, ErrDecryptionFailed
	}
	block, err := aes.NewCipher(encKey[:])
	if err != nil {
		return nil, err
	}
	iv, ct := body[len(encMagic):headerLen], body[headerLen:]
	plain := make([]byte, len(ct))
	cipher.NewCTR(block, iv).XORKeyStream(plain, ct)
	return plain, nil
}

// EncryptFile replaces the content of file p with its ciphertext under key,
// with a fresh IV from the seeded source. It returns the ciphertext.
func (m *Manager) EncryptFile(p, key string) ([]byte, error) {
	n, err := m.fs.Stat(p)
	if err != nil {
		return nil, err
	}
	if n.Encrypted {
		return nil, fmt.Errorf("%s: %w", n.Path, ErrAlreadyEncrypted)
	}
	plain, err := m.fs.Read(n.Path)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, aes.BlockSize)
	for i := range iv {
		iv[i] = byte(m.rng.Uint32())
	}
	ct, err := EncryptData(plain, key, iv)
	if err != nil {
		return nil, err
	}
	if err := m.fs.ReplaceContent(n.Path, ct, true); err != nil {
		return nil, err
	}
	m.Log(fmt.Sprintf("File '%s' encrypted by '%s'", n.Path, m.session.Name))
	return ct, nil
}

// DecryptFile restores the plaintext of file p. With a wrong key the file
// is left unchanged and ErrDecryptionFailed is returned.
func (m *Manager) DecryptFile(p, key string) error {
	n, err := m.fs.Stat(p)
	if err != nil {
		return err
	}
	if !n.Encrypted {
		return fmt.Errorf("%s: %w", n.Path, ErrNotEncrypted)
	}
	ct, err := m.fs.Read(n.Path)
	if err != nil {
		return err
	}
	plain, err := DecryptData(ct, key)
	if err != nil {
		m.Log(fmt.Sprintf("Decryption of '%s' by '%s' failed: wrong key or tampered data", n.Path, m.session.Name))
		return fmt.Errorf("%s: %w", n.Path, err)
	}
	if err := m.fs.ReplaceContent(n.Path, plain, false); err != nil {
		return err
	}
	m.Log(fmt.Sprintf("File '%s' decrypted by '%s'", n.Path, m.session.Name))
	return nil
}

// FormatCipherPreview formats the start of the ciphertext like "0x8F4A12B...".
func FormatCipherPreview(data []byte) string {
	raw := data
	if headerLen := len(encMagic) + aes.BlockSize; len(data) >= headerLen {
		raw = data[headerLen:]
	}
	hexStr := strings.ToUpper(hex.EncodeToString(raw))
	if len(hexStr) > 8 {
		hexStr = hexStr[:8] + "..."
	}
	return "0x" + hexStr
}
