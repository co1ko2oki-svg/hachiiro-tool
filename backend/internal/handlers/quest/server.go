package quest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"arychi-web/backend/internal/database"
	"arychi-web/backend/internal/discord/gateway"
	"arychi-web/backend/internal/discord/rest"
	"arychi-web/backend/internal/services"
	questsvc "arychi-web/backend/internal/services/quest"
	"arychi-web/backend/internal/services/spoofer"
	"arychi-web/backend/internal/utils"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

type Server struct {
	Port                int
	SubscriptionManager *database.SubscriptionManager
	UserManager         *database.UserManager
	QuestService        *questsvc.QuestService
	httpServer          *http.Server
	startTime           time.Time

	wsMu      sync.Mutex
	wsClients map[*wsClient]bool
	upgrader  websocket.Upgrader
	stopCh    chan struct{}
	unsubLogs func()

	badgeMu    sync.Mutex
	badgeJobs  map[string]*BadgeJob
	badgeCxl   map[string]context.CancelFunc
	gwMu       sync.RWMutex
	gwClient   *gateway.Client
	onShutdown func()
	onPush     func(msgType string, data any)

	webLoginMu       sync.Mutex
	webLoginSessions map[string]*discordWebLoginSession
	webLoginLauncher func(sessionID string, onToken func(token string, headers map[string]string), onClosed func()) func()
}

type discordWebLoginSession struct {
	ID           string
	Status       string // "pending" | "completed" | "cancelled" | "error"
	Error        string
	Token        string
	SessionToken string
	Account      *database.AccountRecord
	Subscription *database.SubscriptionStatusDTO
	CreatedAt    time.Time
	closeFn      func()
	doneOnce     sync.Once
}

func (s *Server) SetShutdownHandler(fn func()) {
	s.onShutdown = fn
}

func (s *Server) SetPushHook(fn func(msgType string, data any)) {
	s.onPush = fn
}

func (s *Server) SetWebLoginLauncher(fn func(sessionID string, onToken func(token string, headers map[string]string), onClosed func()) func()) {
	s.webLoginLauncher = fn
}

type BadgeJob struct {
	ID           string   `json:"id"`
	TokenMasked  string   `json:"tokenMasked"`
	HasCookie    bool     `json:"hasCookie"`
	CookieMasked string   `json:"cookieMasked,omitempty"`
	Mode         string   `json:"mode"`
	TargetHours  int      `json:"targetHours"`
	CurrentHours int      `json:"currentHours"`
	GamesCount   int      `json:"gamesCount"`
	Games        []string `json:"games,omitempty"`
	Status       string   `json:"status"`
	Message      string   `json:"message"`
	StartedAt    int64    `json:"startedAt"`
	UpdatedAt    int64    `json:"updatedAt"`
}

type wsClient struct {
	conn    *websocket.Conn
	sendCh  chan []byte
	isAlive bool
}

func (c *wsClient) writePump() {
	ticker := time.NewTicker(25 * time.Second)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()
	for {
		select {
		case msg, ok := <-c.sendCh:
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := c.conn.WriteControl(websocket.PingMessage, []byte{}, time.Now().Add(5*time.Second)); err != nil {
				return
			}
		}
	}
}

func (c *wsClient) sendJSON(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	select {
	case c.sendCh <- raw:
		return nil
	default:
		return fmt.Errorf("client queue full")
	}
}

func (c *wsClient) sendPing() error {
	select {
	case c.sendCh <- []byte(`{"type":"ping"}`):
		return nil
	default:
		return nil
	}
}

func NewServer(
	port int,
	subMgr *database.SubscriptionManager,
	userMgr *database.UserManager,
	questSvc *questsvc.QuestService,
) *Server {
	if port <= 0 {
		port = 3001
	}
	if subMgr == nil {
		subMgr = database.NewSubscriptionManager()
	}
	if userMgr == nil {
		userMgr = database.NewUserManager()
	}
	if questSvc == nil {
		questSvc = questsvc.NewQuestService()
	}

	s := &Server{
		Port:                port,
		SubscriptionManager: subMgr,
		UserManager:         userMgr,
		QuestService:        questSvc,
		startTime:           time.Now(),
		wsClients:           make(map[*wsClient]bool),
		stopCh:              make(chan struct{}),
		badgeJobs:           make(map[string]*BadgeJob),
		badgeCxl:            make(map[string]context.CancelFunc),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}

	s.QuestService.OnJobEvent(func(eventType string, job questsvc.QuestJob) {
		s.Broadcast(eventType, job)
	})

	services.SetLyricPresenceHook(func(tok, presence, customText, emojiName string) {
		s.gwMu.RLock()
		gw := s.gwClient
		s.gwMu.RUnlock()
		if gw != nil {
			_ = gw.SetPresence(presence, customText, emojiName)
		}
	})

	s.unsubLogs = utils.QuestLogs.Subscribe(func(entry utils.LogEntry) {
		s.Broadcast("log", entry)
	})

	go s.telemetryLoop()

	return s
}

func (s *Server) telemetryLoop() {
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			summary := s.collectMultiSummary()
			hasActive := summary.QuestsRunning > 0 ||
				summary.PlaytimeActive > 0 ||
				summary.NitroSniper.Running ||
				summary.UsernameSniper.Running ||
				summary.UsernameSniper.ProxyChecking ||
				summary.Lyric.Running ||
				summary.VoiceAFK.Running
			if hasActive {
				s.Broadcast("telemetry:pulse", summary)
			}
		}
	}
}

