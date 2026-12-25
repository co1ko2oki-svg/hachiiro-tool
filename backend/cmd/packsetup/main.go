package main

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"arychi-web/backend/internal/security"
	"arychi-web/backend/internal/setupack"
)

func mustMaskLiteral(seed uint32, raw []byte) string {
	masked := security.MaskBytes(seed, string(raw))
	parts := make([]string, len(masked))
	for i, b := range masked {
		parts[i] = fmt.Sprintf("0x%02x", b)
	}
	return strings.Join(parts, ", ")
}

func randomUint32() uint32 {
	var b [4]byte
	_, _ = io.ReadFull(rand.Reader, b[:])
	return binary.LittleEndian.Uint32(b[:])
}

func main() {
	root, err := os.Getwd()
	if err != nil {
		panic(err)
	}

	exePath := filepath.Join(root, "HachiiroTool.exe")
	exeData, err := os.ReadFile(exePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[packsetup] Lỗi đọc %s: %v\n", exePath, err)
		os.Exit(1)
	}

	entries := []setupack.BundleEntry{
		{
			RelPath: "HachiiroTool.exe",
			Data:    exeData,
			Mode:    0o755,
		},
	}

	gamesPath := filepath.Join(root, "data", "games.json")
	if gData, gErr := os.ReadFile(gamesPath); gErr == nil && len(gData) > 0 {
		entries = append(entries, setupack.BundleEntry{
			RelPath: "data/games.json",
			Data:    gData,
			Mode:    0o644,
		})
	}

	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		panic(err)
	}

	sealed, pkgHash, err := setupack.SealBundle(key, entries)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[packsetup] Lỗi đóng gói AES-256-GCM: %v\n", err)
		os.Exit(1)
	}

	setupDir := filepath.Join(root, "backend", "cmd", "setup")
	_ = os.MkdirAll(setupDir, 0o755)

	pakPath := filepath.Join(setupDir, "setup_payload.pak")
	if err := os.WriteFile(pakPath, sealed, 0o600); err != nil {
		panic(err)
	}

	s1 := randomUint32()
	s2 := randomUint32()
	genGo := fmt.Sprintf(`package main

import "arychi-web/backend/internal/security"

const (
	sealSeedA uint32 = 0x%08x
	sealSeedB uint32 = 0x%08x
)

var (
	encSetupKey = []byte{%s}
	encPkgHash  = []byte{%s}
)

func unlockSetupMaterial() ([]byte, [32]byte) {
	k := []byte(security.UnmaskBytes(sealSeedA, encSetupKey))
	hSlice := []byte(security.UnmaskBytes(sealSeedB, encPkgHash))
	var h [32]byte
	copy(h[:], hSlice)
	return k, h
}
`, s1, s2, mustMaskLiteral(s1, key), mustMaskLiteral(s2, pkgHash[:]))

	genPath := filepath.Join(setupDir, "payload_seal_gen.go")
	if err := os.WriteFile(genPath, []byte(genGo), 0o600); err != nil {
		panic(err)
	}

	fmt.Printf("[packsetup] Packed %d files into %s (%.2f MB AES-256-GCM sealed)\n",
		len(entries), pakPath, float64(len(sealed))/(1024*1024))
}
