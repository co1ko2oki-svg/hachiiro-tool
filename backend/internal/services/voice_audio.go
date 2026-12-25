package services

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"arychi-web/backend/internal/discord/gateway"
	"arychi-web/backend/internal/utils"
)

// VoiceAudioStatus tracks live state of the pure-Go Opus Voice Audio Player.
type VoiceAudioStatus struct {
	Playing     bool   `json:"playing"`
	Status      string `json:"status"` // "idle" | "connecting" | "playing" | "stopped" | "error"
	Source      string `json:"source"`
	GuildID     string `json:"guildId"`
	ChannelID   string `json:"channelId"`
	Loop        bool   `json:"loop"`
	FramesSent  int64  `json:"framesSent"`
	ElapsedSec  int64  `json:"elapsedSec"`
	Message     string `json:"message,omitempty"`
	LastError   string `json:"lastError,omitempty"`
}

type VoiceAudioManager struct {
	mu      sync.RWMutex
	status  VoiceAudioStatus
	cancel  context.CancelFunc
	gw      *gateway.Client
	mc      *gateway.MediaConnection
	guildID string
}

var GlobalVoiceAudio = &VoiceAudioManager{
	status: VoiceAudioStatus{Status: "idle"},
}

func (m *VoiceAudioManager) Status() VoiceAudioStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	st := m.status
	st.ElapsedSec = st.FramesSent / 50
	return st
}

// ListAudioFiles scans local folders (`videos/`, `audio/`) for playable audio/video files.
func ListAudioFiles() []string {
	files := make([]string, 0)
	exts := map[string]bool{
		".mp3": true, ".wav": true, ".ogg": true, ".opus": true,
		".m4a": true, ".flac": true, ".aac": true, ".mp4": true, ".webm": true,
	}
	for _, dir := range []string{"audio", "videos"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if exts[strings.ToLower(filepath.Ext(e.Name()))] {
				files = append(files, filepath.ToSlash(filepath.Join(dir, e.Name())))
			}
		}
	}
	return files
}