func (s *Server) Broadcast(msgType string, data any) {
	if s.onPush != nil {
		s.onPush(msgType, data)
	}
	raw, err := json.Marshal(map[string]any{
		"type": msgType,
		"data": data,
	})
	if err != nil {
		return
	}

	s.wsMu.Lock()
	clients := make([]*wsClient, 0, len(s.wsClients))
	for c := range s.wsClients {
		clients = append(clients, c)
	}
	s.wsMu.Unlock()

	for _, c := range clients {
		select {
		case c.sendCh <- raw:
		default:
			// Non-blocking drop for slow clients to protect backend
		}
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Handler().ServeHTTP(w, r)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/ws", s.handleWS)
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/auth/oauth/config", s.handleOAuthConfig)
	mux.HandleFunc("/api/auth/oauth/login", s.handleOAuthLogin)
	mux.HandleFunc("/api/auth/discord-login", s.handleDiscordCredentialsLogin)
	mux.HandleFunc("/api/auth/discord-web/start", s.handleDiscordWebStart)
	mux.HandleFunc("/api/auth/discord-web/status", s.handleDiscordWebStatus)
	mux.HandleFunc("/api/auth/discord-web/cancel", s.handleDiscordWebCancel)
	mux.HandleFunc("/api/auth/discord-qr/start", s.handleDiscordQRStart)
	mux.HandleFunc("/api/auth/discord-qr/status", s.handleDiscordQRStatus)
	mux.HandleFunc("/api/auth/discord-qr/captcha", s.handleDiscordQRCaptcha)
	mux.HandleFunc("/api/auth/discord-qr/cancel", s.handleDiscordQRCancel)
	mux.HandleFunc("/api/subscription/verify", s.handleSubscriptionVerify)
	mux.HandleFunc("/api/subscription/grant", s.handleSubscriptionGrant)
	mux.HandleFunc("/api/account/tokens", s.handleAccountTokens)
	mux.HandleFunc("/api/auth/verify", s.handleAuthVerify)
	mux.HandleFunc("/api/auth/users", s.handleAuthUsers)
	mux.HandleFunc("/api/auth/users/check", s.handleAuthUsersCheck)
	mux.HandleFunc("/api/auth/users/import", s.handleAuthUsersImport)
	mux.HandleFunc("/api/auth/users/", s.handleAuthUserDelete)
	mux.HandleFunc("/api/auth/current", s.handleAuthCurrent)
	mux.HandleFunc("/api/auth/switch", s.handleAuthSwitch)
	mux.HandleFunc("/api/voice/status", s.handleVoiceStatus)
	mux.HandleFunc("/api/voice/start", s.handleVoiceStart)
	mux.HandleFunc("/api/voice/stop", s.handleVoiceStop)
	mux.HandleFunc("/api/voice/guilds", s.handleVoiceGuilds)
	mux.HandleFunc("/api/voice/channels", s.handleVoiceChannels)
	mux.HandleFunc("/api/voice/soundboard", s.handleVoiceSoundboard)
	mux.HandleFunc("/api/voice/soundboard/play", s.handleVoiceSoundboardPlay)
	mux.HandleFunc("/api/deleter/dms", s.handleDeleterDMs)
	mux.HandleFunc("/api/deleter/status", s.handleDeleterStatus)
	mux.HandleFunc("/api/deleter/start", s.handleDeleterStart)
	mux.HandleFunc("/api/deleter/stop", s.handleDeleterStop)
	mux.HandleFunc("/api/tools/cleanup/status", s.handleToolsCleanupStatus)
	mux.HandleFunc("/api/tools/cleanup/start", s.handleToolsCleanupStart)
	mux.HandleFunc("/api/tools/cleanup/stop", s.handleToolsCleanupStop)
	mux.HandleFunc("/api/tools/guilds/list", s.handleToolsGuildsList)
	mux.HandleFunc("/api/tools/guilds/leave", s.handleToolsGuildLeave)
	mux.HandleFunc("/api/tools/relationships/list", s.handleToolsRelationshipsList)
	mux.HandleFunc("/api/tools/relationships/delete", s.handleToolsRelationshipDelete)
	mux.HandleFunc("/api/tools/hypesquad", s.handleToolsHypeSquad)
	mux.HandleFunc("/api/tools/profile", s.handleToolsProfile)
	mux.HandleFunc("/api/tools/lyric/status", s.handleToolsLyricStatus)
	mux.HandleFunc("/api/tools/lyric/start", s.handleToolsLyricStart)
	mux.HandleFunc("/api/tools/lyric/stop", s.handleToolsLyricStop)
	mux.HandleFunc("/api/cloner/status", s.handleClonerStatus)
	mux.HandleFunc("/api/cloner/start", s.handleClonerStart)
	mux.HandleFunc("/api/cloner/stop", s.handleClonerStop)
	mux.HandleFunc("/api/sniper/nitro/status", s.handleNitroSniperStatus)
	mux.HandleFunc("/api/sniper/nitro/start", s.handleNitroSniperStart)
	mux.HandleFunc("/api/sniper/nitro/stop", s.handleNitroSniperStop)
	mux.HandleFunc("/api/sniper/vanity/status", s.handleVanitySniperStatus)
	mux.HandleFunc("/api/sniper/vanity/start", s.handleVanitySniperStart)
	mux.HandleFunc("/api/sniper/vanity/stop", s.handleVanitySniperStop)
	mux.HandleFunc("/api/sniper/username/status", s.handleUsernameSniperStatus)
	mux.HandleFunc("/api/sniper/username/start", s.handleUsernameSniperStart)
	mux.HandleFunc("/api/sniper/username/stop", s.handleUsernameSniperStop)
	mux.HandleFunc("/api/sniper/username/pause", s.handleUsernameSniperPause)
	mux.HandleFunc("/api/sniper/username/proxy-check", s.handleUsernameSniperProxyCheck)
	mux.HandleFunc("/api/multi/status", s.handleMultiStatus)
	mux.HandleFunc("/api/multi/start", s.handleMultiStart)
	mux.HandleFunc("/api/multi/stop", s.handleMultiStop)
	mux.HandleFunc("/api/voice/audio/files", s.handleVoiceAudioFiles)
	mux.HandleFunc("/api/voice/audio/status", s.handleVoiceAudioStatus)
	mux.HandleFunc("/api/voice/audio/play", s.handleVoiceAudioPlay)
	mux.HandleFunc("/api/voice/audio/stop", s.handleVoiceAudioStop)
	mux.HandleFunc("/api/system/shutdown", s.handleSystemShutdown)
	mux.HandleFunc("/api/system/update/check", s.handleSystemUpdateCheck)
	mux.HandleFunc("/api/system/update/apply", s.handleSystemUpdateApply)
	mux.HandleFunc("/api/quests/list", s.handleQuestsList)
	mux.HandleFunc("/api/quests/start-all", s.handleQuestsStartAll)
	mux.HandleFunc("/api/quests/stop-all", s.handleQuestsStopAll)
	mux.HandleFunc("/api/quests/jobs", s.handleQuestsJobs)
	mux.HandleFunc("/api/quests/", s.handleQuestsDynamic)
	mux.HandleFunc("/api/badges/credentials", s.handleBadgesCredentials)
	mux.HandleFunc("/api/badges/start", s.handleBadgesStart)
	mux.HandleFunc("/api/badges/status", s.handleBadgesStatus)
	mux.HandleFunc("/api/badges/stop", s.handleBadgesStop)
	mux.HandleFunc("/api/gateway/metrics", s.handleGatewayMetrics)
	mux.HandleFunc("/api/gateway/reconnect", s.handleGatewayReconnect)
	mux.HandleFunc("/api/logs", s.handleLogs)

	return s.corsMiddleware(mux)
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			origin = "*"
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Origin, X-Requested-With, Content-Type, Accept, Authorization, X-Admin-Key")

		// Security Hardening Headers
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-XSS-Protection", "1; mode=block")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
			r.Body = http.MaxBytesReader(w, r.Body, 10<<20) // 10MB request payload limit
		}

		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeDiscordError(w http.ResponseWriter, err error, fallbackStatus int) {
	status := fallbackStatus
	var apiErr *rest.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode > 0 {
		status = apiErr.StatusCode
	}
	writeJSON(w, status, map[string]any{"error": err.Error()})
}

func readJSONBody(r *http.Request) map[string]any {
	if r.Body == nil {
		return map[string]any{}
	}
	defer r.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body == nil {
		return map[string]any{}
	}
	return body
}

func extractToken(r *http.Request, body map[string]any) string {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if authHeader != "" {
		return utils.CleanToken(authHeader)
	}
	if tok, ok := body["token"].(string); ok && strings.TrimSpace(tok) != "" {
		return utils.CleanToken(tok)
	}
	for _, envKey := range []string{"DISCORD_QUEST_TOKEN", "TOKEN", "DISCORD_BOT_TOKEN"} {
		if val := strings.TrimSpace(os.Getenv(envKey)); val != "" {
			return utils.CleanToken(val)
		}
	}
	return ""
}

func extractSessionToken(r *http.Request, body map[string]any) string {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(authHeader, "Bearer ") {
		return strings.TrimSpace(authHeader[7:])
	}
	if q := strings.TrimSpace(r.URL.Query().Get("session")); q != "" {
		return q
	}
	if b, ok := body["sessionToken"].(string); ok && strings.TrimSpace(b) != "" {
		return strings.TrimSpace(b)
	}
	return ""
}

func getAllowedRedirectURIs() []string {
	raw := os.Getenv("DISCORD_REDIRECT_URIS")
	if raw == "" {
		raw = os.Getenv("DISCORD_REDIRECT_URI")
	}
	if raw == "" {
		raw = "http://localhost:5173,http://127.0.0.1:5173,https://arychi.xyz,https://dash.arychi.xyz"
	}
	var res []string
	for _, part := range strings.Split(raw, ",") {
		trimmed := strings.TrimRight(strings.TrimSpace(part), "/")
		if trimmed != "" {
			res = append(res, trimmed)
		}
	}
	hasLocalhost := false
	for _, a := range res {
		if strings.Contains(a, "localhost:5173") || strings.Contains(a, "127.0.0.1:5173") {
			hasLocalhost = true
			break
		}
	}
	if !hasLocalhost {
		res = append(res, "http://localhost:5173", "http://127.0.0.1:5173")
	}
	if len(res) == 0 {
		res = []string{"http://localhost:5173", "https://arychi.xyz"}
	}
	return res
}

func resolveRedirectURI(candidate string) string {
	allowed := getAllowedRedirectURIs()
	norm := strings.TrimRight(strings.TrimSpace(candidate), "/")
	if norm != "" {
		for _, a := range allowed {
			if strings.EqualFold(a, norm) {
				return a
			}
		}
		if strings.HasPrefix(norm, "http://localhost:") || strings.HasPrefix(norm, "http://127.0.0.1:") {
			return norm
		}
	}
	return allowed[0]
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	client := &wsClient{
		conn:    conn,
		sendCh:  make(chan []byte, 128),
		isAlive: true,
	}

	s.wsMu.Lock()
	s.wsClients[client] = true
	s.wsMu.Unlock()

	go client.writePump()

	utils.QuestLogs.Info("Client connected to WebSocket server.")

	conn.SetPongHandler(func(string) error {
		s.wsMu.Lock()
		client.isAlive = true
		s.wsMu.Unlock()
		return nil
	})

	initData := map[string]any{
		"jobs": s.QuestService.GetJobs(""),
		"logs": utils.QuestLogs.Recent(100),
	}

	_ = client.sendJSON(map[string]any{
		"type": "init",
		"data": initData,
	})

	defer func() {
		s.wsMu.Lock()
		delete(s.wsClients, client)
		s.wsMu.Unlock()
		close(client.sendCh)
	}()

	for {
		_, msgBytes, err := conn.ReadMessage()
		if err != nil {
			break
		}
		var msg map[string]any
		if json.Unmarshal(msgBytes, &msg) == nil {
			switch msg["type"] {
			case "ping":
				_ = client.sendJSON(map[string]any{
					"type":      "pong",
					"timestamp": time.Now().UnixMilli(),
				})
			case "get_init":
				_ = client.sendJSON(map[string]any{
					"type": "init",
					"data": map[string]any{
						"logs": utils.QuestLogs.Recent(50),
						"jobs": s.QuestService.GetJobs(""),
					},
				})
			}
		}
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"service":   "Discord Quest Backend",
		"uptime":    time.Since(s.startTime).Seconds(),
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleDiscordCredentialsLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Email          string `json:"email"`
		Password       string `json:"password"`
		Ticket         string `json:"ticket"`
		Code           string `json:"code"`
		CaptchaKey     string `json:"captchaKey"`
		CaptchaRqtoken string `json:"captchaRqtoken"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	var res services.DiscordLoginResult
	if strings.TrimSpace(body.Ticket) != "" && strings.TrimSpace(body.Code) != "" {
		res = services.VerifyDiscordMFAWithCaptcha(
			strings.TrimSpace(body.Ticket),
			strings.TrimSpace(body.Code),
			body.CaptchaKey,
			body.CaptchaRqtoken,
		)
	} else {
		email := strings.TrimSpace(body.Email)
		password := body.Password
		if email == "" || password == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Email và mật khẩu không được để trống"})
			return
		}
		res = services.LoginDiscordAccountWithCaptcha(email, password, body.CaptchaKey, body.CaptchaRqtoken)
	}

	if res.MFARequired {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"mfaRequired": true,
			"ticket":      res.Ticket,
			"error":       res.Error,
		})
		return
	}
	if res.CaptchaRequired {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              false,
			"captchaRequired": true,
			"captchaSitekey":  res.CaptchaSitekey,
			"captchaRqdata":   res.CaptchaRqdata,
			"captchaRqtoken":  res.CaptchaRqtoken,
			"captchaService":  res.CaptchaService,
			"error":           res.Error,
		})
		return
	}
	if !res.OK {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": res.Error})
		return
	}

	respPayload := map[string]any{
		"ok":     true,
		"token":  res.Token,
		"cookie": res.Cookie,
	}
	if res.User != nil && res.User.ID != "" {
		account, sub := s.saveVerifiedDiscordToken(res.User, res.Token, nil)
		respPayload["sessionToken"] = account.SessionToken
		respPayload["account"] = account
		respPayload["subscription"] = sub
	}
	writeJSON(w, http.StatusOK, respPayload)
}

func (s *Server) saveVerifiedDiscordToken(u *services.DiscordCheckedUser, token string, reqHeaders map[string]string) (database.AccountRecord, *database.SubscriptionStatusDTO) {
	if len(reqHeaders) > 0 {
		rest.RegisterTokenHeaders(token, reqHeaders)
		go func() { _ = rest.SaveTokenHeadersVault("database") }()
		if ck := strings.TrimSpace(reqHeaders["cookie"]); ck != "" {
			st := spoofer.LoadState()
			st.Token = utils.CleanToken(token)
			st.Cookie = ck
			_ = st.Save()
		}
	}
	emailVal := u.Email
	if emailVal == "" {
		emailVal = fmt.Sprintf("%s@discord.token", u.Username)
	}
	account := s.SubscriptionManager.UpsertOAuthAccount(database.UpsertOAuthInput{
		ID:        u.ID,
		Provider:  "discord",
		Username:  u.Username,
		Email:     emailVal,
		AvatarURL: u.AvatarURL,
		Token:     token,
	})
	s.UserManager.SaveUser(database.StoredUser{
		ID:            u.ID,
		Username:      u.Username,
		Discriminator: u.Discriminator,
		AvatarURL:     u.AvatarURL,
		Email:         emailVal,
		Token:         token,
		Type:          "user",
	})
	go s.EnsureGateway(token)
	sub := s.SubscriptionManager.ComputeSubscriptionStatus(&account)
	return account, sub
}

func (s *Server) handleDiscordWebStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if s.webLoginLauncher == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "Cửa sổ Discord Web chỉ khả dụng trong ứng dụng desktop native.",
		})
		return
	}

	s.webLoginMu.Lock()
	if s.webLoginSessions == nil {
		s.webLoginSessions = make(map[string]*discordWebLoginSession)
	}
	for k, existing := range s.webLoginSessions {
		if existing.Status == "pending" && existing.closeFn != nil {
			existing.Status = "cancelled"
			go existing.closeFn()
		}
		if time.Since(existing.CreatedAt) > 10*time.Minute {
			delete(s.webLoginSessions, k)
		}
	}

	sessionID := uuid.NewString()
	sess := &discordWebLoginSession{
		ID:        sessionID,
		Status:    "pending",
		CreatedAt: time.Now(),
	}
	s.webLoginSessions[sessionID] = sess
	s.webLoginMu.Unlock()

	closeFn := s.webLoginLauncher(
		sessionID,
		func(rawToken string, reqHeaders map[string]string) {
			sess.doneOnce.Do(func() {
				checked, decoded, err := services.CheckDiscordToken(rawToken, reqHeaders)
				if err != nil {
					s.webLoginMu.Lock()
					sess.Status = "error"
					sess.Error = fmt.Sprintf("Xác thực token từ Discord Web thất bại: %v", err)
					s.webLoginMu.Unlock()
					utils.QuestLogs.Warn("[DiscordWeb] Token verification failed: %v", err)
					return
				}

				account, sub := s.saveVerifiedDiscordToken(checked, decoded, reqHeaders)
				s.webLoginMu.Lock()
				sess.Status = "completed"
				sess.Token = decoded
				sess.SessionToken = account.SessionToken
				sess.Account = &account
				sess.Subscription = sub
				s.webLoginMu.Unlock()
				utils.QuestLogs.Success("[DiscordWeb] Đã lấy & xác thực token @%s (%s) qua Discord Web.", checked.Username, checked.ID)
			})
		},
		func() {
			s.webLoginMu.Lock()
			if sess.Status == "pending" {
				sess.Status = "cancelled"
			}
			s.webLoginMu.Unlock()
		},
	)

	s.webLoginMu.Lock()
	sess.closeFn = closeFn
	s.webLoginMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"sessionId": sessionID,
		"status":    "pending",
	})
}

func (s *Server) handleDiscordWebStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	sessionID := strings.TrimSpace(r.URL.Query().Get("sessionId"))
	if sessionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sessionId is required"})
		return
	}

	s.webLoginMu.Lock()
	defer s.webLoginMu.Unlock()
	sess, ok := s.webLoginSessions[sessionID]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"status": "expired", "error": "Phiên Discord Web không tồn tại hoặc đã hết hạn"})
		return
	}

	resp := map[string]any{
		"ok":     true,
		"status": sess.Status,
	}
	if sess.Status == "completed" && sess.Account != nil {
		resp["token"] = sess.Token
		resp["sessionToken"] = sess.SessionToken
		resp["account"] = sess.Account
		resp["subscription"] = sess.Subscription
	} else if sess.Error != "" {
		resp["error"] = sess.Error
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDiscordWebCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	sessionID, _ := body["sessionId"].(string)
	sessionID = strings.TrimSpace(sessionID)

	var fn func()
	s.webLoginMu.Lock()
	if sessionID != "" {
		if sess, ok := s.webLoginSessions[sessionID]; ok {
			if sess.Status == "pending" {
				sess.Status = "cancelled"
			}
			fn = sess.closeFn
		}
	}
	s.webLoginMu.Unlock()
	if fn != nil {
		fn()
	}

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDiscordQRStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	res, err := services.StartDiscordQRLogin()
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"sessionId": res.SessionID,
		"qrUrl":     res.QRURL,
		"qrImage":   res.QRImage,
		"status":    res.Status,
	})
}

func (s *Server) handleDiscordQRStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	sessionID := strings.TrimSpace(r.URL.Query().Get("sessionId"))
	if sessionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing sessionId"})
		return
	}
	res, ok := services.GetDiscordQRStatus(sessionID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "QR session not found"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDiscordQRCaptcha(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		SessionID  string `json:"sessionId"`
		CaptchaKey string `json:"captchaKey"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if strings.TrimSpace(body.SessionID) == "" || strings.TrimSpace(body.CaptchaKey) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Thiếu sessionId hoặc captchaKey"})
		return
	}
	res, err := services.SubmitDiscordQRCaptcha(strings.TrimSpace(body.SessionID), strings.TrimSpace(body.CaptchaKey))
	if err != nil && !res.CaptchaRequired {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDiscordQRCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if strings.TrimSpace(body.SessionID) != "" {
		services.CancelDiscordQRLogin(strings.TrimSpace(body.SessionID))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleOAuthConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	discordClientID := strings.TrimSpace(os.Getenv("DISCORD_CLIENT_ID"))
	discordBotToken := strings.TrimSpace(os.Getenv("DISCORD_BOT_TOKEN"))
	candidate := r.URL.Query().Get("redirectUri")
	if candidate == "" {
		candidate = r.Header.Get("Origin")
	}
	discordRedirectURI := resolveRedirectURI(candidate)

	var botInfo map[string]any
	if discordBotToken != "" {
		httpClient := &http.Client{Timeout: 8 * time.Second}
		req, err := http.NewRequest(http.MethodGet, "https://discord.com/api/v10/users/@me", nil)
		if err == nil {
			req.Header.Set("Authorization", "Bot "+discordBotToken)
			if resp, err := httpClient.Do(req); err == nil {
				defer resp.Body.Close()
				var bData struct {
					ID       string  `json:"id"`
					Username string  `json:"username"`
					Avatar   *string `json:"avatar"`
				}
				if json.NewDecoder(resp.Body).Decode(&bData) == nil && bData.ID != "" {
					var avatarURL any
					if bData.Avatar != nil && *bData.Avatar != "" {
						avatarURL = fmt.Sprintf("https://cdn.discordapp.com/avatars/%s/%s.png", bData.ID, *bData.Avatar)
					}
					botInfo = map[string]any{
						"id":        bData.ID,
						"username":  bData.Username,
						"avatarUrl": avatarURL,
					}
				}
			}
		}
	}

	var clientIDVal any
	var authURLVal any
	var botInviteURLVal any
	if discordClientID != "" {
		clientIDVal = discordClientID
		authURLVal = fmt.Sprintf(
			"https://discord.com/oauth2/authorize?client_id=%s&response_type=code&redirect_uri=%s&scope=identify+guilds+guilds.join+email",
			url.QueryEscape(discordClientID),
			url.QueryEscape(discordRedirectURI),
		)
		botInviteURLVal = fmt.Sprintf(
			"https://discord.com/oauth2/authorize?client_id=%s&permissions=8&scope=bot+applications.commands",
			url.QueryEscape(discordClientID),
		)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"plan": map[string]any{
			"id":   database.PlanID,
			"name": database.PlanName,
		},
		"oauth": map[string]any{
			"discordConfigured":    discordClientID != "" || discordBotToken != "",
			"discordClientId":      clientIDVal,
			"discordBotConfigured": discordBotToken != "",
			"botInfo":              botInfo,
			"discordAuthUrl":       authURLVal,
			"discordBotInviteUrl":  botInviteURLVal,
		},
	})
}

var nonAlphaNumRe = regexp.MustCompile(`[^a-z0-9]`)

func (s *Server) exchangeDiscordOAuthCode(code, redirectCandidate string) (database.AccountRecord, *database.SubscriptionStatusDTO, int, string) {
	clientID := strings.TrimSpace(os.Getenv("DISCORD_CLIENT_ID"))
	clientSecret := strings.TrimSpace(os.Getenv("DISCORD_CLIENT_SECRET"))
	if clientID == "" || clientSecret == "" {
		utils.QuestLogs.Error("[OAuth2] Thiếu DISCORD_CLIENT_ID hoặc DISCORD_CLIENT_SECRET trong .env")
		return database.AccountRecord{}, nil, http.StatusInternalServerError, "Máy chủ chưa cấu hình DISCORD_CLIENT_SECRET nên không thể hoàn tất đăng nhập Discord."
	}

	httpClient := &http.Client{Timeout: 15 * time.Second}
	redirectURI := resolveRedirectURI(redirectCandidate)

	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)

	tokenReq, _ := http.NewRequest(http.MethodPost, "https://discord.com/api/v10/oauth2/token", strings.NewReader(form.Encode()))
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	tokenResp, err := httpClient.Do(tokenReq)
	if err != nil {
		return database.AccountRecord{}, nil, http.StatusBadRequest, "Mã xác thực Discord OAuth2 không hợp lệ hoặc đã hết hạn"
	}
	defer tokenResp.Body.Close()

	var tokenData map[string]any
	_ = json.NewDecoder(tokenResp.Body).Decode(&tokenData)
	oauthAccessToken, _ := tokenData["access_token"].(string)
	if oauthAccessToken == "" {
		errDesc, _ := tokenData["error_description"].(string)
		if errDesc == "" {
			errDesc, _ = tokenData["error"].(string)
		}
		if errDesc == "" {
			errDesc = "Mã xác thực Discord OAuth2 không hợp lệ hoặc đã hết hạn"
		}
		return database.AccountRecord{}, nil, http.StatusBadRequest, errDesc
	}

	userReq, _ := http.NewRequest(http.MethodGet, "https://discord.com/api/v10/users/@me", nil)
	userReq.Header.Set("Authorization", "Bearer "+oauthAccessToken)
	userResp, err := httpClient.Do(userReq)
	if err != nil {
		return database.AccountRecord{}, nil, http.StatusBadRequest, "Không thể truy xuất thông tin tài khoản từ Discord API"
	}
	defer userResp.Body.Close()

	var userData struct {
		ID         string  `json:"id"`
		Username   string  `json:"username"`
		GlobalName string  `json:"global_name"`
		Email      string  `json:"email"`
		Avatar     *string `json:"avatar"`
	}
	_ = json.NewDecoder(userResp.Body).Decode(&userData)
	if userData.ID == "" {
		return database.AccountRecord{}, nil, http.StatusBadRequest, "Không thể truy xuất thông tin tài khoản từ Discord API"
	}

	id := userData.ID
	username := userData.GlobalName
	if username == "" {
		username = userData.Username
	}
	email := userData.Email
	if email == "" {
		email = fmt.Sprintf("%s@discord.oauth", userData.Username)
	}
	var avatarURL *string
	if userData.Avatar != nil && *userData.Avatar != "" {
		av := fmt.Sprintf("https://cdn.discordapp.com/avatars/%s/%s.png", id, *userData.Avatar)
		avatarURL = &av
	}

	botToken := strings.TrimSpace(os.Getenv("DISCORD_BOT_TOKEN"))
	guildID := strings.TrimSpace(os.Getenv("GUILD_ID"))
	if botToken != "" && guildID != "" {
		joinBody, _ := json.Marshal(map[string]string{"access_token": oauthAccessToken})
		joinReq, err := http.NewRequest(
			http.MethodPut,
			fmt.Sprintf("https://discord.com/api/v10/guilds/%s/members/%s", guildID, id),
			bytes.NewReader(joinBody),
		)
		if err == nil {
			joinReq.Header.Set("Authorization", "Bot "+botToken)
			joinReq.Header.Set("Content-Type", "application/json")
			if joinResp, err := httpClient.Do(joinReq); err == nil {
				_ = joinResp.Body.Close()
				utils.QuestLogs.Info("[Bot OAuth2] Đã kết nạp user @%s (%s) vào Guild %s qua Bot Token", username, id, guildID)
			} else {
				utils.QuestLogs.Warn("[Bot OAuth2] Không thể tự động thêm user vào server: %v", err)
			}
		}
	}

	account := s.SubscriptionManager.UpsertOAuthAccount(database.UpsertOAuthInput{
		ID:        id,
		Provider:  "discord",
		Username:  username,
		Email:     email,
		AvatarURL: avatarURL,
		Token:     "",
	})
	sub := s.SubscriptionManager.ComputeSubscriptionStatus(&account)
	utils.QuestLogs.Success("[OAuth2] User @%s (%s) authenticated via browser OAuth2.", account.Username, strings.ToUpper(account.Provider))
	return account, sub, http.StatusOK, ""
}

func (s *Server) handleOAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	body := readJSONBody(r)
	provider := "discord"
	code, _ := body["code"].(string)
	accessToken, _ := body["accessToken"].(string)

	id := strings.TrimSpace(fmt.Sprintf("%v", body["id"]))
	if body["id"] == nil {
		id = ""
	}
	username := strings.TrimSpace(fmt.Sprintf("%v", body["username"]))
	if body["username"] == nil {
		username = ""
	}
	email := strings.TrimSpace(fmt.Sprintf("%v", body["email"]))
	if body["email"] == nil {
		email = ""
	}
	var avatarURL *string
	if av, ok := body["avatarUrl"].(string); ok && av != "" {
		avatarURL = &av
	}

	if code != "" {
		redirectCandidate, _ := body["redirectUri"].(string)
		account, sub, statusCode, errMsg := s.exchangeDiscordOAuthCode(code, redirectCandidate)
		if errMsg != "" {
			writeJSON(w, statusCode, map[string]any{"error": errMsg})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"success":      true,
			"sessionToken": account.SessionToken,
			"account":      account,
			"subscription": sub,
		})
		return
	} else if accessToken != "" {
		checked, decoded, err := services.CheckDiscordToken(accessToken, nil)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Token tài khoản Discord không hợp lệ hoặc đã hết hạn"})
			return
		}
		accessToken = decoded
		id = checked.ID
		username = checked.Username
		email = checked.Email
		if email == "" {
			email = fmt.Sprintf("%s@discord.token", checked.Username)
		}
		avatarURL = checked.AvatarURL
	}

	if username == "" && email != "" {
		username = strings.Split(email, "@")[0]
	}
	if username == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Vui lòng nhập tên tài khoản hoặc email hợp lệ"})
		return
	}
	if id == "" {
		sourceSlug := email
		if sourceSlug == "" {
			sourceSlug = username
		}
		cleanSlug := nonAlphaNumRe.ReplaceAllString(strings.ToLower(sourceSlug), "")
		id = "dc_" + cleanSlug
	}
	if email == "" {
		email = fmt.Sprintf("%s@%s.oauth", username, provider)
	}

	account := s.SubscriptionManager.UpsertOAuthAccount(database.UpsertOAuthInput{
		ID:        id,
		Provider:  provider,
		Username:  username,
		Email:     email,
		AvatarURL: avatarURL,
		Token:     accessToken,
	})
	if accessToken != "" {
		s.UserManager.SaveUser(database.StoredUser{
			ID:        id,
			Username:  username,
			AvatarURL: avatarURL,
			Email:     email,
			Token:     accessToken,
			Type:      "user",
		})
	}
	sub := s.SubscriptionManager.ComputeSubscriptionStatus(&account)
	utils.QuestLogs.Success("[OAuth2] User @%s (%s) authenticated and linked with Bot.", account.Username, strings.ToUpper(account.Provider))

	writeJSON(w, http.StatusOK, map[string]any{
		"success":      true,
		"sessionToken": account.SessionToken,
		"account":      account,
		"subscription": sub,
	})
}

