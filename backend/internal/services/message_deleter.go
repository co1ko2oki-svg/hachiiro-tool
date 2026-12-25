package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"time"

	"arychi-web/backend/internal/discord/rest"
	"arychi-web/backend/internal/utils"
)

// DMChannelItem represents an open Discord DM or group DM conversation.
type DMChannelItem struct {
	ID            string `json:"id"`
	Type          int    `json:"type"`
	RecipientID   string `json:"recipientId,omitempty"`
	DisplayName   string `json:"displayName"`
	AvatarURL     string `json:"avatarUrl,omitempty"`
	LastMessageID string `json:"lastMessageId,omitempty"`
}

// DeleteJobStatus tracks live progress of the message deletion job.
type DeleteJobStatus struct {
	Running       bool   `json:"running"`
	Status        string `json:"status"` // "idle" | "scanning" | "deleting" | "completed" | "cancelled" | "error"
	Mode          string `json:"mode"`   // "user_dm" | "channel" | "all_dms"
	Target        string `json:"target"`
	CurrentTarget string `json:"currentTarget,omitempty"`
	ScannedCount  int    `json:"scannedCount"`
	FoundCount    int    `json:"foundCount"`
	DeletedCount  int    `json:"deletedCount"`
	FailedCount   int    `json:"failedCount"`
	LastDelayMs   int    `json:"lastDelayMs"`
	Message       string `json:"message,omitempty"`
	Error         string `json:"error,omitempty"`
}

type MessageDeleterManager struct {
	mu     sync.RWMutex
	status DeleteJobStatus
	cancel context.CancelFunc
}

var GlobalMessageDeleter = &MessageDeleterManager{
	status: DeleteJobStatus{Status: "idle"},
}

func (m *MessageDeleterManager) Status() DeleteJobStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

func (m *MessageDeleterManager) Stop() DeleteJobStatus {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.status.Running {
		m.status.Running = false
		m.status.Status = "cancelled"
		m.status.Message = "Đã dừng theo yêu cầu."
	}
	st := m.status
	m.mu.Unlock()
	return st
}

// ListDMChannels fetches all open DM and group DM channels for the user.
func ListDMChannels(ctx context.Context, token string) ([]DMChannelItem, error) {
	rc := rest.NewClient(token)
	raw, err := rc.Get(ctx, "/users/@me/channels", nil)
	if err != nil {
		return nil, err
	}
	var channels []struct {
		ID            string `json:"id"`
		Type          int    `json:"type"`
		Name          string `json:"name"`
		LastMessageID string `json:"last_message_id"`
		Recipients    []struct {
			ID         string  `json:"id"`
			Username   string  `json:"username"`
			GlobalName string  `json:"global_name"`
			Avatar     *string `json:"avatar"`
		} `json:"recipients"`
	}
	if err := json.Unmarshal(raw, &channels); err != nil {
		return nil, err
	}

	out := make([]DMChannelItem, 0, len(channels))
	for _, ch := range channels {
		item := DMChannelItem{
			ID:            ch.ID,
			Type:          ch.Type,
			LastMessageID: ch.LastMessageID,
		}
		if len(ch.Recipients) == 1 {
			r := ch.Recipients[0]
			item.RecipientID = r.ID
			if r.GlobalName != "" {
				item.DisplayName = fmt.Sprintf("%s (@%s)", r.GlobalName, r.Username)
			} else {
				item.DisplayName = "@" + r.Username
			}
			if r.Avatar != nil && *r.Avatar != "" {
				item.AvatarURL = fmt.Sprintf("https://cdn.discordapp.com/avatars/%s/%s.png", r.ID, *r.Avatar)
			}
		} else if ch.Name != "" {
			item.DisplayName = ch.Name
		} else if len(ch.Recipients) > 1 {
			names := make([]string, 0, len(ch.Recipients))
			for _, r := range ch.Recipients {
				names = append(names, "@"+r.Username)
			}
			item.DisplayName = "Nhóm: " + strings.Join(names, ", ")
		} else {
			item.DisplayName = "Kênh " + ch.ID
		}
		out = append(out, item)
	}
	return out, nil
}

