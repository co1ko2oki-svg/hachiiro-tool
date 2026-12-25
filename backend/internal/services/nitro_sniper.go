package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"arychi-web/backend/internal/discord/events"
	"arychi-web/backend/internal/discord/gateway"
	"arychi-web/backend/internal/discord/rest"
	questsvc "arychi-web/backend/internal/services/quest"
	"arychi-web/backend/internal/utils"
)

var (
	nitroGiftRegex  = regexp.MustCompile(`(?i)(?:discord\.gift/|discord(?:app)?\.com/gifts/)([A-Za-z0-9]{16,24})`)
	decorQuestRegex = regexp.MustCompile(`(?i)discord\.com/(?:quests|shop)/?([A-Za-z0-9_-]*)`)
)

// NitroSnipeRecord records one detected Nitro gift code or Discord Decor claim.
type NitroSnipeRecord struct {
	Code      string `json:"code"`
	Category  string `json:"category"` // "nitro" | "decor"
	Author    string `json:"author"`
	ChannelID string `json:"channelId,omitempty"`
	GuildID   string `json:"guildId,omitempty"`
	Status    string `json:"status"` // "claimed" | "already_redeemed" | "invalid" | "error" | "detected"
	Message   string `json:"message"`
	LatencyMs int64  `json:"latencyMs"`
	Timestamp string `json:"timestamp"`
}

// NitroSniperStatus summarizes live Nitro & Decor auto-sniper state.
type NitroSniperStatus struct {
	Running         bool               `json:"running"`
	ActiveClients   int                `json:"activeClients"`
	WebhookURL      string             `json:"webhookUrl,omitempty"`
	MessagesScanned int64              `json:"messagesScanned"`
	CodesDetected   int64              `json:"codesDetected"`
	ClaimedCount    int64              `json:"claimedCount"`
	DecorClaimed    int64              `json:"decorClaimed"`
	ServersScanned  int                `json:"serversScanned"`
	LastScanAt      string             `json:"lastScanAt,omitempty"`
	History         []NitroSnipeRecord `json:"history"`
}

type NitroSniperManager struct {
	mu              sync.RWMutex
	running         bool
	cancel          context.CancelFunc
	clients         []*gateway.Client
	claimerClient   *rest.Client
	webhookURL      string
	messagesScanned int64
	codesDetected   int64
	claimedCount    int64
	decorClaimed    int64
	serversScanned  int
	lastScanAt      string
	seenCodes       map[string]bool
	history         []NitroSnipeRecord
	webhookHTTP     *http.Client
}

var GlobalNitroSniper = &NitroSniperManager{
	seenCodes:   make(map[string]bool),
	webhookHTTP: &http.Client{Timeout: 6 * time.Second},
}

func (m *NitroSniperManager) Status() NitroSniperStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	histCopy := make([]NitroSnipeRecord, len(m.history))
	copy(histCopy, m.history)
	return NitroSniperStatus{
		Running:         m.running,
		ActiveClients:   len(m.clients),
		WebhookURL:      m.webhookURL,
		MessagesScanned: m.messagesScanned,
		CodesDetected:   m.codesDetected,
		ClaimedCount:    m.claimedCount,
		DecorClaimed:    m.decorClaimed,
		ServersScanned:  m.serversScanned,
		LastScanAt:      m.lastScanAt,
		History:         histCopy,
	}
}

func (m *NitroSniperManager) Stop() NitroSniperStatus {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	clients := m.clients
	m.clients = nil
	m.running = false
	m.mu.Unlock()

	for _, c := range clients {
		if c != nil {
			_ = c.Close()
		}
	}
	utils.QuestLogs.Info("[Nitro & Decor Sniper] Đã dừng quét server.")
	return m.Status()
}

