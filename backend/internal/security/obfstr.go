package security

import (
	"crypto/sha256"
	"encoding/binary"
)

// UnmaskBytes decodes an XOR-rotated byte slice at runtime so static strings are not readable in binaries.
func UnmaskBytes(seed uint32, encoded []byte) string {
	out := make([]byte, len(encoded))
	state := seed
	for i, b := range encoded {
		state = state*1664525 + 1013904223
		keyByte := byte((state >> 16) ^ uint32(i*31))
		out[i] = b ^ keyByte
	}
	return string(out)
}

// MaskBytes encodes plaintext into an obfuscated byte slice for build-time embedding.
func MaskBytes(seed uint32, plain string) []byte {
	src := []byte(plain)
	out := make([]byte, len(src))
	state := seed
	for i, b := range src {
		state = state*1664525 + 1013904223
		keyByte := byte((state >> 16) ^ uint32(i*31))
		out[i] = b ^ keyByte
	}
	return out
}

// BinaryFingerprint derives a stable short digest of runtime configuration without leaking raw secrets.
func BinaryFingerprint(parts ...string) string {
	h := sha256.New()
	var buf [4]byte
	for i, p := range parts {
		binary.BigEndian.PutUint32(buf[:], uint32(i+1))
		h.Write(buf[:])
		h.Write([]byte(p))
	}
	sum := h.Sum(nil)
	const hexChars = "0123456789abcdef"
	out := make([]byte, 16)
	for i := 0; i < 8; i++ {
		out[i*2] = hexChars[sum[i]>>4]
		out[i*2+1] = hexChars[sum[i]&0x0f]
	}
	return string(out)
}
