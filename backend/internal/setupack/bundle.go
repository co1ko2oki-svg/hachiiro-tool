package setupack

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

const (
	magicHeader = "HC2P"
	aadTag      = "HachiiroTool-Setup-v2"
)

type BundleEntry struct {
	RelPath string
	Data    []byte
	SHA256  [32]byte
	Mode    uint32
}

// SealBundle compresses, checksums, and AES-256-GCM encrypts distribution files into a tamper-proof binary blob.
func SealBundle(key []byte, entries []BundleEntry) ([]byte, [32]byte, error) {
	var zeroHash [32]byte
	if len(key) != 32 {
		return nil, zeroHash, errors.New("AES-256 key must be 32 bytes")
	}

	var plain bytes.Buffer
	_ = binary.Write(&plain, binary.LittleEndian, uint32(len(entries)))

	for _, e := range entries {
		clean := filepath.ToSlash(filepath.Clean(e.RelPath))
		if clean == "." || strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			return nil, zeroHash, fmt.Errorf("invalid bundle relative path: %q", e.RelPath)
		}
		sum := sha256.Sum256(e.Data)
		pathBytes := []byte(clean)
		_ = binary.Write(&plain, binary.LittleEndian, uint16(len(pathBytes)))
		plain.Write(pathBytes)
		_ = binary.Write(&plain, binary.LittleEndian, e.Mode)
		plain.Write(sum[:])
		_ = binary.Write(&plain, binary.LittleEndian, uint64(len(e.Data)))
		plain.Write(e.Data)
	}

	var gzBuf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	if err != nil {
		return nil, zeroHash, err
	}
	if _, err := gz.Write(plain.Bytes()); err != nil {
		_ = gz.Close()
		return nil, zeroHash, err
	}
	if err := gz.Close(); err != nil {
		return nil, zeroHash, err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, zeroHash, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, zeroHash, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, zeroHash, err
	}

	cipherBytes := gcm.Seal(nil, nonce, gzBuf.Bytes(), []byte(aadTag))

	var out bytes.Buffer
	out.Grow(len(magicHeader) + len(nonce) + len(cipherBytes))
	out.WriteString(magicHeader)
	out.Write(nonce)
	out.Write(cipherBytes)

	sealed := out.Bytes()
	return sealed, sha256.Sum256(sealed), nil
}

// OpenBundle verifies package integrity, decrypts AES-256-GCM, decompresses, and checks per-file SHA-256 hashes.
func OpenBundle(key []byte, sealed []byte, expectedPkgHash [32]byte) ([]BundleEntry, error) {
	if len(key) != 32 {
		return nil, errors.New("invalid AES-256 key length")
	}
	actualPkgHash := sha256.Sum256(sealed)
	if subtle.ConstantTimeCompare(actualPkgHash[:], expectedPkgHash[:]) != 1 {
		return nil, errors.New("gói cài đặt đã bị thay đổi hoặc hỏng toàn vẹn dữ liệu")
	}
	if len(sealed) < len(magicHeader)+12 || string(sealed[:len(magicHeader)]) != magicHeader {
		return nil, errors.New("định dạng gói cài đặt không hợp lệ")
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(sealed) < len(magicHeader)+ns+16 {
		return nil, errors.New("dữ liệu mã hóa bị cắt ngắn")
	}
	nonce := sealed[len(magicHeader) : len(magicHeader)+ns]
	ciphertext := sealed[len(magicHeader)+ns:]

	gzData, err := gcm.Open(nil, nonce, ciphertext, []byte(aadTag))
	if err != nil {
		return nil, errors.New("giải mã gói cài đặt thất bại")
	}

	gr, err := gzip.NewReader(bytes.NewReader(gzData))
	if err != nil {
		return nil, err
	}
	defer gr.Close()

	plainBytes, err := io.ReadAll(gr)
	if err != nil {
		return nil, err
	}

	r := bytes.NewReader(plainBytes)
	var count uint32
	if err := binary.Read(r, binary.LittleEndian, &count); err != nil {
		return nil, err
	}

	entries := make([]BundleEntry, 0, count)
	for i := uint32(0); i < count; i++ {
		var pathLen uint16
		if err := binary.Read(r, binary.LittleEndian, &pathLen); err != nil {
			return nil, err
		}
		pathBuf := make([]byte, pathLen)
		if _, err := io.ReadFull(r, pathBuf); err != nil {
			return nil, err
		}
		relPath := filepath.ToSlash(filepath.Clean(string(pathBuf)))
		if relPath == "." || strings.HasPrefix(relPath, "..") || filepath.IsAbs(relPath) {
			return nil, fmt.Errorf("unsafe entry path: %q", relPath)
		}

		var mode uint32
		if err := binary.Read(r, binary.LittleEndian, &mode); err != nil {
			return nil, err
		}
		var expectedFileHash [32]byte
		if _, err := io.ReadFull(r, expectedFileHash[:]); err != nil {
			return nil, err
		}
		var dataLen uint64
		if err := binary.Read(r, binary.LittleEndian, &dataLen); err != nil {
			return nil, err
		}
		data := make([]byte, dataLen)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, err
		}
		actualFileHash := sha256.Sum256(data)
		if subtle.ConstantTimeCompare(actualFileHash[:], expectedFileHash[:]) != 1 {
			return nil, fmt.Errorf("checksum mismatch on %s", relPath)
		}
		entries = append(entries, BundleEntry{
			RelPath: relPath,
			Data:    data,
			SHA256:  actualFileHash,
			Mode:    mode,
		})
	}
	return entries, nil
}