// Start starts an asynchronous message deletion job modeled after D:\code\muti tool\modules\delete_messages.py.
func (m *MessageDeleterManager) Start(token, mode, targetID string, limit, minDelayMs, maxDelayMs int) (DeleteJobStatus, error) {
	if strings.TrimSpace(token) == "" {
		return m.Status(), fmt.Errorf("thiếu Discord Token")
	}
	if mode != "user_dm" && mode != "channel" && mode != "all_dms" {
		return m.Status(), fmt.Errorf("chế độ xóa không hợp lệ: %s", mode)
	}
	if (mode == "user_dm" || mode == "channel") && strings.TrimSpace(targetID) == "" {
		return m.Status(), fmt.Errorf("vui lòng nhập ID mục tiêu")
	}
	if minDelayMs < 0 {
		minDelayMs = 500
	}
	if maxDelayMs < minDelayMs {
		maxDelayMs = minDelayMs
	}

	m.Stop()
	ctx, cancel := context.WithCancel(context.Background())

	m.mu.Lock()
	m.cancel = cancel
	m.status = DeleteJobStatus{
		Running: true,
		Status:  "scanning",
		Mode:    mode,
		Target:  strings.TrimSpace(targetID),
		Message: "Đang kiểm tra tài khoản và chuẩn bị quét tin nhắn...",
	}
	m.mu.Unlock()

	go m.runJob(ctx, token, mode, strings.TrimSpace(targetID), limit, minDelayMs, maxDelayMs)
	return m.Status(), nil
}

func (m *MessageDeleterManager) runJob(ctx context.Context, token, mode, targetID string, limit, minDelayMs, maxDelayMs int) {
	defer func() {
		m.mu.Lock()
		m.status.Running = false
		if m.cancel != nil {
			m.cancel = nil
		}
		m.mu.Unlock()
	}()

	rc := rest.NewClient(token)
	me, err := rc.GetUserInfo(ctx)
	if err != nil || me == nil || me.ID == "" {
		m.fail("Không thể lấy thông tin tài khoản hiện tại (Token không hợp lệ hoặc hết hạn).")
		return
	}
	myID := me.ID

	type channelTarget struct {
		ID    string
		Label string
	}
	var targets []channelTarget

	switch mode {
	case "user_dm":
		chID, label, resolveErr := resolveOrCreateDM(ctx, rc, targetID)
		if resolveErr != nil {
			m.fail(resolveErr.Error())
			return
		}
		targets = append(targets, channelTarget{ID: chID, Label: label})

	case "channel":
		targets = append(targets, channelTarget{ID: targetID, Label: "Kênh " + targetID})

	case "all_dms":
		dms, listErr := ListDMChannels(ctx, token)
		if listErr != nil {
			m.fail(fmt.Sprintf("Không thể tải danh sách DMs: %v", listErr))
			return
		}
		for _, dm := range dms {
			targets = append(targets, channelTarget{ID: dm.ID, Label: dm.DisplayName})
		}
	}

	if len(targets) == 0 {
		m.mu.Lock()
		m.status.Status = "completed"
		m.status.Message = "Không tìm thấy kênh DM nào để xóa."
		m.mu.Unlock()
		return
	}

	rng := rand.New(rand.NewSource(time.Now().UnixNano()))

	for _, t := range targets {
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		m.status.Status = "scanning"
		m.status.CurrentTarget = t.Label
		m.status.Message = fmt.Sprintf("Đang quét tin nhắn của bạn trong %s...", t.Label)
		m.mu.Unlock()

		msgIDs := m.scanMyMessages(ctx, rc, t.ID, myID, limit)
		if ctx.Err() != nil {
			return
		}
		if len(msgIDs) == 0 {
			continue
		}

		m.mu.Lock()
		m.status.Status = "deleting"
		m.status.Message = fmt.Sprintf("Đang xóa %d tin nhắn trong %s...", len(msgIDs), t.Label)
		m.mu.Unlock()

		for _, mid := range msgIDs {
			if ctx.Err() != nil {
				return
			}

			waitMs := minDelayMs
			if maxDelayMs > minDelayMs {
				waitMs = minDelayMs + rng.Intn(maxDelayMs-minDelayMs+1)
			}
			m.mu.Lock()
			m.status.LastDelayMs = waitMs
			m.mu.Unlock()

			if waitMs > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Duration(waitMs) * time.Millisecond):
				}
			}

			if err := deleteSingleMessageWithRetry(ctx, rc, t.ID, mid); err == nil {
				m.mu.Lock()
				m.status.DeletedCount++
				m.mu.Unlock()
			} else {
				m.mu.Lock()
				m.status.FailedCount++
				m.mu.Unlock()
			}
		}
	}

	m.mu.Lock()
	if ctx.Err() != nil {
		m.status.Status = "cancelled"
		m.status.Message = fmt.Sprintf("Đã dừng. Đã xóa %d/%d tin nhắn.", m.status.DeletedCount, m.status.FoundCount)
	} else {
		m.status.Status = "completed"
		m.status.Message = fmt.Sprintf("Hoàn tất! Đã xóa %d/%d tin nhắn.", m.status.DeletedCount, m.status.FoundCount)
	}
	m.mu.Unlock()
	utils.QuestLogs.Success("[Deleter] %s", m.status.Message)
}

