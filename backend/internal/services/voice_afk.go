package services

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"arychi-web/backend/internal/discord/events"
	"arychi-web/backend/internal/discord/gateway"
	"arychi-web/backend/internal/discord/rest"
	"arychi-web/backend/internal/utils"
)

// VoiceAFKStatus describes the live state of the Voice AFK session.
type VoiceAFKStatus struct {
	Running        bool   `json:"running"`
	Connected      bool   `json:"connected"`
	InVoice        bool   `json:"inVoice"`
	GuildID        string `json:"guildId"`
	ChannelID      string `json:"channelId"`
	UserID         string `json:"userId"`
	UserTag        string `json:"userTag"`
	SelfMute       bool   `json:"selfMute"`
	SelfDeaf       bool   `json:"selfDeaf"`
	AutoReconnect  bool   `json:"autoReconnect"`
	ReconnectCount int    `json:"reconnectCount"`
	UptimeSeconds  int64  `json:"uptimeSeconds"`
	LastError      string `json:"lastError,omitempty"`
}

// VoiceGuildItem represents a Discord server the user belongs to.
type VoiceGuildItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon,omitempty"`
}

// VoiceChannelItem represents a voice/stage channel inside a Discord server.
type VoiceChannelItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type int    `json:"type"`
}

// SoundboardSound represents a playable Discord soundboard clip.
type SoundboardSound struct {
	SoundID       string  `json:"soundId"`
	Name          string  `json:"name"`
	EmojiName     string  `json:"emojiName,omitempty"`
	GuildID       string  `json:"guildId,omitempty"`
	Volume        float64 `json:"volume"`
	Available     bool    `json:"available"`
	IsDefault     bool    `json:"isDefault"`
}

type VoiceAFKManager struct {
	mu             sync.RWMutex
	client         *gateway.Client
	mediaConn      *gateway.MediaConnection
	running        bool
	connected      bool
	inVoice        bool
	guildID        string
	channelID      string
	userID         string
	userTag        string
	selfMute       bool
	selfDeaf       bool
	autoReconnect  bool
	reconnectCount int
	startedAt      time.Time
	lastError      string
	stopping       atomic.Bool
}

var GlobalVoiceAFK = &VoiceAFKManager{}

func (m *VoiceAFKManager) Status() VoiceAFKStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var uptime int64
	if m.running && !m.startedAt.IsZero() {
		uptime = int64(time.Since(m.startedAt).Seconds())
	}
	return VoiceAFKStatus{
		Running:        m.running,
		Connected:      m.connected,
		InVoice:        m.inVoice,
		GuildID:        m.guildID,
		ChannelID:      m.channelID,
		UserID:         m.userID,
		UserTag:        m.userTag,
		SelfMute:       m.selfMute,
		SelfDeaf:       m.selfDeaf,
		AutoReconnect:  m.autoReconnect,
		ReconnectCount: m.reconnectCount,
		UptimeSeconds:  uptime,
		LastError:      m.lastError,
	}
}