// Start connects Gateway listeners across tokens, continuously scans servers for Nitro & Decor rewards,
// auto-claims them, and dispatches alerts to the configured Discord Webhook URL.
func (m *NitroSniperManager) Start(claimToken string, listenTokens []string, webhookURL string) (NitroSniperStatus, error) {
	claimToken = utils.CleanToken(claimToken)
	if claimToken == "" {
		return m.Status(), fmt.Errorf("thiếu Claimer Token")
	}

	m.Stop()

	unique := make([]string, 0, len(listenTokens)+1)
	seenTok := map[string]bool{}
	addTok := func(t string) {
		ct := utils.CleanToken(t)
		if ct != "" && !seenTok[ct] {
			seenTok[ct] = true
			unique = append(unique, ct)
		}
	}
	addTok(claimToken)
	for _, t := range listenTokens {
		addTok(t)
	}

	claimer := rest.NewClient(claimToken)
	clients := make([]*gateway.Client, 0, len(unique))
	restClients := make([]*rest.Client, 0, len(unique))
	for _, tok := range unique {
		rc := claimer
		if tok != claimToken {
			rc = rest.NewClient(tok)
		}
		restClients = append(restClients, rc)

		gw := gateway.NewClient(gateway.ClientOptions{
			Token:  tok,
			Logger: utils.QuestLogs,
		})
		gw.OnMessageCreate(func(msg events.MessageCreateEvent) {
			m.handleMessage(claimer, msg)
		})
		gw.StartAsync()
		clients = append(clients, gw)
	}

	ctx, cancel := context.WithCancel(context.Background())

	m.mu.Lock()
	m.cancel = cancel
	m.claimerClient = claimer
	m.clients = clients
	m.webhookURL = strings.TrimSpace(webhookURL)
	m.running = true
	m.lastScanAt = time.Now().Format("15:04:05")
	m.mu.Unlock()

	go m.continuousDecorAndServerLoop(ctx, claimer, restClients)

	utils.QuestLogs.Success("[Nitro & Decor Sniper] Đang quét liên tục %d tài khoản (Webhook: %v).", len(clients), m.webhookURL != "")
	return m.Status(), nil
}

func (m *NitroSniperManager) continuousDecorAndServerLoop(ctx context.Context, claimer *rest.Client, clients []*rest.Client) {
	scan := func() {
		totalGuilds := 0
		for _, rc := range clients {
			if ctx.Err() != nil {
				return
			}
			if rawGuilds, err := rc.Get(ctx, "/users/@me/guilds", nil); err == nil {
				var gs []struct {
					ID string `json:"id"`
				}
				if json.Unmarshal(rawGuilds, &gs) == nil {
					totalGuilds += len(gs)
				}
			}

			// Auto-claim any completed Discord Decor / Orbs quest rewards across tokens.
			rawQuests, err := rc.Get(ctx, "/quests/@me", nil)
			if err != nil {
				continue
			}
			var allResp questsvc.AllQuestsResponse
			if json.Unmarshal(rawQuests, &allResp) != nil {
				continue
			}
			qm := questsvc.FromResponse(ctx, rc, allResp, false)
			for _, q := range qm.FilterQuestsValidToRedeem() {
				rewardName := ""
				cfg := q.Config()
				if len(cfg.RewardsConfig.Rewards) > 0 {
					rewardName = cfg.RewardsConfig.Rewards[0].Messages.Name
					if rewardName == "" {
						rewardName = cfg.RewardsConfig.Rewards[0].Name
					}
				}
				lowerReward := strings.ToLower(rewardName)
				isDecorOrNitro := strings.Contains(lowerReward, "decor") ||
					strings.Contains(lowerReward, "avatar") ||
					strings.Contains(lowerReward, "collectible") ||
					strings.Contains(lowerReward, "frame") ||
					strings.Contains(lowerReward, "nitro") ||
					strings.Contains(lowerReward, "orb") ||
					rewardName != ""
				if !isDecorOrNitro {
					continue
				}

				start := time.Now()
				claimErr := qm.RedeemQuest(ctx, q, 0, nil)
				latency := time.Since(start).Milliseconds()

				rec := NitroSnipeRecord{
					Code:      q.ID(),
					Category:  "decor",
					Author:    cfg.Messages.QuestName,
					LatencyMs: latency,
					Timestamp: time.Now().Format("15:04:05"),
				}
				if claimErr == nil {
					rec.Status = "claimed"
					rec.Message = "Auto-Claim Decor/Quest: " + rewardName
					m.mu.Lock()
					m.decorClaimed++
					m.claimedCount++
					m.codesDetected++
					m.mu.Unlock()
					m.recordAndNotify(rec)
				}
			}
		}

		m.mu.Lock()
		m.serversScanned = totalGuilds
		m.lastScanAt = time.Now().Format("15:04:05")
		m.mu.Unlock()
	}

	scan()
	ticker := time.NewTicker(45 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			scan()
		}
	}
}