func findExecutable(names ...string) string {
	for _, n := range names {
		if _, err := os.Stat(n); err == nil {
			return n
		}
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func hideCmdWindow(cmd *exec.Cmd) {
	if runtime.GOOS == "windows" {
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	}
}

func (m *VoiceAudioManager) Stop() VoiceAudioStatus {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	gw := m.gw
	mc := m.mc
	gid := m.guildID
	m.gw = nil
	m.mc = nil
	m.status.Playing = false
	m.status.Status = "stopped"
	m.status.Message = "Đã dừng phát âm thanh."
	st := m.status
	m.mu.Unlock()

	if mc != nil {
		_ = mc.SetSpeaking(0)
		mc.Close()
	}
	if gw != nil {
		if gid != "" {
			_ = gw.UpdateVoiceState(gid, nil, false, false, false)
		}
		_ = gw.Close()
	}
	return st
}

// Play joins the target voice channel and streams real 20ms Opus RTP packets over UDP in pure Go.
func (m *VoiceAudioManager) Play(token, guildID, channelID, source string, loop bool) (VoiceAudioStatus, error) {
	token = utils.CleanToken(token)
	guildID = strings.TrimSpace(guildID)
	channelID = strings.TrimSpace(channelID)
	source = strings.TrimSpace(source)

	if token == "" || guildID == "" || channelID == "" || source == "" {
		return m.Status(), fmt.Errorf("vui lòng nhập đủ Token, Server ID, Voice Channel ID và nguồn âm thanh")
	}

	ffmpegBin := findExecutable("bin/ffmpeg.exe", "ffmpeg.exe", "ffmpeg")
	if ffmpegBin == "" {
		return m.Status(), fmt.Errorf("không tìm thấy ffmpeg.exe trong bin/ hoặc PATH")
	}

	m.Stop()
	ctx, cancel := context.WithCancel(context.Background())

	m.mu.Lock()
	m.cancel = cancel
	m.guildID = guildID
	m.status = VoiceAudioStatus{
		Playing:   true,
		Status:    "connecting",
		Source:    source,
		GuildID:   guildID,
		ChannelID: channelID,
		Loop:      loop,
		Message:   "Đang kết nối Discord Voice RTC...",
	}
	m.mu.Unlock()

	go m.runLoop(ctx, token, guildID, channelID, source, loop, ffmpegBin)
	return m.Status(), nil
}

func (m *VoiceAudioManager) runLoop(ctx context.Context, token, guildID, channelID, source string, loop bool, ffmpegBin string) {
	defer func() {
		m.mu.Lock()
		m.status.Playing = false
		if m.cancel != nil {
			m.cancel = nil
		}
		m.mu.Unlock()
	}()

	gw := gateway.NewClient(gateway.ClientOptions{
		Token:  token,
		Logger: utils.StreamLogs,
	})
	m.mu.Lock()
	m.gw = gw
	m.mu.Unlock()

	if err := gw.Connect(ctx); err != nil {
		m.fail("Lỗi đăng nhập Gateway: " + err.Error())
		return
	}

	mc, _, err := gw.JoinVoiceAndConnectMedia(ctx, guildID, channelID, false, false)
	if err != nil {
		m.fail("Lỗi kết nối Voice RTC: " + err.Error())
		_ = gw.Close()
		return
	}
	m.mu.Lock()
	m.mc = mc
	m.mu.Unlock()

	_ = mc.SetSpeaking(1)

	for {
		if ctx.Err() != nil {
			return
		}
		mediaInput := resolveAudioInput(ctx, source)
		m.mu.Lock()
		m.status.Status = "playing"
		m.status.Message = "Đang phát âm thanh vào Voice Channel..."
		m.mu.Unlock()

		playErr := streamFFmpegOpus(ctx, ffmpegBin, mediaInput, func(frame []byte) error {
			if err := mc.SendOpusFrame(frame); err != nil {
				return err
			}
			m.mu.Lock()
			m.status.FramesSent++
			m.mu.Unlock()
			return nil
		})

		if playErr != nil && ctx.Err() == nil {
			m.fail("Lỗi phát audio: " + playErr.Error())
			break
		}
		if !loop || ctx.Err() != nil {
			break
		}
	}

	// Send 5 Opus silence frames on completion
	for i := 0; i < 5; i++ {
		_ = mc.SendOpusFrame([]byte{0xF8, 0xFF, 0xFE})
		time.Sleep(20 * time.Millisecond)
	}
	_ = mc.SetSpeaking(0)
	mc.Close()
	_ = gw.UpdateVoiceState(guildID, nil, false, false, false)
	_ = gw.Close()

	m.mu.Lock()
	if m.status.Status != "error" {
		m.status.Status = "stopped"
		m.status.Message = "Đã phát xong âm thanh."
	}
	m.gw = nil
	m.mc = nil
	m.mu.Unlock()
}

func (m *VoiceAudioManager) fail(msg string) {
	m.mu.Lock()
	m.status.Playing = false
	m.status.Status = "error"
	m.status.LastError = msg
	m.status.Message = msg
	m.mu.Unlock()
	utils.StreamLogs.Error("[Voice Audio] %s", msg)
}

func resolveAudioInput(ctx context.Context, source string) string {
	low := strings.ToLower(source)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		if ytdlp := findExecutable("bin/yt-dlp.exe", "yt-dlp.exe", "yt-dlp"); ytdlp != "" {
			cmd := exec.CommandContext(ctx, ytdlp, "-f", "bestaudio", "-g", "--no-playlist", source)
			hideCmdWindow(cmd)
			if out, err := cmd.Output(); err == nil {
				line := strings.TrimSpace(strings.Split(string(out), "\n")[0])
				if line != "" {
					return line
				}
			}
		}
	}
	return source
}

// streamFFmpegOpus runs ffmpeg producing an Ogg/Opus pipe and yields each 20ms Opus packet paced cleanly.
func streamFFmpegOpus(ctx context.Context, ffmpegBin, input string, onFrame func([]byte) error) error {
	cmd := exec.CommandContext(
		ctx,
		ffmpegBin,
		"-re",
		"-i", input,
		"-vn",
		"-c:a", "libopus",
		"-ar", "48000",
		"-ac", "2",
		"-b:a", "96k",
		"-frame_duration", "20",
		"-f", "ogg",
		"pipe:1",
	)
	hideCmdWindow(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- parseOggOpusPackets(ctx, stdout, onFrame)
	}()

	parseErr := <-errCh
	waitErr := cmd.Wait()
	if parseErr != nil && parseErr != io.EOF {
		return parseErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return waitErr
}

// parseOggOpusPackets decodes OggS pages in pure Go, skips OpusHead/OpusTags, and emits Opus frames.
func parseOggOpusPackets(ctx context.Context, r io.Reader, onFrame func([]byte) error) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var packetBuf bytes.Buffer
	packetIndex := 0

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		header := make([]byte, 27)
		if _, err := io.ReadFull(br, header); err != nil {
			return err
		}
		if string(header[0:4]) != "OggS" {
			return fmt.Errorf("invalid OggS page magic")
		}
		numSegments := int(header[26])
		lacing := make([]byte, numSegments)
		if _, err := io.ReadFull(br, lacing); err != nil {
			return err
		}

		totalBody := 0
		for _, seg := range lacing {
			totalBody += int(seg)
		}
		body := make([]byte, totalBody)
		if _, err := io.ReadFull(br, body); err != nil {
			return err
		}

		offset := 0
		for _, seg := range lacing {
			segLen := int(seg)
			packetBuf.Write(body[offset : offset+segLen])
			offset += segLen
			if segLen < 255 {
				pkt := packetBuf.Bytes()
				if packetIndex >= 2 && len(pkt) > 0 {
					cp := make([]byte, len(pkt))
					copy(cp, pkt)
					if err := onFrame(cp); err != nil {
						return err
					}
				}
				packetIndex++
				packetBuf.Reset()
			}
		}
	}
}