// Start connects to Discord Gateway and joins the target voice channel with optional auto-reconnect.
func (m *VoiceAFKManager) Start(token, guildID, channelID string, selfMute, selfDeaf, autoReconnect bool) (VoiceAFKStatus, error) {
	if token == "" || guildID == "" || channelID == "" {
		return m.Status(), fmt.Errorf("thiếu token, guildId hoặc channelId")
	}

	m.Stop()
	m.stopping.Store(false)

	gw := gateway.NewClient(gateway.ClientOptions{
		Token:  token,
		Logger: utils.StreamLogs,
	})

	m.mu.Lock()
	m.client = gw
	m.running = true
	m.connected = false
	m.inVoice = false
	m.guildID = guildID
	m.channelID = channelID
	m.selfMute = selfMute
	m.selfDeaf = selfDeaf
	m.autoReconnect = autoReconnect
	m.reconnectCount = 0
	m.startedAt = time.Now()
	m.lastError = ""
	m.mu.Unlock()

	gw.OnReady(func(r *events.ReadyData) {
		m.mu.Lock()
		m.connected = true
		m.userID = r.User.ID
		m.userTag = r.User.Username
		if r.User.Discriminator != "" && r.User.Discriminator != "0" {
			m.userTag += "#" + r.User.Discriminator
		}
		gid := m.guildID
		cid := m.channelID
		mute := m.selfMute
		deaf := m.selfDeaf
		m.mu.Unlock()

		joinCtx, joinCancel := context.WithTimeout(context.Background(), 12*time.Second)
		mc, _, err := gw.JoinVoiceAndConnectMedia(joinCtx, gid, cid, mute, deaf)
		joinCancel()
		if err != nil {
			if sigErr := gw.SendVoiceStateUpdate(&gid, &cid, mute, deaf, false); sigErr != nil {
				m.mu.Lock()
				m.lastError = sigErr.Error()
				m.mu.Unlock()
				utils.StreamLogs.Error("[Voice AFK] Không thể vào phòng thoại: %v", sigErr)
				return
			}
		} else {
			m.mu.Lock()
			if m.mediaConn != nil {
				m.mediaConn.Close()
			}
			m.mediaConn = mc
			m.mu.Unlock()
		}
		m.mu.Lock()
		m.inVoice = true
		m.mu.Unlock()
		utils.StreamLogs.Success("[Voice AFK] Đã vào phòng thoại + kết nối Voice RTC %s (%s)", cid, m.userTag)
	})

	gw.OnVoiceStateUpdate(func(_ *events.VoiceStateEvent, vs events.VoiceStateEvent) {
		if m.stopping.Load() {
			return
		}
		m.mu.RLock()
		uid := m.userID
		gid := m.guildID
		cid := m.channelID
		mute := m.selfMute
		deaf := m.selfDeaf
		autoRec := m.autoReconnect
		running := m.running
		m.mu.RUnlock()

		if !running || uid == "" || vs.UserID != uid {
			return
		}

		if vs.ChannelID == nil || *vs.ChannelID == "" {
			m.mu.Lock()
			m.inVoice = false
			m.mu.Unlock()

			if autoRec {
				go func() {
					time.Sleep(2 * time.Second)
					if m.stopping.Load() {
						return
					}
					m.mu.RLock()
					stillRunning := m.running && m.client == gw
					m.mu.RUnlock()
					if !stillRunning {
						return
					}
					reCtx, reCancel := context.WithTimeout(context.Background(), 12*time.Second)
					mc, _, err := gw.JoinVoiceAndConnectMedia(reCtx, gid, cid, mute, deaf)
					reCancel()
					if err == nil {
						m.mu.Lock()
						if m.mediaConn != nil {
							m.mediaConn.Close()
						}
						m.mediaConn = mc
						m.inVoice = true
						m.reconnectCount++
						m.mu.Unlock()
						utils.StreamLogs.Info("[Voice AFK] Đã tự động kết nối lại Voice RTC %s", cid)
					} else if sigErr := gw.SendVoiceStateUpdate(&gid, &cid, mute, deaf, false); sigErr == nil {
						m.mu.Lock()
						m.inVoice = true
						m.reconnectCount++
						m.mu.Unlock()
						utils.StreamLogs.Info("[Voice AFK] Đã tự động kết nối lại phòng thoại %s", cid)
					}
				}()
			}
		} else {
			m.mu.Lock()
			m.inVoice = true
			m.mu.Unlock()
		}
	})

	gw.StartAsync()
	return m.Status(), nil
}

// Stop leaves the voice channel and closes the Gateway connection.
func (m *VoiceAFKManager) Stop() VoiceAFKStatus {
	m.stopping.Store(true)
	m.mu.Lock()
	gw := m.client
	mc := m.mediaConn
	gid := m.guildID
	wasInVoice := m.inVoice
	m.client = nil
	m.mediaConn = nil
	m.running = false
	m.connected = false
	m.inVoice = false
	m.mu.Unlock()

	if mc != nil {
		mc.Close()
	}
	if gw != nil {
		if wasInVoice && gid != "" {
			_ = gw.SendVoiceStateUpdate(&gid, nil, false, false, false)
			time.Sleep(200 * time.Millisecond)
		}
		_ = gw.Close()
		utils.StreamLogs.Info("[Voice AFK] Đã rời phòng thoại.")
	}
	return m.Status()
}