func (s *Server) handleSubscriptionVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	sessionToken := extractSessionToken(r, nil)
	account := s.SubscriptionManager.GetAccountBySession(sessionToken)
	if account == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"verified":      false,
			"authenticated": false,
			"hasActivePlan": false,
			"daysRemaining": 0,
			"domainTarget":  "dash.arychi.xyz",
			"account":       nil,
			"subscription":  nil,
		})
		return
	}

	sub := s.SubscriptionManager.ComputeSubscriptionStatus(account)
	hasActive := sub != nil && sub.IsActive
	daysRem := 0
	if sub != nil {
		daysRem = sub.DaysRemaining
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"verified":      hasActive,
		"authenticated": true,
		"hasActivePlan": hasActive,
		"daysRemaining": daysRem,
		"domainTarget":  "dash.arychi.xyz",
		"account":       account,
		"subscription":  sub,
	})
}

func (s *Server) handleSubscriptionGrant(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	callerSession := extractSessionToken(r, nil)
	caller := s.SubscriptionManager.GetAccountBySession(callerSession)
	adminKey := r.Header.Get("X-Admin-Key")
	configuredKey := strings.TrimSpace(os.Getenv("ADMIN_KEY"))

	isAdmin := false
	if configuredKey != "" && adminKey == configuredKey {
		isAdmin = true
	} else if caller != nil && s.SubscriptionManager.IsAdmin(caller) {
		isAdmin = true
	}

	if !isAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "Truy cập bị từ chối: Chỉ quản trị viên (Admin) mới có quyền cấp thời hạn gói.",
		})
		return
	}

	body := readJSONBody(r)
	userID := ""
	if body["userId"] != nil {
		userID = strings.TrimSpace(fmt.Sprintf("%v", body["userId"]))
	}
	if userID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Missing userId"})
		return
	}

	months := 12
	if mVal, ok := body["months"].(float64); ok && int(mVal) >= 1 {
		months = int(mVal)
	} else if mStr, ok := body["months"].(string); ok {
		if parsed, err := strconv.Atoi(mStr); err == nil && parsed >= 1 {
			months = parsed
		}
	}

	customKey := ""
	if lk, ok := body["licenseKey"].(string); ok {
		customKey = strings.TrimSpace(lk)
	}

	res := s.SubscriptionManager.GrantSubscription(userID, months, customKey)
	if res == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": "Tài khoản không tồn tại hoặc phiên đăng nhập không hợp lệ",
		})
		return
	}

	utils.QuestLogs.Success("[VIP Grant] Đã cấp quyền truy cập (+%d tháng) cho tài khoản @%s (ID: %s)", months, res.Account.Username, userID)
	writeJSON(w, http.StatusOK, map[string]any{
		"success":      true,
		"account":      res.Account,
		"subscription": res.Subscription,
	})
}

