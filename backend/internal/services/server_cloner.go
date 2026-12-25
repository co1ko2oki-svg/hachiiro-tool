package services

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"arychi-web/backend/internal/discord/rest"
	"arychi-web/backend/internal/utils"
)

// ServerCloneStatus describes the live progress of a Go server cloning operation.
type ServerCloneStatus struct {
	Running     bool   `json:"running"`
	Status      string `json:"status"` // "idle" | "running" | "completed" | "cancelled" | "error"
	SourceID    string `json:"sourceId"`
	DestID      string `json:"destId"`
	Step        string `json:"step"`
	Done        int    `json:"done"`
	Total       int    `json:"total"`
	Message     string `json:"message,omitempty"`
	LastError   string `json:"lastError,omitempty"`
}

type ServerClonerManager struct {
	mu     sync.RWMutex
	status ServerCloneStatus
	cancel context.CancelFunc
}

var GlobalServerCloner = &ServerClonerManager{
	status: ServerCloneStatus{Status: "idle"},
}

func (m *ServerClonerManager) Status() ServerCloneStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

func (m *ServerClonerManager) Stop() ServerCloneStatus {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.status.Running {
		m.status.Running = false
		m.status.Status = "cancelled"
		m.status.Message = "Đã dừng sao chép server."
	}
	st := m.status
	m.mu.Unlock()
	return st
}

// Start clones roles, categories, channels, and emojis from sourceGuildID to destGuildID (or creates a new guild).
func (m *ServerClonerManager) Start(
	token, sourceGuildID, destGuildID, newGuildName string,
	cloneRoles, cloneChannels, cloneEmojis, clearDest bool,
) (ServerCloneStatus, error) {
	if strings.TrimSpace(token) == "" || strings.TrimSpace(sourceGuildID) == "" {
		return m.Status(), fmt.Errorf("thiếu Token hoặc Source Server ID")
	}

	m.Stop()
	ctx, cancel := context.WithCancel(context.Background())

	m.mu.Lock()
	m.cancel = cancel
	m.status = ServerCloneStatus{
		Running:  true,
		Status:   "running",
		SourceID: strings.TrimSpace(sourceGuildID),
		DestID:   strings.TrimSpace(destGuildID),
		Step:     "Khởi tạo",
		Message:  "Đang đọc cấu trúc server nguồn...",
	}
	m.mu.Unlock()

	go m.run(ctx, token, strings.TrimSpace(sourceGuildID), strings.TrimSpace(destGuildID), strings.TrimSpace(newGuildName), cloneRoles, cloneChannels, cloneEmojis, clearDest)
	return m.Status(), nil
}

