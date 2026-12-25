package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"arychi-web/backend/internal/utils"
)

// AppVersion is overridden at release build time with -ldflags.
var AppVersion = "2.0.0"

const (
	GitHubRepo       = "co1ko2oki-svg/hachiiro-tool"
	githubReleaseAPI = "https://api.github.com/repos/" + GitHubRepo + "/releases/latest"
	githubRawJSON    = "https://raw.githubusercontent.com/" + GitHubRepo + "/main/release.json"
	maxUpdateBytes   = 128 << 20 // 128 MB hard safety ceiling
)

var sha256NoteRegex = regexp.MustCompile(`(?i)sha256[:\s=]+([a-f0-9]{64})`)

type UpdateCheckResult struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	UpdateAvailable bool   `json:"updateAvailable"`
	RepoURL         string `json:"repoUrl"`
	ReleaseURL      string `json:"releaseUrl,omitempty"`
	DownloadURL     string `json:"downloadUrl,omitempty"`
	ExpectedSHA256  string `json:"sha256,omitempty"`
	Notes           string `json:"notes,omitempty"`
	CheckedAt       string `json:"checkedAt"`
	Error           string `json:"error,omitempty"`
}

func isAllowedUpdateHost(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "github.com",
		"api.github.com",
		"raw.githubusercontent.com",
		"objects.githubusercontent.com",
		"release-assets.githubusercontent.com":
		return true
	}
	return strings.HasSuffix(host, ".githubusercontent.com")
}

// CompareSemver returns -1 if a < b, 0 if a == b, 1 if a > b.
func CompareSemver(a, b string) int {
	parse := func(v string) [3]int {
		v = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(v), "v"))
		if idx := strings.IndexAny(v, "-+"); idx >= 0 {
			v = v[:idx]
		}
		parts := strings.Split(v, ".")
		var nums [3]int
		for i := 0; i < 3 && i < len(parts); i++ {
			n, _ := strconv.Atoi(strings.TrimSpace(parts[i]))
			nums[i] = n
		}
		return nums
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

var updaterHTTPClient = &http.Client{
	Timeout: 20 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 6 {
			return errors.New("too many redirects")
		}
		if !isAllowedUpdateHost(req.URL.String()) {
			return fmt.Errorf("blocked untrusted redirect host: %s", req.URL.Hostname())
		}
		return nil
	},
}

// CheckForGitHubUpdate queries the GitHub Releases API (with raw release.json fallback) for newer versions.
func CheckForGitHubUpdate(ctx context.Context) UpdateCheckResult {
	res := UpdateCheckResult{
		CurrentVersion: AppVersion,
		LatestVersion:  AppVersion,
		RepoURL:        "https://github.com/" + GitHubRepo,
		CheckedAt:      time.Now().Format("15:04:05"),
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubReleaseAPI, nil)
	if err == nil {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "HachiiroTool-Updater/"+AppVersion)
		resp, doErr := updaterHTTPClient.Do(req)
		if doErr == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var rel struct {
					TagName string `json:"tag_name"`
					HTMLURL string `json:"html_url"`
					Body    string `json:"body"`
					Assets  []struct {
						Name               string `json:"name"`
						BrowserDownloadURL string `json:"browser_download_url"`
					} `json:"assets"`
				}
				if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel) == nil && rel.TagName != "" {
					res.LatestVersion = strings.TrimPrefix(rel.TagName, "v")
					res.ReleaseURL = rel.HTMLURL
					res.Notes = strings.TrimSpace(rel.Body)
					if m := sha256NoteRegex.FindStringSubmatch(rel.Body); len(m) >= 2 {
						res.ExpectedSHA256 = strings.ToLower(m[1])
					}
					for _, asset := range rel.Assets {
						low := strings.ToLower(asset.Name)
						if low == "hachiirotool.exe" {
							res.DownloadURL = asset.BrowserDownloadURL
							break
						}
						if strings.HasSuffix(low, ".exe") && res.DownloadURL == "" {
							res.DownloadURL = asset.BrowserDownloadURL
						}
					}
					res.UpdateAvailable = CompareSemver(AppVersion, res.LatestVersion) < 0 && res.DownloadURL != ""
					return res
				}
			}
		}
	}

	// Fallback: raw release.json on main branch.
	rawReq, err := http.NewRequestWithContext(ctx, http.MethodGet, githubRawJSON, nil)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	rawReq.Header.Set("User-Agent", "HachiiroTool-Updater/"+AppVersion)
	rawResp, err := updaterHTTPClient.Do(rawReq)
	if err != nil {
		res.Error = "Không thể kết nối GitHub: " + err.Error()
		return res
	}
	defer rawResp.Body.Close()

	if rawResp.StatusCode != http.StatusOK {
		// Repo exists cleanly even when no releases/tags are published yet.
		return res
	}

	var manifest struct {
		Version     string `json:"version"`
		DownloadURL string `json:"downloadUrl"`
		ReleaseURL  string `json:"releaseUrl"`
		SHA256      string `json:"sha256"`
		Notes       string `json:"notes"`
	}
	if json.NewDecoder(io.LimitReader(rawResp.Body, 256<<10)).Decode(&manifest) == nil && manifest.Version != "" {
		res.LatestVersion = strings.TrimPrefix(manifest.Version, "v")
		res.DownloadURL = manifest.DownloadURL
		res.ReleaseURL = manifest.ReleaseURL
		if res.ReleaseURL == "" {
			res.ReleaseURL = res.RepoURL + "/releases"
		}
		res.ExpectedSHA256 = strings.ToLower(strings.TrimSpace(manifest.SHA256))
		res.Notes = manifest.Notes
		res.UpdateAvailable = CompareSemver(AppVersion, res.LatestVersion) < 0 && isAllowedUpdateHost(res.DownloadURL)
	}
	return res
}