func (s *Server) handleAccountTokens(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body := readJSONBody(r)
	sessionToken := extractSessionToken(r, body)
	account := s.SubscriptionManager.GetAccountBySession(sessionToken)
	if account == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": "Phiên đăng nhập không hợp lệ. Vui lòng đăng nhập lại.",
		})
		return
	}

	var update database.AccountTokensUpdate
	var questTokenVal string
	if v, ok := body["questToken"].(string); ok {
		update.QuestToken = &v
		questTokenVal = strings.TrimSpace(v)
	}
	if v, ok := body["streamMainToken"].(string); ok {
		update.StreamMainToken = &v
	}
	if v, ok := body["streamViewerToken"].(string); ok {
		update.StreamViewerToken = &v
	}
	if v, ok := body["streamGuildId"].(string); ok {
		update.StreamGuildID = &v
	}
	if v, ok := body["streamChannelId"].(string); ok {
		update.StreamChannelID = &v
	}
	if v, ok := body["prefix"].(string); ok {
		update.Prefix = &v
	}
	if v, ok := body["commandChannelId"].(string); ok {
		update.CommandChannelID = &v
	}
	if v, ok := body["adminIds"].(string); ok {
		update.AdminIDs = &v
	}

	var verifiedDiscordUser *rest.VerifiedUser
	if questTokenVal != "" {
		check := s.QuestService.VerifyToken(r.Context(), questTokenVal, "")
		if !check.Valid || check.User == nil {
			errMsg := check.Error
			if errMsg == "" {
				errMsg = "Token tài khoản Discord (Quest/Giờ chơi) không hợp lệ hoặc đã hết hạn."
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": errMsg})
			return
		}
		verifiedDiscordUser = check.User
	}

	updated := s.SubscriptionManager.UpdateAccountTokens(account.ID, update)

	if (update.StreamMainToken != nil && *update.StreamMainToken != "") ||
		(update.StreamViewerToken != nil && *update.StreamViewerToken != "") {
		go func() {
			forwardPayload, _ := json.Marshal(map[string]any{
				"mainToken":      body["streamMainToken"],
				"viewerToken":    body["streamViewerToken"],
				"guildId":        body["streamGuildId"],
				"videoChannelId": body["streamChannelId"],
				"prefix":         body["prefix"],
				"cmdChannelId":   body["commandChannelId"],
				"adminIds":       body["adminIds"],
			})
			client := &http.Client{Timeout: 5 * time.Second}
			resp, err := client.Post("http://localhost:3000/api/config/tokens", "application/json", bytes.NewReader(forwardPayload))
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
	}

	utils.QuestLogs.Info("Đã lưu cấu hình Token thành công cho tài khoản @%s.", account.Username)
	writeJSON(w, http.StatusOK, map[string]any{
		"success":             true,
		"account":             updated,
		"verifiedDiscordUser": verifiedDiscordUser,
		"subscription":        s.SubscriptionManager.ComputeSubscriptionStatus(updated),
	})
}

func (s *Server) handleAuthVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Token is required"})
		return
	}

	preferredType, _ := body["type"].(string)
	saveToData := true
	if sVal, ok := body["saveToData"].(bool); ok {
		saveToData = sVal
	}

	result := s.QuestService.VerifyToken(r.Context(), token, preferredType)
	if !result.Valid || result.User == nil {
		writeJSON(w, http.StatusUnauthorized, result)
		return
	}

	var savedUser *database.StoredUser
	if saveToData {
		accType := result.User.Type
		if accType == "" {
			if result.User.Bot {
				accType = "bot"
			} else {
				accType = "user"
			}
		}
		saved := s.UserManager.SaveUser(database.SaveUserInput{
			ID:            result.User.ID,
			Username:      result.User.Username,
			Discriminator: result.User.Discriminator,
			AvatarURL:     result.User.AvatarURL,
			Email:         result.User.Email,
			Token:         token,
			Type:          accType,
			Bot:           result.User.Bot,
		})
		savedUser = &saved
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"valid":     true,
		"user":      result.User,
		"savedUser": savedUser,
	})
}