func (m *ServerClonerManager) run(
	ctx context.Context,
	token, sourceID, destID, newName string,
	cloneRoles, cloneChannels, cloneEmojis, clearDest bool,
) {
	defer func() {
		m.mu.Lock()
		m.status.Running = false
		if m.cancel != nil {
			m.cancel = nil
		}
		m.mu.Unlock()
	}()

	rc := rest.NewClient(token)

	rawGuild, err := rc.Get(ctx, "/guilds/"+sourceID, nil)
	if err != nil {
		m.fail("Không thể đọc server nguồn: " + err.Error())
		return
	}
	var srcGuild struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	_ = json.Unmarshal(rawGuild, &srcGuild)

	if destID == "" {
		createName := newName
		if createName == "" {
			createName = srcGuild.Name + " (Clone)"
		}
		m.setStep("Tạo Server mới", "Đang tạo server đích: "+createName)
		rawCreated, cErr := rc.Post(ctx, "/guilds", &rest.RequestOptions{
			Body: map[string]any{"name": createName},
		})
		if cErr != nil {
			m.fail("Không thể tạo server mới: " + cErr.Error())
			return
		}
		var created struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(rawCreated, &created)
		if created.ID == "" {
			m.fail("Discord không trả về ID server mới.")
			return
		}
		destID = created.ID
		m.mu.Lock()
		m.status.DestID = destID
		m.mu.Unlock()
	}

	if clearDest {
		m.setStep("Dọn server đích", "Đang xóa kênh & role cũ trên server đích...")
		if rawCh, err := rc.Get(ctx, "/guilds/"+destID+"/channels", nil); err == nil {
			var chs []struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(rawCh, &chs) == nil {
				for _, ch := range chs {
					if ctx.Err() != nil {
						return
					}
					_, _ = rc.Delete(ctx, "/channels/"+ch.ID, nil)
					time.Sleep(250 * time.Millisecond)
				}
			}
		}
		if rawRoles, err := rc.Get(ctx, "/guilds/"+destID+"/roles", nil); err == nil {
			var roles []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Managed bool   `json:"managed"`
			}
			if json.Unmarshal(rawRoles, &roles) == nil {
				for _, r := range roles {
					if ctx.Err() != nil {
						return
					}
					if r.ID == destID || r.Name == "@everyone" || r.Managed {
						continue
					}
					_, _ = rc.Delete(ctx, "/guilds/"+destID+"/roles/"+r.ID, nil)
					time.Sleep(250 * time.Millisecond)
				}
			}
		}
	}

	type roleDTO struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Color       int    `json:"color"`
		Hoist       bool   `json:"hoist"`
		Permissions string `json:"permissions"`
		Mentionable bool   `json:"mentionable"`
		Position    int    `json:"position"`
		Managed     bool   `json:"managed"`
	}
	type channelDTO struct {
		ID                   string `json:"id"`
		Name                 string `json:"name"`
		Type                 int    `json:"type"`
		Position             int    `json:"position"`
		Topic                string `json:"topic"`
		NSFW                 bool   `json:"nsfw"`
		Bitrate              int    `json:"bitrate"`
		UserLimit            int    `json:"user_limit"`
		RateLimitPerUser     int    `json:"rate_limit_per_user"`
		ParentID             string `json:"parent_id"`
		PermissionOverwrites []struct {
			ID    string `json:"id"`
			Type  int    `json:"type"`
			Allow string `json:"allow"`
			Deny  string `json:"deny"`
		} `json:"permission_overwrites"`
	}
	type emojiDTO struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Animated bool   `json:"animated"`
	}

	var srcRoles []roleDTO
	var srcChannels []channelDTO
	var srcEmojis []emojiDTO

	if cloneRoles {
		if raw, err := rc.Get(ctx, "/guilds/"+sourceID+"/roles", nil); err == nil {
			_ = json.Unmarshal(raw, &srcRoles)
		}
	}
	if cloneChannels {
		if raw, err := rc.Get(ctx, "/guilds/"+sourceID+"/channels", nil); err == nil {
			_ = json.Unmarshal(raw, &srcChannels)
		}
	}
	if cloneEmojis {
		if raw, err := rc.Get(ctx, "/guilds/"+sourceID+"/emojis", nil); err == nil {
			_ = json.Unmarshal(raw, &srcEmojis)
		}
	}

	totalSteps := len(srcRoles) + len(srcChannels) + len(srcEmojis)
	m.mu.Lock()
	m.status.Total = totalSteps
	m.mu.Unlock()

	roleMap := map[string]string{sourceID: destID}

	if cloneRoles && len(srcRoles) > 0 {
		m.setStep("Sao chép Roles", "Đang tạo lại các vai trò...")
		sort.Slice(srcRoles, func(i, j int) bool { return srcRoles[i].Position < srcRoles[j].Position })
		for _, r := range srcRoles {
			if ctx.Err() != nil {
				return
			}
			if r.ID == sourceID || r.Name == "@everyone" || r.Managed {
				m.incDone()
				continue
			}
			rawNew, rErr := rc.Post(ctx, "/guilds/"+destID+"/roles", &rest.RequestOptions{
				Body: map[string]any{
					"name":        r.Name,
					"permissions": r.Permissions,
					"color":       r.Color,
					"hoist":       r.Hoist,
					"mentionable": r.Mentionable,
				},
			})
			if rErr == nil {
				var created roleDTO
				if json.Unmarshal(rawNew, &created) == nil && created.ID != "" {
					roleMap[r.ID] = created.ID
				}
			}
			m.incDone()
			time.Sleep(350 * time.Millisecond)
		}
	}

	if cloneChannels && len(srcChannels) > 0 {
		m.setStep("Sao chép Channels", "Đang tạo danh mục & kênh...")
		parentMap := map[string]string{}
		sort.Slice(srcChannels, func(i, j int) bool { return srcChannels[i].Position < srcChannels[j].Position })

		mapOverwrites := func(ch channelDTO) []map[string]any {
			ows := make([]map[string]any, 0, len(ch.PermissionOverwrites))
			for _, ow := range ch.PermissionOverwrites {
				targetID := ow.ID
				if ow.Type == 0 {
					if mapped, ok := roleMap[ow.ID]; ok {
						targetID = mapped
					} else {
						continue
					}
				}
				ows = append(ows, map[string]any{
					"id":    targetID,
					"type":  ow.Type,
					"allow": ow.Allow,
					"deny":  ow.Deny,
				})
			}
			return ows
		}

		// First pass: Categories (type 4)
		for _, ch := range srcChannels {
			if ctx.Err() != nil {
				return
			}
			if ch.Type != 4 {
				continue
			}
			rawNew, cErr := rc.Post(ctx, "/guilds/"+destID+"/channels", &rest.RequestOptions{
				Body: map[string]any{
					"name":                  ch.Name,
					"type":                  4,
					"position":              ch.Position,
					"permission_overwrites": mapOverwrites(ch),
				},
			})
			if cErr == nil {
				var created channelDTO
				if json.Unmarshal(rawNew, &created) == nil && created.ID != "" {
					parentMap[ch.ID] = created.ID
				}
			}
			m.incDone()
			time.Sleep(350 * time.Millisecond)
		}

		// Second pass: All non-category channels
		for _, ch := range srcChannels {
			if ctx.Err() != nil {
				return
			}
			if ch.Type == 4 {
				continue
			}
			chType := ch.Type
			// Map unsupported/announcement types safely if needed
			payload := map[string]any{
				"name":                  ch.Name,
				"type":                  chType,
				"position":              ch.Position,
				"nsfw":                  ch.NSFW,
				"permission_overwrites": mapOverwrites(ch),
			}
			if ch.Topic != "" {
				payload["topic"] = ch.Topic
			}
			if ch.RateLimitPerUser > 0 {
				payload["rate_limit_per_user"] = ch.RateLimitPerUser
			}
			if ch.Type == 2 || ch.Type == 13 {
				if ch.Bitrate > 0 {
					payload["bitrate"] = ch.Bitrate
				}
				if ch.UserLimit > 0 {
					payload["user_limit"] = ch.UserLimit
				}
			}
			if ch.ParentID != "" {
				if mappedParent, ok := parentMap[ch.ParentID]; ok {
					payload["parent_id"] = mappedParent
				}
			}
			_, _ = rc.Post(ctx, "/guilds/"+destID+"/channels", &rest.RequestOptions{Body: payload})
			m.incDone()
			time.Sleep(350 * time.Millisecond)
		}
	}

	if cloneEmojis && len(srcEmojis) > 0 {
		m.setStep("Sao chép Emojis", "Đang tải và đăng lại emoji...")
		httpClient := &http.Client{Timeout: 10 * time.Second}
		for _, em := range srcEmojis {
			if ctx.Err() != nil {
				return
			}
			ext := "png"
			mime := "image/png"
			if em.Animated {
				ext = "gif"
				mime = "image/gif"
			}
			imgURL := fmt.Sprintf("https://cdn.discordapp.com/emojis/%s.%s", em.ID, ext)
			if resp, gErr := httpClient.Get(imgURL); gErr == nil {
				rawImg, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK && len(rawImg) > 0 {
					dataURI := fmt.Sprintf("data:%s;base64,%s", mime, base64.StdEncoding.EncodeToString(rawImg))
					_, _ = rc.Post(ctx, "/guilds/"+destID+"/emojis", &rest.RequestOptions{
						Body: map[string]any{
							"name":  em.Name,
							"image": dataURI,
						},
					})
				}
			}
			m.incDone()
			time.Sleep(600 * time.Millisecond)
		}
	}

	m.mu.Lock()
	m.status.Status = "completed"
	m.status.Step = "Hoàn tất"
	m.status.Message = fmt.Sprintf("Đã sao chép xong sang Server %s.", destID)
	m.mu.Unlock()
	utils.QuestLogs.Success("[Cloner] Cloned guild %s -> %s", sourceID, destID)
}

func (m *ServerClonerManager) setStep(step, msg string) {
	m.mu.Lock()
	m.status.Step = step
	m.status.Message = msg
	m.mu.Unlock()
}

func (m *ServerClonerManager) incDone() {
	m.mu.Lock()
	m.status.Done++
	m.mu.Unlock()
}

func (m *ServerClonerManager) fail(msg string) {
	m.mu.Lock()
	m.status.Status = "error"
	m.status.LastError = msg
	m.status.Message = msg
	m.mu.Unlock()
}
