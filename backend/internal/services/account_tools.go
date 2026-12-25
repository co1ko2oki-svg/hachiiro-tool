package services

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"arychi-web/backend/internal/discord/rest"
	"arychi-web/backend/internal/utils"
)

var (
	lyricPresenceHookMu sync.RWMutex
	lyricPresenceHook   func(token, presence, customText, emojiName string)
)

// SetLyricPresenceHook registers an optional live Gateway Op 3 updater used by Lyric & profile tools.
func SetLyricPresenceHook(fn func(token, presence, customText, emojiName string)) {
	lyricPresenceHookMu.Lock()
	lyricPresenceHook = fn
	lyricPresenceHookMu.Unlock()
}

func emitGatewayPresence(token, presence, customText, emojiName string) {
	lyricPresenceHookMu.RLock()
	fn := lyricPresenceHook
	lyricPresenceHookMu.RUnlock()
	if fn != nil {
		fn(token, presence, customText, emojiName)
	}
}

func appendProtoBytes(dst []byte, fieldNum uint64, val []byte) []byte {
	dst = binary.AppendUvarint(dst, (fieldNum<<3)|2)
	dst = binary.AppendUvarint(dst, uint64(len(val)))
	return append(dst, val...)
}

func appendProtoFixed64(dst []byte, fieldNum uint64, val uint64) []byte {
	dst = binary.AppendUvarint(dst, (fieldNum<<3)|1)
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], val)
	return append(dst, buf[:]...)
}

// EncodePreloadedStatusProto encodes Discord PreloadedUserSettings (field 11: StatusSettings)
// to base64 protobuf wire format required by PATCH /users/@me/settings-proto/1.
func EncodePreloadedStatusProto(presence, customText, emojiName string, clearCustom bool) string {
	var statusMsg []byte
	if presence != "" {
		strVal := appendProtoBytes(nil, 1, []byte(presence))
		statusMsg = appendProtoBytes(statusMsg, 1, strVal)
	}
	if clearCustom || customText != "" || emojiName != "" {
		var customMsg []byte
		if !clearCustom {
			if customText != "" {
				customMsg = appendProtoBytes(customMsg, 1, []byte(customText))
			}
			if emojiName != "" {
				customMsg = appendProtoBytes(customMsg, 3, []byte(emojiName))
			}
			customMsg = appendProtoFixed64(customMsg, 4, 0)
		}
		statusMsg = appendProtoBytes(statusMsg, 2, customMsg)
	}
	if len(statusMsg) == 0 {
		return ""
	}
	preloaded := appendProtoBytes(nil, 11, statusMsg)
	return base64.StdEncoding.EncodeToString(preloaded)
}

// CleanupJobStatus tracks progress for Leave Servers / Remove Friends / Unblock Users / Reset Account.
type CleanupJobStatus struct {
	Running   bool   `json:"running"`
	Status    string `json:"status"` // "idle" | "running" | "completed" | "cancelled" | "error"
	Action    string `json:"action"` // "leave_guilds" | "remove_friends" | "unblock_users" | "reset_account"
	Total     int    `json:"total"`
	Done      int    `json:"done"`
	Success   int    `json:"success"`
	Failed    int    `json:"failed"`
	Current   string `json:"current,omitempty"`
	Message   string `json:"message,omitempty"`
	LastError string `json:"lastError,omitempty"`
}

type AccountCleanupManager struct {
	mu     sync.RWMutex
	status CleanupJobStatus
	cancel context.CancelFunc
}

var GlobalAccountCleanup = &AccountCleanupManager{
	status: CleanupJobStatus{Status: "idle"},
}

func (m *AccountCleanupManager) Status() CleanupJobStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

func (m *AccountCleanupManager) Stop() CleanupJobStatus {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.status.Running {
		m.status.Running = false
		m.status.Status = "cancelled"
		m.status.Message = "Đã dừng tác vụ."
	}
	st := m.status
	m.mu.Unlock()
	return st
}