// GetVoiceGuilds returns servers the account belongs to.
func GetVoiceGuilds(ctx context.Context, token string) ([]VoiceGuildItem, error) {
	rc := rest.NewClient(token)
	raw, err := rc.Get(ctx, "/users/@me/guilds", nil)
	if err != nil {
		return nil, err
	}
	var list []struct {
		ID   string  `json:"id"`
		Name string  `json:"name"`
		Icon *string `json:"icon"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	out := make([]VoiceGuildItem, 0, len(list))
	for _, g := range list {
		item := VoiceGuildItem{ID: g.ID, Name: g.Name}
		if g.Icon != nil && *g.Icon != "" {
			item.Icon = fmt.Sprintf("https://cdn.discordapp.com/icons/%s/%s.png", g.ID, *g.Icon)
		}
		out = append(out, item)
	}
	return out, nil
}

// GetVoiceChannels returns voice (type 2) and stage (type 13) channels for a guild.
func GetVoiceChannels(ctx context.Context, token, guildID string) ([]VoiceChannelItem, error) {
	rc := rest.NewClient(token)
	raw, err := rc.Get(ctx, fmt.Sprintf("/guilds/%s/channels", guildID), nil)
	if err != nil {
		return nil, err
	}
	var list []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Type int    `json:"type"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	out := make([]VoiceChannelItem, 0)
	for _, ch := range list {
		if ch.Type == 2 || ch.Type == 13 {
			out = append(out, VoiceChannelItem{ID: ch.ID, Name: ch.Name, Type: ch.Type})
		}
	}
	return out, nil
}

// ListSoundboardSounds fetches default Discord soundboard sounds and guild soundboard sounds.
func ListSoundboardSounds(ctx context.Context, token, guildID string) ([]SoundboardSound, error) {
	rc := rest.NewClient(token)
	sounds := make([]SoundboardSound, 0)

	if rawDef, err := rc.Get(ctx, "/soundboard-default-sounds", nil); err == nil {
		var defs []struct {
			SoundID   string  `json:"sound_id"`
			Name      string  `json:"name"`
			EmojiName string  `json:"emoji_name"`
			Volume    float64 `json:"volume"`
			Available bool    `json:"available"`
		}
		if json.Unmarshal(rawDef, &defs) == nil {
			for _, d := range defs {
				sounds = append(sounds, SoundboardSound{
					SoundID:   d.SoundID,
					Name:      d.Name,
					EmojiName: d.EmojiName,
					Volume:    d.Volume,
					Available: true,
					IsDefault: true,
				})
			}
		}
	}

	if guildID != "" {
		if rawGuild, err := rc.Get(ctx, fmt.Sprintf("/guilds/%s/soundboard-sounds", guildID), nil); err == nil {
			var res struct {
				Items []struct {
					SoundID   string  `json:"sound_id"`
					Name      string  `json:"name"`
					EmojiName string  `json:"emoji_name"`
					GuildID   string  `json:"guild_id"`
					Volume    float64 `json:"volume"`
					Available bool    `json:"available"`
				} `json:"items"`
			}
			if json.Unmarshal(rawGuild, &res) == nil {
				for _, s := range res.Items {
					sounds = append(sounds, SoundboardSound{
						SoundID:   s.SoundID,
						Name:      s.Name,
						EmojiName: s.EmojiName,
						GuildID:   s.GuildID,
						Volume:    s.Volume,
						Available: s.Available,
						IsDefault: false,
					})
				}
			}
		}
	}

	return sounds, nil
}

// PlaySoundboardSound triggers a soundboard clip inside the active voice channel.
func PlaySoundboardSound(ctx context.Context, token, channelID, soundID, sourceGuildID string) error {
	if token == "" || channelID == "" || soundID == "" {
		return fmt.Errorf("thiếu token, channelId hoặc soundId")
	}
	rc := rest.NewClient(token)
	body := map[string]any{
		"sound_id": soundID,
	}
	if sourceGuildID != "" {
		body["source_guild_id"] = sourceGuildID
	}
	_, err := rc.Post(ctx, fmt.Sprintf("/channels/%s/send-soundboard-sound", channelID), &rest.RequestOptions{
		Body: body,
	})
	return err
}
