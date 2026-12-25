package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"arychi-web/backend/internal/discord/rest"
	"arychi-web/backend/internal/utils"
)

// VanitySniperStatus represents the live state of the Vanity URL sniper.
type VanitySniperStatus struct {
	Running       bool   `json:"running"`
	Status        string `json:"status"` // "idle" | "watching" | "claimed" | "stopped" | "error"
	VanityCode    string `json:"vanityCode"`
	TargetGuildID string `json:"targetGuildId"`
	IntervalMs    int    `json:"intervalMs"`
	ChecksCount   int64  `json:"checksCount"`
	LastCheckAt   string `json:"lastCheckAt,omitempty"`
	Message       string `json:"message,omitempty"`
	LastError     string `json:"lastError,omitempty"`
}

type VanitySniperManager struct {
	mu     sync.RWMutex
	status VanitySniperStatus
	cancel context.CancelFunc
}

var GlobalVanitySniper = &VanitySniperManager{
	status: VanitySniperStatus{Status: "idle", IntervalMs: 500},
}

func (m *VanitySniperManager) Status() VanitySniperStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

func (m *VanitySniperManager) Stop() VanitySniperStatus {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.status.Running {
		m.status.Running = false
		m.status.Status = "stopped"
		m.status.Message = "Đã dừng Vanity Sniper."
	}
	st := m.status
	m.mu.Unlock()
	return st
}

// Start begins watching vanityCode and claims it on targetGuildID as soon as GET /invites/{code} returns 404.
func (m *VanitySniperManager) Start(token, targetGuildID, vanityCode string, intervalMs int) (VanitySniperStatus, error) {
	token = utils.CleanToken(token)
	targetGuildID = strings.TrimSpace(targetGuildID)
	vanityCode = strings.TrimSpace(vanityCode)
	vanityCode = strings.TrimPrefix(vanityCode, "https://")
	vanityCode = strings.TrimPrefix(vanityCode, "http://")
	vanityCode = strings.TrimPrefix(vanityCode, "discord.gg/")
	vanityCode = strings.TrimPrefix(vanityCode, "discord.com/invite/")
	vanityCode = strings.Trim(vanityCode, "/")

	if token == "" || targetGuildID == "" || vanityCode == "" {
		return m.Status(), fmt.Errorf("vui lòng nhập đủ Token, Server ID đích và Vanity Code")
	}
	if intervalMs < 250 {
		intervalMs = 250
	}

	m.Stop()
	ctx, cancel := context.WithCancel(context.Background())

	m.mu.Lock()
	m.cancel = cancel
	m.status = VanitySniperStatus{
		Running:       true,
		Status:        "watching",
		VanityCode:    vanityCode,
		TargetGuildID: targetGuildID,
		IntervalMs:    intervalMs,
		Message:       fmt.Sprintf("Đang theo dõi discord.gg/%s...", vanityCode),
	}
	m.mu.Unlock()

	go m.runLoop(ctx, token, targetGuildID, vanityCode, intervalMs)
	return m.Status(), nil
}

func (m *VanitySniperManager) runLoop(ctx context.Context, token, guildID, code string, intervalMs int) {
	defer func() {
		m.mu.Lock()
		m.status.Running = false
		if m.cancel != nil {
			m.cancel = nil
		}
		m.mu.Unlock()
	}()

	rc := rest.NewClient(token)
	ticker := time.NewTicker(time.Duration(intervalMs) * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checkCtx, checkCancel := context.WithTimeout(ctx, 5*time.Second)
			_, err := rc.Get(checkCtx, "/invites/"+code, nil)
			checkCancel()

			m.mu.Lock()
			m.status.ChecksCount++
			m.status.LastCheckAt = time.Now().Format("15:04:05")
			m.mu.Unlock()

			if err == nil {
				// Still taken
				continue
			}

			var apiErr *rest.APIError
			if errors.As(err, &apiErr) && apiErr.StatusCode == 404 {
				// Vanity is free! Claim immediately!
				claimCtx, claimCancel := context.WithTimeout(ctx, 6*time.Second)
				_, patchErr := rc.Patch(claimCtx, fmt.Sprintf("/guilds/%s/vanity-url", guildID), &rest.RequestOptions{
					Body: map[string]any{"code": code},
				})
				claimCancel()

				m.mu.Lock()
				if patchErr == nil {
					m.status.Status = "claimed"
					m.status.Message = fmt.Sprintf("ĐÃ CLAIM THÀNH CÔNG discord.gg/%s!", code)
					m.status.LastError = ""
					m.mu.Unlock()
					utils.QuestLogs.Success("[Vanity Sniper] Claimed discord.gg/%s for guild %s!", code, guildID)
					return
				}
				m.status.Status = "error"
				m.status.LastError = patchErr.Error()
				m.status.Message = "Phát hiện code trống nhưng claim thất bại: " + patchErr.Error()
				m.mu.Unlock()
				utils.QuestLogs.Error("[Vanity Sniper] Claim failed for %s: %v", code, patchErr)
				return
			}

			// Transient or 429 error -> record and pause briefly
			m.mu.Lock()
			m.status.LastError = err.Error()
			m.mu.Unlock()
		}
	}
}