func (m *AccountCleanupManager) Start(token, action string, deleteOwned bool) (CleanupJobStatus, error) {
	if strings.TrimSpace(token) == "" {
		return m.Status(), fmt.Errorf("thiếu Discord Token")
	}
	switch action {
	case "leave_guilds", "remove_friends", "unblock_users", "reset_account":
	default:
		return m.Status(), fmt.Errorf("hành động không hợp lệ: %s", action)
	}

	m.Stop()
	ctx, cancel := context.WithCancel(context.Background())

	m.mu.Lock()
	m.cancel = cancel
	m.status = CleanupJobStatus{
		Running: true,
		Status:  "running",
		Action:  action,
		Message: "Đang quét dữ liệu từ tài khoản...",
	}
	m.mu.Unlock()

	go m.run(ctx, token, action, deleteOwned)
	return m.Status(), nil
}

func (m *AccountCleanupManager) run(ctx context.Context, token, action string, deleteOwned bool) {
	defer func() {
		m.mu.Lock()
		m.status.Running = false
		if m.cancel != nil {
			m.cancel = nil
		}
		m.mu.Unlock()
	}()

	rc := rest.NewClient(token)

	type taskItem struct {
		label string
		exec  func() error
	}
	var tasks []taskItem

	if action == "leave_guilds" || action == "reset_account" {
		if raw, err := rc.Get(ctx, "/users/@me/guilds", nil); err == nil {
			var guilds []struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Owner bool   `json:"owner"`
			}
			if json.Unmarshal(raw, &guilds) == nil {
				for _, g := range guilds {
					gid, gname, isOwner := g.ID, g.Name, g.Owner
					if isOwner && !deleteOwned {
						continue
					}
					tasks = append(tasks, taskItem{
						label: "Server: " + gname,
						exec: func() error {
							if isOwner {
								_, err := rc.Delete(ctx, "/guilds/"+gid, nil)
								return err
							}
							_, err := rc.Delete(ctx, "/users/@me/guilds/"+gid, &rest.RequestOptions{
								Body: map[string]any{"lurking": false},
							})
							return err
						},
					})
				}
			}
		}
	}

	if action == "remove_friends" || action == "unblock_users" || action == "reset_account" {
		if raw, err := rc.Get(ctx, "/users/@me/relationships", nil); err == nil {
			var rels []struct {
				ID   string `json:"id"`
				Type int    `json:"type"`
				User struct {
					Username string `json:"username"`
				} `json:"user"`
			}
			if json.Unmarshal(raw, &rels) == nil {
				for _, r := range rels {
					rid, rtype, uname := r.ID, r.Type, r.User.Username
					if uname == "" {
						uname = rid
					}
					isFriend := rtype == 1 || rtype == 3 || rtype == 4
					isBlocked := rtype == 2

					if (action == "remove_friends" && isFriend) ||
						(action == "unblock_users" && isBlocked) ||
						(action == "reset_account" && (isFriend || isBlocked)) {
						prefix := "Bạn bè: @"
						if isBlocked {
							prefix = "Bỏ chặn: @"
						}
						tasks = append(tasks, taskItem{
							label: prefix + uname,
							exec: func() error {
								_, err := rc.Delete(ctx, "/users/@me/relationships/"+rid, nil)
								return err
							},
						})
					}
				}
			}
		}
	}

	if action == "reset_account" {
		if raw, err := rc.Get(ctx, "/users/@me/channels", nil); err == nil {
			var chs []struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &chs) == nil {
				for _, ch := range chs {
					cid := ch.ID
					tasks = append(tasks, taskItem{
						label: "Đóng DM: " + cid,
						exec: func() error {
							_, err := rc.Delete(ctx, "/channels/"+cid, nil)
							return err
						},
					})
				}
			}
		}
	}

	m.mu.Lock()
	m.status.Total = len(tasks)
	if len(tasks) == 0 {
		m.status.Status = "completed"
		m.status.Message = "Không có mục nào cần xử lý."
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()

	for _, t := range tasks {
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		m.status.Current = t.label
		m.status.Message = "Đang xử lý: " + t.label
		m.mu.Unlock()

		err := t.exec()
		m.mu.Lock()
		m.status.Done++
		if err != nil {
			m.status.Failed++
			m.status.LastError = err.Error()
		} else {
			m.status.Success++
		}
		m.mu.Unlock()

		select {
		case <-ctx.Done():
			return
		case <-time.After(350 * time.Millisecond):
		}
	}

	m.mu.Lock()
	m.status.Status = "completed"
	m.status.Message = fmt.Sprintf("Hoàn tất! Thành công %d/%d.", m.status.Success, m.status.Total)
	m.mu.Unlock()
	utils.QuestLogs.Success("[AccountTool] %s: %s", action, m.status.Message)
}