func (m *NitroSniperManager) handleMessage(claimer *rest.Client, msg events.MessageCreateEvent) {
	m.mu.Lock()
	m.messagesScanned++
	m.mu.Unlock()

	if msg.Content == "" {
		return
	}
	matches := nitroGiftRegex.FindAllStringSubmatch(msg.Content, -1)
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		code := match[1]

		m.mu.Lock()
		if m.seenCodes[code] {
			m.mu.Unlock()
			continue
		}
		m.seenCodes[code] = true
		m.codesDetected++
		m.mu.Unlock()

		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		_, err := claimer.Post(ctx, fmt.Sprintf("/entitlements/gift-codes/%s/redeem", code), &rest.RequestOptions{
			Body: map[string]any{"channel_id": msg.ChannelID},
		})
		cancel()
		latency := time.Since(start).Milliseconds()

		rec := NitroSnipeRecord{
			Code:      code,
			Category:  "nitro",
			Author:    msg.Author.Tag(),
			ChannelID: msg.ChannelID,
			GuildID:   msg.GuildID,
			LatencyMs: latency,
			Timestamp: time.Now().Format("15:04:05"),
		}
		if err == nil {
			rec.Status = "claimed"
			rec.Message = "Nhận thành công Discord Nitro Gift!"
			m.mu.Lock()
			m.claimedCount++
			m.mu.Unlock()
			utils.QuestLogs.Success("[Nitro Sniper] CLAIMED %s (%dms) từ %s", code, latency, rec.Author)
		} else {
			errStr := err.Error()
			low := strings.ToLower(errStr)
			if strings.Contains(low, "already") || strings.Contains(low, "redeemed") {
				rec.Status = "already_redeemed"
				rec.Message = "Mã đã có người nhận trước"
			} else if strings.Contains(low, "unknown gift") || strings.Contains(low, "404") {
				rec.Status = "invalid"
				rec.Message = "Mã không tồn tại hoặc hết hạn"
			} else {
				rec.Status = "error"
				rec.Message = errStr
			}
			utils.QuestLogs.Warn("[Nitro Sniper] %s (%dms): %s", code, latency, rec.Message)
		}
		m.recordAndNotify(rec)
	}

	if dMatches := decorQuestRegex.FindAllStringSubmatch(msg.Content, -1); len(dMatches) > 0 {
		for _, dm := range dMatches {
			key := "decor:" + dm[0]
			m.mu.Lock()
			seen := m.seenCodes[key]
			if !seen {
				m.seenCodes[key] = true
				m.codesDetected++
			}
			m.mu.Unlock()
			if seen {
				continue
			}
			rec := NitroSnipeRecord{
				Code:      dm[0],
				Category:  "decor",
				Author:    msg.Author.Tag(),
				ChannelID: msg.ChannelID,
				GuildID:   msg.GuildID,
				Status:    "detected",
				Message:   "Phát hiện link Decor / Quest drop trong server",
				Timestamp: time.Now().Format("15:04:05"),
			}
			m.recordAndNotify(rec)
		}
	}
}

func (m *NitroSniperManager) recordAndNotify(rec NitroSnipeRecord) {
	m.mu.Lock()
	m.history = append([]NitroSnipeRecord{rec}, m.history...)
	if len(m.history) > 60 {
		m.history = m.history[:60]
	}
	webhookURL := m.webhookURL
	m.mu.Unlock()

	if webhookURL != "" && (rec.Status == "claimed" || rec.Status == "detected") {
		m.sendWebhook(webhookURL, rec)
	}
}

func (m *NitroSniperManager) sendWebhook(webhookURL string, rec NitroSnipeRecord) {
	color := 0x10b981
	title := "Nitro Gift Claimed"
	if rec.Category == "decor" {
		color = 0x22d3ee
		if rec.Status == "claimed" {
			title = "Discord Decor Claimed"
		} else {
			title = "Discord Decor / Quest Detected"
		}
	} else if rec.Status != "claimed" {
		color = 0xf59e0b
		title = "Nitro Gift Detected"
	}

	payload := map[string]any{
		"embeds": []map[string]any{{
			"title": title,
			"color": color,
			"fields": []map[string]any{
				{"name": "Loại", "value": strings.ToUpper(rec.Category), "inline": true},
				{"name": "Trạng thái", "value": rec.Status, "inline": true},
				{"name": "Mã / Link", "value": "`" + rec.Code + "`", "inline": false},
				{"name": "Nguồn", "value": rec.Author, "inline": true},
				{"name": "Chi tiết", "value": rec.Message, "inline": false},
			},
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		}},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	go func() {
		resp, err := m.webhookHTTP.Post(webhookURL, "application/json", bytes.NewReader(raw))
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}()
}
