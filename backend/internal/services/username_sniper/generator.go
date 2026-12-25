package username_sniper

import (
	"bufio"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
)

const (
	letters       = "abcdefghijklmnopqrstuvwxyz"
	digits        = "0123456789"
	alnum         = letters + digits
	maxEnumerated = 20_000_000
)

var semi3cPatterns = []string{"A_AA", "AA_A", "_AAA", "AAA_", "A.AA", "AA.A"}

type UsernameSet struct {
	Mode  string `json:"mode"`
	Title string `json:"title"`
	Desc  string `json:"desc"`
}

var UsernameSets = []UsernameSet{
	{"4l", "4 Letters", "Tất cả tên 4 chữ cái (aaaa ... zzzz)"},
	{"3l", "3 Letters", "Tất cả tên 3 chữ cái (aaa ... zzz)"},
	{"4c", "4 Characters", "4 ký tự chữ + số"},
	{"3c", "3 Characters", "3 ký tự chữ + số"},
	{"3n", "3 Numbers", "000 ... 999"},
	{"4n", "4 Numbers", "0000 ... 9999"},
	{"5n", "5 Numbers", "00000 ... 99999"},
	{"semi3c", "Semi 3c", "3 chữ/số + dấu . hoặc _"},
	{"semi3l", "Semi 3l", "3 chữ + dấu . hoặc _"},
	{"list", "Custom List", "Danh sách tên tùy chỉnh bạn nhập"},
}

// IsValidDiscordUsername checks Discord handle rules (2-32 chars, a-z 0-9 _ ., no edge dot, no '..').
func IsValidDiscordUsername(s string) bool {
	if len(s) < 2 || len(s) > 32 {
		return false
	}
	if s[0] == '.' || s[len(s)-1] == '.' || strings.Contains(s, "..") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

func patternPools(pattern, letterPool string) []string {
	pools := make([]string, 0, len(pattern))
	for _, ch := range pattern {
		switch ch {
		case 'L':
			pools = append(pools, letterPool)
		case 'N':
			pools = append(pools, digits)
		case 'A':
			pools = append(pools, letterPool+digits)
		case 'X':
			pools = append(pools, letterPool+digits+"_.")
		default:
			pools = append(pools, string(ch))
		}
	}
	return pools
}

func fixedPools(mode, charset string) []string {
	repeat := func(n int, pool string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = pool
		}
		return out
	}
	switch mode {
	case "3l":
		return repeat(3, charset)
	case "4l":
		return repeat(4, charset)
	case "3c":
		return repeat(3, alnum)
	case "4c":
		return repeat(4, alnum)
	case "3n":
		return repeat(3, digits)
	case "4n":
		return repeat(4, digits)
	case "5n":
		return repeat(5, digits)
	}
	return nil
}

func modePoolSets(cfg *Config) ([][]string, error) {
	if p := fixedPools(cfg.Mode, cfg.Charset); p != nil {
		return [][]string{p}, nil
	}
	var patterns []string
	switch cfg.Mode {
	case "semi3c":
		patterns = semi3cPatterns
	case "semi3l":
		patterns = cfg.Semi3L.Patterns
	default:
		return nil, fmt.Errorf("mode không hỗ trợ: %s", cfg.Mode)
	}
	sets := make([][]string, 0, len(patterns))
	for _, p := range patterns {
		sets = append(sets, patternPools(p, cfg.Semi3L.Letters))
	}
	return sets, nil
}

func enumerate(pools []string, emit func(string)) {
	idx := make([]int, len(pools))
	buf := make([]byte, len(pools))
	for {
		for i, p := range pools {
			buf[i] = p[idx[i]]
		}
		emit(string(buf))
		pos := len(pools) - 1
		for ; pos >= 0; pos-- {
			idx[pos]++
			if idx[pos] < len(pools[pos]) {
				break
			}
			idx[pos] = 0
		}
		if pos < 0 {
			return
		}
	}
}

func loadUsernameList(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		s := strings.ToLower(strings.TrimSpace(sc.Text()))
		if s == "" || strings.HasPrefix(s, "#") || !IsValidDiscordUsername(s) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// BuildTargets returns de-duplicated candidate usernames minus already-checked names.
func BuildTargets(cfg *Config, listPath string, checked map[string]struct{}) (targets []string, total int, err error) {
	seen := make(map[string]struct{}, 1024)
	add := func(s string) {
		total++
		if !IsValidDiscordUsername(s) {
			return
		}
		if _, ok := checked[s]; ok {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		targets = append(targets, s)
	}

	if cfg.Mode == "list" {
		for _, s := range loadUsernameList(listPath) {
			add(s)
		}
		return truncateTargets(targets, cfg.MaxNames), total, nil
	}

	sets, err := modePoolSets(cfg)
	if err != nil {
		return nil, 0, err
	}
	space := 0
	for _, pools := range sets {
		n := 1
		for _, p := range pools {
			n *= len(p)
		}
		space += n
	}
	if space > maxEnumerated {
		return nil, 0, fmt.Errorf("không gian tên quá lớn (%d > %d)", space, maxEnumerated)
	}
	targets = make([]string, 0, min(space, 65536))
	for _, pools := range sets {
		enumerate(pools, add)
	}
	if cfg.Generation != "sequential" {
		rand.Shuffle(len(targets), func(i, j int) { targets[i], targets[j] = targets[j], targets[i] })
	}
	return truncateTargets(targets, cfg.MaxNames), total, nil
}

func truncateTargets(targets []string, maxNames int) []string {
	if maxNames > 0 && len(targets) > maxNames {
		return targets[:maxNames]
	}
	return targets
}

func randomName(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.IntN(len(letters))]
	}
	return string(b)
}