// SetHypeSquadHouse joins house 1 (Bravery), 2 (Brilliance), 3 (Balance) or leaves (0).
func SetHypeSquadHouse(ctx context.Context, token string, houseID int) error {
	if strings.TrimSpace(token) == "" {
		return fmt.Errorf("thiếu Discord Token")
	}
	rc := rest.NewClient(token)
	var err error
	if houseID == 0 {
		_, err = rc.Delete(ctx, rest.DiscordAPIBaseV9+"/hypesquad/online", nil)
	} else if houseID >= 1 && houseID <= 3 {
		_, err = rc.Post(ctx, rest.DiscordAPIBaseV9+"/hypesquad/online", &rest.RequestOptions{
			Body: map[string]any{"house_id": houseID},
		})
	} else {
		return fmt.Errorf("houseId phải từ 1 đến 3 (hoặc 0 để rời)")
	}
	if err != nil {
		if strings.Contains(err.Error(), "405") {
			return fmt.Errorf("Discord đã đóng API đổi HypeSquad (HTTP 405 Method Not Allowed)")
		}
		return err
	}
	return nil
}

// AccountGuildItem represents a Discord server the user is currently in.
type AccountGuildItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Icon  string `json:"icon,omitempty"`
	Owner bool   `json:"owner"`
}

// AccountRelationshipItem represents a Discord friend, pending request, or blocked user.
type AccountRelationshipItem struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	GlobalName  string `json:"globalName,omitempty"`
	DisplayName string `json:"displayName"`
	AvatarURL   string `json:"avatarUrl,omitempty"`
	Type        int    `json:"type"` // 1: friend, 2: blocked, 3: incoming, 4: outgoing
}