// ApplyGitHubUpdate downloads a verified PE binary from GitHub, swaps the running executable cleanly,
// spawns the updated binary, and invokes onShutdown.
func ApplyGitHubUpdate(ctx context.Context, downloadURL, expectedSHA256 string, onShutdown func()) error {
	downloadURL = strings.TrimSpace(downloadURL)
	if !isAllowedUpdateHost(downloadURL) {
		return fmt.Errorf("URL cập nhật không hợp lệ hoặc không thuộc GitHub: %s", downloadURL)
	}

	curExe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("không xác định được đường dẫn exe hiện tại: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(curExe); err == nil {
		curExe = resolved
	}

	dlClient := &http.Client{
		Timeout:       3 * time.Minute,
		CheckRedirect: updaterHTTPClient.CheckRedirect,
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "HachiiroTool-Updater/"+AppVersion)

	resp, err := dlClient.Do(req)
	if err != nil {
		return fmt.Errorf("tải bản cập nhật thất bại: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub trả về HTTP %d khi tải bản cập nhật", resp.StatusCode)
	}

	newExe := curExe + ".new"
	oldExe := curExe + ".old"
	_ = os.Remove(newExe)

	f, err := os.OpenFile(newExe, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return fmt.Errorf("không thể ghi file cập nhật: %w", err)
	}

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(resp.Body, maxUpdateBytes))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(newExe)
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	if written < 512*1024 {
		_ = os.Remove(newExe)
		return fmt.Errorf("file tải về quá nhỏ (%d bytes), hủy cập nhật", written)
	}

	// Verify PE MZ header.
	var hdr [2]byte
	if rf, rErr := os.Open(newExe); rErr == nil {
		_, _ = io.ReadFull(rf, hdr[:])
		_ = rf.Close()
	}
	if hdr[0] != 'M' || hdr[1] != 'Z' {
		_ = os.Remove(newExe)
		return errors.New("file cập nhật không phải tệp thực thi Windows (PE) hợp lệ")
	}

	if exp := strings.ToLower(strings.TrimSpace(expectedSHA256)); exp != "" {
		actual := hex.EncodeToString(hasher.Sum(nil))
		if actual != exp {
			_ = os.Remove(newExe)
			return fmt.Errorf("sai mã SHA-256 (%s != %s), hủy cập nhật", actual[:12], exp[:12])
		}
	}

	_ = os.Remove(oldExe)
	if err := os.Rename(curExe, oldExe); err != nil {
		_ = os.Remove(newExe)
		return fmt.Errorf("không thể đổi tên file exe đang chạy: %w", err)
	}
	if err := os.Rename(newExe, curExe); err != nil {
		_ = os.Rename(oldExe, curExe)
		return fmt.Errorf("không thể thay thế bản mới: %w", err)
	}

	utils.QuestLogs.Success("[Updater] Đã tải xong bản cập nhật, đang khởi động lại...")

	cmd := exec.Command(curExe)
	cmd.Dir = filepath.Dir(curExe)
	_ = cmd.Start()

	if onShutdown != nil {
		go func() {
			time.Sleep(300 * time.Millisecond)
			onShutdown()
		}()
	}
	return nil
}

// CleanupOldUpdateArtifacts removes leftover .old / .new binaries from a prior self-update.
func CleanupOldUpdateArtifacts() {
	curExe, err := os.Executable()
	if err != nil {
		return
	}
	_ = os.Remove(curExe + ".old")
	_ = os.Remove(curExe + ".new")
}