func (s *Server) handleAuthUsers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	users := s.UserManager.GetAllUsers()
	active := s.UserManager.GetActiveUser()
	var activeID any
	if active != nil {
		activeID = active.ID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users":        users,
		"activeUserId": activeID,
	})
}

func (s *Server) handleAuthUserDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/auth/users/")
	ok := s.UserManager.DeleteUser(id)
	writeJSON(w, http.StatusOK, map[string]any{"success": ok})
}

func (s *Server) handleAuthCurrent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	active := s.UserManager.GetActiveUser()
	writeJSON(w, http.StatusOK, map[string]any{"user": active})
}

func (s *Server) handleAuthSwitch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body := readJSONBody(r)
	id, _ := body["id"].(string)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "User ID is required"})
		return
	}
	user := s.UserManager.SetActiveUser(id)
	if user == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "User not found in database"})
		return
	}
	account := s.SubscriptionManager.UpsertOAuthAccount(database.UpsertOAuthInput{
		ID:        user.ID,
		Provider:  "discord",
		Username:  user.Username,
		Email:     user.Email,
		AvatarURL: user.AvatarURL,
		Token:     user.Token,
	})
	sub := s.SubscriptionManager.ComputeSubscriptionStatus(&account)
	writeJSON(w, http.StatusOK, map[string]any{
		"success":      true,
		"user":         user,
		"sessionToken": account.SessionToken,
		"account":      account,
		"subscription": sub,
	})
}