// ListAccountGuilds returns all guilds joined by the account.
func ListAccountGuilds(ctx context.Context, token string) ([]AccountGuildItem, error) {
	rc := rest.NewClient(token)
	raw, err := rc.Get(ctx, "/users/@me/guilds", nil)
	if err != nil {
		return nil, err
	}
	var list []struct {
		ID    string  `json:"id"`
		Name  string  `json:"name"`
		Icon  *string `json:"icon"`
		Owner bool    `json:"owner"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	out := make([]AccountGuildItem, 0, len(list))
	for _, g := range list {
		item := AccountGuildItem{ID: g.ID, Name: g.Name, Owner: g.Owner}
		if g.Icon != nil && *g.Icon != "" {
			item.Icon = fmt.Sprintf("https://cdn.discordapp.com/icons/%s/%s.png", g.ID, *g.Icon)
		}
		out = append(out, item)
	}
	return out, nil
}

// LeaveSingleGuild leaves (or deletes if owned and deleteOwned=true) a single Discord guild.
func LeaveSingleGuild(ctx context.Context, token, guildID string, deleteOwned, isOwner bool) error {
	rc := rest.NewClient(token)
	if isOwner && deleteOwned {
		_, err := rc.Delete(ctx, "/guilds/"+guildID, nil)
		return err
	}
	_, err := rc.Delete(ctx, "/users/@me/guilds/"+guildID, &rest.RequestOptions{
		Body: map[string]any{"lurking": false},
	})
	return err
}

// ListAccountRelationships returns either friends/pending ("friends") or blocked users ("blocked").
func ListAccountRelationships(ctx context.Context, token, kind string) ([]AccountRelationshipItem, error) {
	rc := rest.NewClient(token)
	raw, err := rc.Get(ctx, "/users/@me/relationships", nil)
	if err != nil {
		return nil, err
	}
	var rels []struct {
		ID   string `json:"id"`
		Type int    `json:"type"`
		User struct {
			ID         string  `json:"id"`
			Username   string  `json:"username"`
			GlobalName string  `json:"global_name"`
			Avatar     *string `json:"avatar"`
		} `json:"user"`
	}
	if err := json.Unmarshal(raw, &rels); err != nil {
		return nil, err
	}
	out := make([]AccountRelationshipItem, 0)
	for _, r := range rels {
		isBlocked := r.Type == 2
		isFriend := r.Type == 1 || r.Type == 3 || r.Type == 4
		if (kind == "blocked" && !isBlocked) || (kind == "friends" && !isFriend) {
			continue
		}
		display := "@" + r.User.Username
		if r.User.GlobalName != "" {
			display = fmt.Sprintf("%s (@%s)", r.User.GlobalName, r.User.Username)
		}
		var av string
		if r.User.Avatar != nil && *r.User.Avatar != "" {
			av = fmt.Sprintf("https://cdn.discordapp.com/avatars/%s/%s.png", r.ID, *r.User.Avatar)
		}
		out = append(out, AccountRelationshipItem{
			ID:          r.ID,
			Username:    r.User.Username,
			GlobalName:  r.User.GlobalName,
			DisplayName: display,
			AvatarURL:   av,
			Type:        r.Type,
		})
	}
	return out, nil
}

// DeleteSingleRelationship removes a single friend or unblocks a single user.
func DeleteSingleRelationship(ctx context.Context, token, userID string) error {
	rc := rest.NewClient(token)
	_, err := rc.Delete(ctx, "/users/@me/relationships/"+userID, nil)
	return err
}

// UpdateProfileSettings sets presence status, custom status, or bio reliably via settings-proto/1 + Gateway Op 3 + legacy fallback.
func UpdateProfileSettings(ctx context.Context, token, presence, customText, emojiName, bio string) error {
	if strings.TrimSpace(token) == "" {
		return fmt.Errorf("thiếu Discord Token")
	}
	rc := rest.NewClient(token)
	var lastErr error

	if presence != "" || customText != "" || emojiName != "" {
		// 1. Live Gateway Op 3 update for immediate visibility in voice/member lists.
		emitGatewayPresence(token, presence, customText, emojiName)

		// 2. Modern Discord PreloadedUserSettings protobuf (/users/@me/settings-proto/1).
		protoB64 := EncodePreloadedStatusProto(presence, customText, emojiName, false)
		if protoB64 != "" {
			if _, err := rc.Patch(ctx, rest.DiscordAPIBaseV9+"/users/@me/settings-proto/1", &rest.RequestOptions{
				Body: map[string]any{"settings": protoB64},
			}); err != nil {
				lastErr = err
			}
		}

		// 3. Legacy v9 settings fallback for clients reading legacy status field.
		settingsBody := map[string]any{}
		if presence != "" {
			settingsBody["status"] = presence
		}
		if customText != "" || emojiName != "" {
			cs := map[string]any{"text": customText}
			if emojiName != "" {
				cs["emoji_name"] = emojiName
			}
			settingsBody["custom_status"] = cs
		}
		if _, err := rc.Patch(ctx, rest.DiscordAPIBaseV9+"/users/@me/settings", &rest.RequestOptions{Body: settingsBody}); err == nil {
			lastErr = nil
		} else if lastErr == nil {
			lastErr = err
		}
	}
	if bio != "" {
		if _, err := rc.Patch(ctx, rest.DiscordAPIBaseV9+"/users/@me/profile", &rest.RequestOptions{Body: map[string]any{"bio": bio}}); err != nil {
			if _, err2 := rc.Patch(ctx, rest.DiscordAPIBaseV9+"/users/@me", &rest.RequestOptions{Body: map[string]any{"bio": bio}}); err2 != nil {
				return err2
			}
		}
	}
	return lastErr
}

// LyricStatusState describes the running lyric-rotating Discord status.
type LyricStatusState struct {
	Running      bool   `json:"running"`
	CurrentLine  string `json:"currentLine"`
	CurrentIndex int    `json:"currentIndex"`
	TotalLines   int    `json:"totalLines"`
	IntervalSec  int    `json:"intervalSec"`
	Emoji        string `json:"emoji"`
	Presence     string `json:"presence"`
	LastError    string `json:"lastError,omitempty"`
}

type LyricStatusManager struct {
	mu     sync.RWMutex
	token  string
	state  LyricStatusState
	cancel context.CancelFunc
}

var GlobalLyricStatus = &LyricStatusManager{
	state: LyricStatusState{IntervalSec: 5, Presence: "online"},
}

func (m *LyricStatusManager) Status() LyricStatusState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.state
}

// ClearCustomStatus clears the custom_status field on the Discord user's profile immediately.
func ClearCustomStatus(ctx context.Context, token string) error {
	if strings.TrimSpace(token) == "" {
		return nil
	}
	emitGatewayPresence(token, "online", "", "")
	rc := rest.NewClient(token)
	if protoB64 := EncodePreloadedStatusProto("", "", "", true); protoB64 != "" {
		_, _ = rc.Patch(ctx, rest.DiscordAPIBaseV9+"/users/@me/settings-proto/1", &rest.RequestOptions{
			Body: map[string]any{"settings": protoB64},
		})
	}
	_, err := rc.Patch(ctx, rest.DiscordAPIBaseV9+"/users/@me/settings", &rest.RequestOptions{
		Body: map[string]any{"custom_status": nil},
	})
	return err
}

func (m *LyricStatusManager) Stop(overrideToken ...string) LyricStatusState {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	tok := m.token
	if len(overrideToken) > 0 && strings.TrimSpace(overrideToken[0]) != "" {
		tok = strings.TrimSpace(overrideToken[0])
	}
	m.state.Running = false
	m.state.CurrentLine = ""
	st := m.state
	m.mu.Unlock()

	if tok != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ClearCustomStatus(ctx, tok)
	}
	return st
}

func (m *LyricStatusManager) Start(token string, lines []string, emoji, presence string, intervalSec int) (LyricStatusState, error) {
	if strings.TrimSpace(token) == "" {
		return m.Status(), fmt.Errorf("thiếu Discord Token")
	}
	cleanLines := make([]string, 0, len(lines))
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t != "" {
			if len(t) > 128 {
				t = t[:128]
			}
			cleanLines = append(cleanLines, t)
		}
	}
	if len(cleanLines) == 0 {
		return m.Status(), fmt.Errorf("vui lòng nhập ít nhất 1 dòng lyric/status")
	}
	if intervalSec < 3 {
		intervalSec = 3
	}
	if presence == "" {
		presence = "online"
	}

	m.Stop()
	ctx, cancel := context.WithCancel(context.Background())

	m.mu.Lock()
	m.token = token
	m.cancel = cancel
	m.state = LyricStatusState{
		Running:      true,
		CurrentLine:  cleanLines[0],
		CurrentIndex: 0,
		TotalLines:   len(cleanLines),
		IntervalSec:  intervalSec,
		Emoji:        strings.TrimSpace(emoji),
		Presence:     presence,
	}
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			m.state.Running = false
			if m.cancel != nil {
				m.cancel = nil
			}
			m.mu.Unlock()
		}()

		idx := 0
		for {
			if ctx.Err() != nil {
				return
			}
			line := cleanLines[idx]
			err := UpdateProfileSettings(ctx, token, presence, line, strings.TrimSpace(emoji), "")
			m.mu.Lock()
			m.state.CurrentIndex = idx
			m.state.CurrentLine = line
			if err != nil {
				m.state.LastError = err.Error()
			} else {
				m.state.LastError = ""
			}
			m.mu.Unlock()

			idx = (idx + 1) % len(cleanLines)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(intervalSec) * time.Second):
			}
		}
	}()

	return m.Status(), nil
}