func (m *MessageDeleterManager) fail(msg string) {
	m.mu.Lock()
	m.status.Status = "error"
	m.status.Error = msg
	m.status.Message = msg
	m.mu.Unlock()
	utils.QuestLogs.Error("[Deleter] %s", msg)
}

func resolveOrCreateDM(ctx context.Context, rc *rest.Client, userID string) (string, string, error) {
	label := "User " + userID
	if rawUser, err := rc.Get(ctx, "/users/"+userID, nil); err == nil {
		var u struct {
			Username   string `json:"username"`
			GlobalName string `json:"global_name"`
		}
		if json.Unmarshal(rawUser, &u) == nil && u.Username != "" {
			if u.GlobalName != "" {
				label = fmt.Sprintf("%s (@%s)", u.GlobalName, u.Username)
			} else {
				label = "@" + u.Username
			}
		}
	}

	if rawDMs, err := rc.Get(ctx, "/users/@me/channels", nil); err == nil {
		var chs []struct {
			ID         string `json:"id"`
			Recipients []struct {
				ID string `json:"id"`
			} `json:"recipients"`
		}
		if json.Unmarshal(rawDMs, &chs) == nil {
			for _, ch := range chs {
				for _, r := range ch.Recipients {
					if r.ID == userID {
						return ch.ID, label, nil
					}
				}
			}
		}
	}

	rawCreate, err := rc.Post(ctx, "/users/@me/channels", &rest.RequestOptions{
		Body: map[string]any{"recipient_id": userID},
	})
	if err == nil {
		var created struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(rawCreate, &created) == nil && created.ID != "" {
			return created.ID, label, nil
		}
	}
	return "", "", fmt.Errorf("không thể mở kênh DM với User ID %s", userID)
}

func (m *MessageDeleterManager) scanMyMessages(ctx context.Context, rc *rest.Client, channelID, myID string, limit int) []string {
	var ids []string
	var beforeID string

	for {
		if ctx.Err() != nil {
			break
		}
		path := fmt.Sprintf("/channels/%s/messages?limit=100", channelID)
		if beforeID != "" {
			path += "&before=" + beforeID
		}
		raw, err := rc.Get(ctx, path, nil)
		if err != nil {
			break
		}
		var msgs []struct {
			ID     string `json:"id"`
			Author struct {
				ID string `json:"id"`
			} `json:"author"`
		}
		if json.Unmarshal(raw, &msgs) != nil || len(msgs) == 0 {
			break
		}

		m.mu.Lock()
		m.status.ScannedCount += len(msgs)
		for _, msg := range msgs {
			if msg.Author.ID == myID {
				ids = append(ids, msg.ID)
				m.status.FoundCount++
				if limit > 0 && len(ids) >= limit {
					m.mu.Unlock()
					return ids
				}
			}
		}
		m.mu.Unlock()

		beforeID = msgs[len(msgs)-1].ID
		if len(msgs) < 100 {
			break
		}
	}
	return ids
}

func deleteSingleMessageWithRetry(ctx context.Context, rc *rest.Client, channelID, messageID string) error {
	path := fmt.Sprintf("/channels/%s/messages/%s", channelID, messageID)
	_, err := rc.Delete(ctx, path, nil)
	if err == nil {
		return nil
	}
	var apiErr *rest.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == 429 {
		wait := 2 * time.Second
		if apiErr.RawBody != nil {
			if ra, ok := apiErr.RawBody["retry_after"].(float64); ok && ra > 0 {
				wait = time.Duration(ra*float64(time.Second)) + 250*time.Millisecond
				if wait > 15*time.Second {
					wait = 15 * time.Second
				}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		_, retryErr := rc.Delete(ctx, path, nil)
		return retryErr
	}
	return err
}