func (s *Server) handleAuthUsersCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	targetID, _ := body["id"].(string)
	users := s.UserManager.GetAllUsers()

	type checkResult struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Live     bool   `json:"live"`
		Verified bool   `json:"verified"`
		Error    string `json:"error,omitempty"`
	}
	results := make([]checkResult, 0)
	for _, u := range users {
		if targetID != "" && u.ID != targetID {
			continue
		}
		if u.Token == "" {
			results = append(results, checkResult{ID: u.ID, Username: u.Username, Live: false, Error: "Thiếu token"})
			continue
		}
		rc := rest.NewClient(u.Token)
		info, err := rc.GetUserInfo(r.Context())
		if err != nil || info == nil || info.ID == "" {
			errMsg := "Token hết hạn hoặc bị khóa"
			if err != nil {
				errMsg = err.Error()
			}
			results = append(results, checkResult{ID: u.ID, Username: u.Username, Live: false, Error: errMsg})
			continue
		}
		av := rest.FormatAvatarURL(info.ID, info.Discriminator, info.Avatar)
		s.UserManager.SaveUser(database.StoredUser{
			ID:            info.ID,
			Username:      info.Username,
			Discriminator: info.Discriminator,
			AvatarURL:     &av,
			Email:         u.Email,
			Token:         u.Token,
			Type:          "user",
		})
		results = append(results, checkResult{
			ID:       info.ID,
			Username: info.Username,
			Live:     true,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) handleAuthUsersImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Tokens []string `json:"tokens"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	imported := 0
	failed := make([]string, 0)
	for _, rawTok := range body.Tokens {
		tok := utils.CleanToken(rawTok)
		if tok == "" {
			continue
		}
		rc := rest.NewClient(tok)
		info, err := rc.GetUserInfo(r.Context())
		if err != nil || info == nil || info.ID == "" {
			masked := tok
			if len(masked) > 12 {
				masked = masked[:6] + "..." + masked[len(masked)-4:]
			}
			failed = append(failed, masked)
			continue
		}
		av := rest.FormatAvatarURL(info.ID, info.Discriminator, info.Avatar)
		email := fmt.Sprintf("%s@discord.oauth", info.Username)
		s.UserManager.SaveUser(database.StoredUser{
			ID:            info.ID,
			Username:      info.Username,
			Discriminator: info.Discriminator,
			AvatarURL:     &av,
			Email:         email,
			Token:         tok,
			Type:          "user",
		})
		s.SubscriptionManager.UpsertOAuthAccount(database.UpsertOAuthInput{
			ID:        info.ID,
			Provider:  "discord",
			Username:  info.Username,
			Email:     email,
			AvatarURL: &av,
			Token:     tok,
		})
		imported++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"imported": imported,
		"failed":   failed,
	})
}

func (s *Server) handleVoiceStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalVoiceAFK.Status())
}

func (s *Server) handleVoiceStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	guildID, _ := body["guildId"].(string)
	channelID, _ := body["channelId"].(string)
	selfMute, _ := body["selfMute"].(bool)
	selfDeaf, _ := body["selfDeaf"].(bool)
	autoReconnect := true
	if v, ok := body["autoReconnect"].(bool); ok {
		autoReconnect = v
	}

	st, err := services.GlobalVoiceAFK.Start(token, strings.TrimSpace(guildID), strings.TrimSpace(channelID), selfMute, selfDeaf, autoReconnect)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleVoiceStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalVoiceAFK.Stop())
}

func (s *Server) handleVoiceGuilds(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Token is required"})
		return
	}
	guilds, err := services.GetVoiceGuilds(r.Context(), token)
	if err != nil {
		writeDiscordError(w, err, http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"guilds": guilds})
}

func (s *Server) handleVoiceChannels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	guildID, _ := body["guildId"].(string)
	if token == "" || strings.TrimSpace(guildID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Token and guildId are required"})
		return
	}
	channels, err := services.GetVoiceChannels(r.Context(), token, strings.TrimSpace(guildID))
	if err != nil {
		writeDiscordError(w, err, http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": channels})
}

func (s *Server) handleVoiceSoundboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	guildID, _ := body["guildId"].(string)
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Token is required"})
		return
	}
	sounds, err := services.ListSoundboardSounds(r.Context(), token, strings.TrimSpace(guildID))
	if err != nil {
		writeDiscordError(w, err, http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sounds": sounds})
}

func (s *Server) handleVoiceSoundboardPlay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	channelID, _ := body["channelId"].(string)
	soundID, _ := body["soundId"].(string)
	sourceGuildID, _ := body["sourceGuildId"].(string)
	if err := services.PlaySoundboardSound(r.Context(), token, strings.TrimSpace(channelID), strings.TrimSpace(soundID), strings.TrimSpace(sourceGuildID)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleterDMs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Token is required"})
		return
	}
	dms, err := services.ListDMChannels(r.Context(), token)
	if err != nil {
		writeDiscordError(w, err, http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dms": dms})
}

func (s *Server) handleDeleterStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalMessageDeleter.Status())
}

func (s *Server) handleDeleterStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	mode, _ := body["mode"].(string)
	targetID, _ := body["targetId"].(string)
	limit := 0
	if v, ok := body["limit"].(float64); ok {
		limit = int(v)
	}
	minDelayMs := 500
	if v, ok := body["minDelayMs"].(float64); ok {
		minDelayMs = int(v)
	}
	maxDelayMs := 1200
	if v, ok := body["maxDelayMs"].(float64); ok {
		maxDelayMs = int(v)
	}

	st, err := services.GlobalMessageDeleter.Start(token, mode, targetID, limit, minDelayMs, maxDelayMs)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleDeleterStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalMessageDeleter.Stop())
}

func (s *Server) handleToolsCleanupStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalAccountCleanup.Status())
}

func (s *Server) handleToolsCleanupStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	action, _ := body["action"].(string)
	deleteOwned, _ := body["deleteOwned"].(bool)
	st, err := services.GlobalAccountCleanup.Start(token, action, deleteOwned)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleToolsCleanupStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalAccountCleanup.Stop())
}

func (s *Server) handleToolsGuildsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Token is required"})
		return
	}
	guilds, err := services.ListAccountGuilds(r.Context(), token)
	if err != nil {
		writeDiscordError(w, err, http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"guilds": guilds})
}

func (s *Server) handleToolsGuildLeave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	guildID, _ := body["guildId"].(string)
	deleteOwned, _ := body["deleteOwned"].(bool)
	isOwner, _ := body["isOwner"].(bool)
	if token == "" || strings.TrimSpace(guildID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Token and guildId are required"})
		return
	}
	if err := services.LeaveSingleGuild(r.Context(), token, strings.TrimSpace(guildID), deleteOwned, isOwner); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleToolsRelationshipsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	kind, _ := body["kind"].(string)
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Token is required"})
		return
	}
	if kind != "blocked" {
		kind = "friends"
	}
	items, err := services.ListAccountRelationships(r.Context(), token, kind)
	if err != nil {
		writeDiscordError(w, err, http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleToolsRelationshipDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	userID, _ := body["userId"].(string)
	if token == "" || strings.TrimSpace(userID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Token and userId are required"})
		return
	}
	if err := services.DeleteSingleRelationship(r.Context(), token, strings.TrimSpace(userID)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleToolsHypeSquad(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	houseID := 0
	if v, ok := body["houseId"].(float64); ok {
		houseID = int(v)
	}
	if err := services.SetHypeSquadHouse(r.Context(), token, houseID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "houseId": houseID})
}

func (s *Server) handleToolsProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	presence, _ := body["presence"].(string)
	customText, _ := body["customText"].(string)
	emoji, _ := body["emoji"].(string)
	bio, _ := body["bio"].(string)
	if err := services.UpdateProfileSettings(r.Context(), token, presence, customText, emoji, bio); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleToolsLyricStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalLyricStatus.Status())
}

func (s *Server) handleToolsLyricStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Token       string   `json:"token"`
		Lines       []string `json:"lines"`
		Emoji       string   `json:"emoji"`
		Presence    string   `json:"presence"`
		IntervalSec int      `json:"intervalSec"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	token := utils.CleanToken(body.Token)
	st, err := services.GlobalLyricStatus.Start(token, body.Lines, body.Emoji, body.Presence, body.IntervalSec)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleToolsLyricStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	writeJSON(w, http.StatusOK, services.GlobalLyricStatus.Stop(token))
}

func (s *Server) handleSystemShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Đang tắt Hachiiro Tool..."})
	if s.onShutdown != nil {
		go func() {
			time.Sleep(200 * time.Millisecond)
			s.onShutdown()
		}()
	}
}

func (s *Server) handleSystemUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.CheckForGitHubUpdate(r.Context()))
}

func (s *Server) handleSystemUpdateApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		DownloadURL string `json:"downloadUrl"`
		SHA256      string `json:"sha256"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	dlURL := strings.TrimSpace(body.DownloadURL)
	sha := strings.TrimSpace(body.SHA256)
	if dlURL == "" {
		check := services.CheckForGitHubUpdate(r.Context())
		if !check.UpdateAvailable || check.DownloadURL == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Không tìm thấy bản cập nhật mới từ GitHub"})
			return
		}
		dlURL = check.DownloadURL
		sha = check.ExpectedSHA256
	}
	if err := services.ApplyGitHubUpdate(r.Context(), dlURL, sha, s.onShutdown); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "Đã tải bản cập nhật xong. Đang khởi động lại Hachiiro Tool...",
	})
}

func (s *Server) handleClonerStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalServerCloner.Status())
}

func (s *Server) handleClonerStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Token         string `json:"token"`
		SourceID      string `json:"sourceId"`
		DestID        string `json:"destId"`
		NewName       string `json:"newName"`
		CloneRoles    bool   `json:"cloneRoles"`
		CloneChannels bool   `json:"cloneChannels"`
		CloneEmojis   bool   `json:"cloneEmojis"`
		ClearDest     bool   `json:"clearDest"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	st, err := services.GlobalServerCloner.Start(
		utils.CleanToken(body.Token),
		body.SourceID,
		body.DestID,
		body.NewName,
		body.CloneRoles,
		body.CloneChannels,
		body.CloneEmojis,
		body.ClearDest,
	)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleClonerStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalServerCloner.Stop())
}

func (s *Server) handleNitroSniperStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalNitroSniper.Status())
}

func (s *Server) handleNitroSniperStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		ClaimToken   string   `json:"claimToken"`
		ListenTokens []string `json:"listenTokens"`
		WebhookURL   string   `json:"webhookUrl"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	st, err := services.GlobalNitroSniper.Start(body.ClaimToken, body.ListenTokens, body.WebhookURL)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleNitroSniperStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalNitroSniper.Stop())
}

func (s *Server) handleVanitySniperStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalVanitySniper.Status())
}

func (s *Server) handleVanitySniperStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Token         string `json:"token"`
		TargetGuildID string `json:"targetGuildId"`
		VanityCode    string `json:"vanityCode"`
		IntervalMs    int    `json:"intervalMs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	st, err := services.GlobalVanitySniper.Start(body.Token, body.TargetGuildID, body.VanityCode, body.IntervalMs)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleVanitySniperStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalVanitySniper.Stop())
}

func (s *Server) handleVoiceAudioFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": services.ListAudioFiles()})
}

func (s *Server) handleVoiceAudioStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalVoiceAudio.Status())
}

func (s *Server) handleVoiceAudioPlay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Token     string `json:"token"`
		GuildID   string `json:"guildId"`
		ChannelID string `json:"channelId"`
		Source    string `json:"source"`
		Loop      bool   `json:"loop"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	st, err := services.GlobalVoiceAudio.Play(body.Token, body.GuildID, body.ChannelID, body.Source, body.Loop)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleVoiceAudioStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, services.GlobalVoiceAudio.Stop())
}

func (s *Server) handleQuestsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Token is required"})
		return
	}
	data, err := s.QuestService.FetchQuests(r.Context(), token)
	if err != nil {
		writeDiscordError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleQuestsStartAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Token is required"})
		return
	}
	jobs, err := s.QuestService.StartAllQuests(r.Context(), token)
	if err != nil {
		writeDiscordError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":      true,
		"startedCount": len(jobs),
		"jobs":         jobs,
	})
}

func (s *Server) handleQuestsStopAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Token is required"})
		return
	}
	stoppedCount := s.QuestService.StopAllQuests(token)
	writeJSON(w, http.StatusOK, map[string]any{
		"success":      true,
		"stoppedCount": stoppedCount,
	})
}

func (s *Server) handleQuestsJobs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	jobs := s.QuestService.GetJobs(token)
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) handleQuestsDynamic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	sub := strings.TrimPrefix(r.URL.Path, "/api/quests/")
	parts := strings.Split(strings.Trim(sub, "/"), "/")
	if len(parts) != 2 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	questID := parts[0]
	action := parts[1]

	body := readJSONBody(r)
	token := extractToken(r, body)
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Token is required"})
		return
	}

	switch action {
	case "enroll":
		dto, err := s.QuestService.EnrollQuest(r.Context(), token, questID)
		if err != nil {
			writeDiscordError(w, err, http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "quest": dto})
	case "start":
		job, err := s.QuestService.StartQuest(r.Context(), token, questID)
		if err != nil {
			writeDiscordError(w, err, http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "job": job})
	case "stop":
		stopped := s.QuestService.StopQuest(token, questID)
		writeJSON(w, http.StatusOK, map[string]any{"success": stopped})
	case "claim":
		if err := s.QuestService.ClaimQuestReward(r.Context(), token, questID); err != nil {
			writeDiscordError(w, err, http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "Reward claim requested"})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	callerSession := extractSessionToken(r, nil)
	caller := s.SubscriptionManager.GetAccountBySession(callerSession)
	adminKey := r.Header.Get("X-Admin-Key")
	configuredKey := strings.TrimSpace(os.Getenv("ADMIN_KEY"))

	isAdmin := false
	if configuredKey != "" && adminKey == configuredKey {
		isAdmin = true
	} else if caller != nil && s.SubscriptionManager.IsAdmin(caller) {
		isAdmin = true
	}

	if !isAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "Truy cập bị từ chối: Nhật ký hệ thống chỉ dành cho Quản trị viên (Admin).",
			"logs":  []any{},
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"logs": utils.QuestLogs.All(),
	})
}

func (s *Server) handleBadgesCredentials(w http.ResponseWriter, r *http.Request) {
	callerSession := extractSessionToken(r, nil)
	var userQuestToken string
	if callerSession != "" {
		caller := s.SubscriptionManager.GetAccountBySession(callerSession)
		if caller != nil {
			userQuestToken = caller.Tokens.QuestToken
		}
	}

	st := spoofer.LoadState()
	if !st.HasCookie() && userQuestToken != "" {
		if reg := rest.GetRegisteredTokenHeaders(userQuestToken); reg != nil {
			if ck := strings.TrimSpace(reg["cookie"]); ck != "" {
				st.Token = utils.CleanToken(userQuestToken)
				st.Cookie = ck
				_ = st.Save()
			}
		}
	}
	if r.Method == http.MethodGet {
		hasTok := userQuestToken != "" || st.HasToken()
		tokenMasked := ""
		if userQuestToken != "" {
			tokenMasked = utils.MaskToken(userQuestToken)
		} else if st.HasToken() {
			tokenMasked = utils.MaskToken(st.Token)
		}
		cookieMasked := ""
		if st.HasCookie() {
			cookieMasked = utils.MaskToken(st.Cookie)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"hasToken":     hasTok,
			"hasCookie":    st.HasCookie(),
			"tokenMasked":  tokenMasked,
			"cookieMasked": cookieMasked,
		})
		return
	}

	if r.Method == http.MethodPost {
		body := readJSONBody(r)
		updated := false
		if tok, ok := body["token"].(string); ok && strings.TrimSpace(tok) != "" {
			cleanTok := utils.CleanToken(tok)
			st.Token = cleanTok
			updated = true
			if callerSession != "" {
				caller := s.SubscriptionManager.GetAccountBySession(callerSession)
				if caller != nil {
					s.SubscriptionManager.UpdateAccountTokens(caller.ID, database.TokenUpdateInput{
						QuestToken: &cleanTok,
					})
				}
			}
		}
		if cook, ok := body["cookie"].(string); ok && strings.TrimSpace(cook) != "" {
			st.Cookie = strings.TrimSpace(cook)
			updated = true
		}
		if updated {
			_ = st.Save()
		}
		hasTok := st.HasToken()
		writeJSON(w, http.StatusOK, map[string]any{
			"success":      true,
			"hasToken":     hasTok,
			"hasCookie":    st.HasCookie(),
			"tokenMasked":  utils.MaskToken(st.Token),
			"cookieMasked": utils.MaskToken(st.Cookie),
		})
		return
	}

	w.WriteHeader(http.StatusMethodNotAllowed)
}

func (s *Server) handleBadgesStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body := readJSONBody(r)

	token := ""
	if t, ok := body["token"].(string); ok && strings.TrimSpace(t) != "" {
		token = utils.CleanToken(t)
	}
	if token == "" {
		callerSession := extractSessionToken(r, body)
		if callerSession != "" {
			caller := s.SubscriptionManager.GetAccountBySession(callerSession)
			if caller != nil && strings.TrimSpace(caller.Tokens.QuestToken) != "" {
				token = caller.Tokens.QuestToken
			}
		}
	}
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "Vui lòng nhập Token Discord của tài khoản bạn muốn cày giờ trước khi chạy.",
		})
		return
	}

	st := spoofer.LoadState()
	cookie := ""
	if c, ok := body["cookie"].(string); ok && strings.TrimSpace(c) != "" {
		cookie = strings.TrimSpace(c)
	} else if st.HasCookie() {
		cookie = st.Cookie
	}

	// Save latest state
	st.Token = token
	if cookie != "" {
		st.Cookie = cookie
	}
	_ = st.Save()

	mode := "playtime"
	if m, ok := body["mode"].(string); ok && m != "" {
		mode = m
	}

	targetHours := 100
	if h, ok := body["hours"].(float64); ok && h > 0 {
		targetHours = int(h)
	} else if hStr, ok := body["hours"].(string); ok {
		if parsed, err := strconv.Atoi(hStr); err == nil && parsed > 0 {
			targetHours = parsed
		}
	}
	if targetHours > 5000 {
		targetHours = 5000
	}

	job := s.startBadgeJob(token, cookie, mode, targetHours)
	msg := ""
	if job != nil {
		msg = job.Message
	}

	utils.QuestLogs.Info("Kích hoạt %s cho %s (1.000+ game)", mode, utils.MaskToken(token))

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": msg,
		"job":     job,
	})
}

func (s *Server) runBadgeSpooferJob(ctx context.Context, tokenMasked string, st *spoofer.State, mode string, targetHours int) {
	updateJob := func(fn func(j *BadgeJob)) {
		s.badgeMu.Lock()
		if j, ok := s.badgeJobs[tokenMasked]; ok && j != nil {
			fn(j)
			j.UpdatedAt = time.Now().UnixMilli()
		}
		s.badgeMu.Unlock()
	}

	if !st.HasCookie() {
		updateJob(func(j *BadgeJob) {
			j.Status = "error"
			j.Message = "Cần nhập Discord Cookie trước khi chạy cày giờ chơi."
		})
		utils.QuestLogs.Error("[Badges] Thiếu Discord Cookie cho %s", tokenMasked)
		return
	}

	sess := spoofer.NewSession()
	if err := spoofer.EnsureToken(st, sess.SuperProps); err != nil {
		updateJob(func(j *BadgeJob) {
			j.Status = "error"
			j.Message = "Lỗi xác thực Analytics: " + err.Error()
		})
		utils.QuestLogs.Error("[Badges] %v", err)
		return
	}

	games := spoofer.LoadGames()
	if len(games) == 0 {
		updateJob(func(j *BadgeJob) {
			j.Status = "error"
			j.Message = "Không tải được danh sách game từ Discord CDN."
		})
		return
	}

	updateJob(func(j *BadgeJob) {
		j.GamesCount = len(games)
		j.Message = fmt.Sprintf("Đang gửi dữ liệu cho %d tựa game...", len(games))
	})

	client := spoofer.NewScienceClient(st, sess)
	durationMs := int64(targetHours) * 3600 * 1000
	if mode == "played" {
		durationMs = 60000
	}

	done := 0
	for i := 0; i < len(games); i += spoofer.BatchSize {
		if ctx.Err() != nil {
			return
		}
		end := i + spoofer.BatchSize
		if end > len(games) {
			end = len(games)
		}
		chunk := games[i:end]
		var batch []map[string]any
		for _, g := range chunk {
			batch = append(batch, client.BuildSession(g, durationMs)...)
		}
		status := client.Post(batch)
		if status == 401 || status == 403 {
			updateJob(func(j *BadgeJob) {
				j.Status = "error"
				j.Message = fmt.Sprintf("Cookie hết hạn hoặc bị từ chối (%d). Vui lòng cập nhật Cookie.", status)
			})
			return
		}
		if status == 204 {
			done += len(chunk)
		}
		pctHours := 0
		if len(games) > 0 {
			pctHours = (done * targetHours) / len(games)
		}
		updateJob(func(j *BadgeJob) {
			j.CurrentHours = pctHours
			j.Message = fmt.Sprintf("Đã xử lý %d / %d game (HTTP %d)", done, len(games), status)
		})

		t := time.NewTimer(spoofer.BatchDelay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}

	st.TotalGamesClaimed += done
	if mode != "played" {
		st.TotalHoursClaimed += float64(done) * float64(targetHours)
	}
	_ = st.Save()

	updateJob(func(j *BadgeJob) {
		j.Status = "completed"
		j.CurrentHours = targetHours
		j.Message = fmt.Sprintf("Hoàn tất %d / %d tựa game!", done, len(games))
	})
	utils.QuestLogs.Success("[Badges] Hoàn tất cho %s (%d game)", tokenMasked, done)
}

func (s *Server) handleBadgesStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		callerSession := extractSessionToken(r, nil)
		if callerSession != "" {
			caller := s.SubscriptionManager.GetAccountBySession(callerSession)
			if caller != nil && strings.TrimSpace(caller.Tokens.QuestToken) != "" {
				token = caller.Tokens.QuestToken
			}
		}
	}
	if token == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"running": false,
			"job":     nil,
		})
		return
	}
	tokenMasked := utils.MaskToken(token)

	s.badgeMu.Lock()
	defer s.badgeMu.Unlock()

	job, exists := s.badgeJobs[tokenMasked]
	if !exists || job == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"running": false,
			"job":     nil,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"running": job.Status == "running",
		"job":     job,
	})
}

func (s *Server) handleBadgesStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body := readJSONBody(r)
	token := extractToken(r, body)
	tokenMasked := utils.MaskToken(token)

	s.badgeMu.Lock()
	if cxl, ok := s.badgeCxl[tokenMasked]; ok && cxl != nil {
		cxl()
		delete(s.badgeCxl, tokenMasked)
	}
	job, exists := s.badgeJobs[tokenMasked]
	if exists && job != nil {
		job.Status = "paused"
		job.Message = "Đã tạm dừng tiến trình cày giờ chơi"
		job.UpdatedAt = time.Now().UnixMilli()
	}
	s.badgeMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"job":     job,
	})
}

func (s *Server) EnsureGateway(token string) {
	clean := utils.CleanToken(token)
	if clean == "" {
		return
	}
	s.gwMu.Lock()
	if s.gwClient != nil {
		_ = s.gwClient.Close()
	}
	gw := gateway.NewClient(gateway.ClientOptions{
		Token:  clean,
		Logger: utils.QuestLogs,
	})
	s.gwClient = gw
	s.gwMu.Unlock()
	gw.StartAsync()
}

func (s *Server) handleGatewayMetrics(w http.ResponseWriter, r *http.Request) {
	s.gwMu.RLock()
	gw := s.gwClient
	s.gwMu.RUnlock()

	if gw == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"currentState":     gateway.StateDisconnected,
			"lastRttMs":        -1,
			"lastDialMs":       -1,
			"totalConnects":    0,
			"totalReconnects":  0,
			"identifiesSent":   0,
			"totalResumes":     0,
			"heartbeatsSent":   0,
			"heartbeatAcks":    0,
			"eventsDispatched": 0,
			"eventQueueDepth":  0,
			"lastCloseCode":    0,
			"userTag":          "Not Logged In",
		})
		return
	}

	m := gw.Metrics()
	writeJSON(w, http.StatusOK, map[string]any{
		"currentState":         m.CurrentState,
		"lastRttMs":            m.LastRTTMs,
		"lastDialMs":           m.LastDialMs,
		"totalConnects":        m.TotalConnects,
		"totalReconnects":      m.TotalReconnects,
		"identifiesSent":       m.IdentifiesSent,
		"totalResumes":         m.TotalResumes,
		"heartbeatsSent":       m.HeartbeatsSent,
		"heartbeatAcks":        m.HeartbeatACKs,
		"eventsDispatched":     m.EventsDispatched,
		"eventQueueDepth":      m.EventQueueDepth,
		"lastCloseCode":        m.LastCloseCode,
		"lastDisconnectReason": m.LastDisconnectReason,
		"userTag":              gw.UserTag(),
	})
}

func (s *Server) handleGatewayReconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body := readJSONBody(r)
	tok := extractToken(r, body)

	s.gwMu.RLock()
	gw := s.gwClient
	s.gwMu.RUnlock()

	if gw != nil && tok == "" {
		gw.ForceReconnect()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if tok == "" {
		if active := s.UserManager.GetActiveUser(); active != nil {
			tok = active.Token
		}
	}
	if tok != "" {
		go s.EnsureGateway(tok)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": tok != ""})
}

func (s *Server) Start() error {
	s.httpServer = &http.Server{
		// The desktop host talks to the API over loopback. Do not expose the
		// account-control API on the LAN by default.
		Addr:              fmt.Sprintf("127.0.0.1:%d", s.Port),
		Handler:           s.Handler(),
		ReadTimeout:       15 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20, // 1MB header limit
	}

	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case <-ticker.C:
				s.wsMu.Lock()
				for c := range s.wsClients {
					if !c.isAlive {
						_ = c.conn.Close()
						delete(s.wsClients, c)
						continue
					}
					c.isAlive = false
					_ = c.sendPing()
				}
				s.wsMu.Unlock()
			}
		}
	}()

	utils.QuestLogs.Info("=====================================================")
	utils.QuestLogs.Info(" Discord Quest Backend Server running on port %d", s.Port)
	utils.QuestLogs.Info(" REST API:   http://localhost:%d/api", s.Port)
	utils.QuestLogs.Info(" WebSocket:  ws://localhost:%d/ws", s.Port)
	utils.QuestLogs.Info("=====================================================")

	go rest.UpdateLatestBuildVersion(false)

	err := s.httpServer.ListenAndServe()
	if err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func (s *Server) Shutdown(ctx context.Context) error {
	select {
	case <-s.stopCh:
	default:
		close(s.stopCh)
	}
	if s.unsubLogs != nil {
		s.unsubLogs()
	}
	stopped := s.QuestService.StopAllRunningJobsGlobally()
	utils.QuestLogs.Info("Stopped %d running jobs cleanly.", stopped)

	s.badgeMu.Lock()
	for _, cxl := range s.badgeCxl {
		if cxl != nil {
			cxl()
		}
	}
	s.badgeCxl = make(map[string]context.CancelFunc)
	s.badgeMu.Unlock()

	s.gwMu.Lock()
	if s.gwClient != nil {
		_ = s.gwClient.Close()
		s.gwClient = nil
	}
	s.gwMu.Unlock()

	s.wsMu.Lock()
	for c := range s.wsClients {
		_ = c.conn.Close()
	}
	s.wsClients = make(map[*wsClient]bool)
	s.wsMu.Unlock()

	s.webLoginMu.Lock()
	for k, sess := range s.webLoginSessions {
		if sess.closeFn != nil {
			sess.closeFn()
		}
		delete(s.webLoginSessions, k)
	}
	s.webLoginMu.Unlock()

	if s.httpServer != nil {
		return s.httpServer.Shutdown(ctx)
	}
	return nil
}
