package quest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"arychi-web/backend/internal/database"
	"arychi-web/backend/internal/services"
	"arychi-web/backend/internal/services/spoofer"
	"arychi-web/backend/internal/services/username_sniper"
	"arychi-web/backend/internal/utils"
	"github.com/google/uuid"
)

type MultiTaskSummary struct {
	UpdatedAt      int64                           `json:"updatedAt"`
	QuestsRunning  int                             `json:"questsRunning"`
	PlaytimeActive int                             `json:"playtimeActive"`
	NitroSniper    services.NitroSniperStatus      `json:"nitroSniper"`
	UsernameSniper username_sniper.ManagerSnapshot `json:"usernameSniper"`
	Lyric          services.LyricStatusState       `json:"lyric"`
	VoiceAFK       services.VoiceAFKStatus         `json:"voiceAfk"`
}

func (s *Server) collectMultiSummary() MultiTaskSummary {
	jobs := s.QuestService.GetJobs("")
	runningQuests := 0
	for _, j := range jobs {
		if j.Status == "running" || j.Status == "enrolling" || j.Status == "idle" {
			runningQuests++
		}
	}

	s.badgeMu.Lock()
	activeBadges := 0
	for _, b := range s.badgeJobs {
		if b != nil && b.Status == "running" {
			activeBadges++
		}
	}
	s.badgeMu.Unlock()

	return MultiTaskSummary{
		UpdatedAt:      time.Now().UnixMilli(),
		QuestsRunning:  runningQuests,
		PlaytimeActive: activeBadges,
		NitroSniper:    services.GlobalNitroSniper.Status(),
		UsernameSniper: username_sniper.GlobalUsernameSniper.Status(),
		Lyric:          services.GlobalLyricStatus.Status(),
		VoiceAFK:       services.GlobalVoiceAFK.Status(),
	}
}

func (s *Server) startBadgeJob(token, cookie, mode string, targetHours int) *BadgeJob {
	cleanToken := utils.CleanToken(token)
	if cleanToken == "" {
		return nil
	}
	if mode == "" {
		mode = "playtime"
	}
	if targetHours <= 0 {
		targetHours = 100
	}
	if targetHours > 5000 {
		targetHours = 5000
	}

	st := spoofer.LoadState()
	if strings.TrimSpace(cookie) != "" {
		st.Cookie = strings.TrimSpace(cookie)
	}
	st.Token = cleanToken
	_ = st.Save()

	tokenMasked := utils.MaskToken(cleanToken)
	cookieMasked := ""
	if st.HasCookie() {
		cookieMasked = utils.MaskToken(st.Cookie)
	}
	now := time.Now().UnixMilli()

	msg := fmt.Sprintf("Đang cày %d giờ chơi cho toàn bộ 1.000+ tựa game...", targetHours)
	switch mode {
	case "played":
		msg = "Đang đánh dấu toàn bộ 1.000+ tựa game là đã chơi..."
	case "both":
		msg = fmt.Sprintf("Đang chạy combo cày %d giờ và đánh dấu 1.000+ game...", targetHours)
	}

	s.badgeMu.Lock()
	if prevCancel, exists := s.badgeCxl[tokenMasked]; exists && prevCancel != nil {
		prevCancel()
	}
	badgeCtx, badgeCancel := context.WithCancel(context.Background())
	s.badgeCxl[tokenMasked] = badgeCancel
	job := &BadgeJob{
		ID:           uuid.New().String(),
		TokenMasked:  tokenMasked,
		HasCookie:    st.HasCookie(),
		CookieMasked: cookieMasked,
		Mode:         mode,
		TargetHours:  targetHours,
		CurrentHours: 0,
		GamesCount:   1000,
		Status:       "running",
		Message:      msg,
		StartedAt:    now,
		UpdatedAt:    now,
	}
	s.badgeJobs[tokenMasked] = job
	s.badgeMu.Unlock()

	go s.runBadgeSpooferJob(badgeCtx, tokenMasked, st, mode, targetHours)
	return job
}

func (s *Server) handleMultiStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, s.collectMultiSummary())
}

func (s *Server) handleMultiStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		AccountIDs    []string `json:"accountIds"`
		RunQuests     bool     `json:"runQuests"`
		RunPlaytime   bool     `json:"runPlaytime"`
		PlaytimeMode  string   `json:"playtimeMode"`
		PlaytimeHours int      `json:"playtimeHours"`
		RunSniper     bool     `json:"runSniper"`
		WebhookURL    string   `json:"webhookUrl"`
		RunLyric      bool     `json:"runLyric"`
		LyricLines    []string `json:"lyricLines"`
		LyricEmoji    string   `json:"lyricEmoji"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	users := s.UserManager.GetAllUsers()
	selected := make([]database.StoredUser, 0, len(users))
	if len(body.AccountIDs) == 0 {
		if active := s.UserManager.GetActiveUser(); active != nil && active.Token != "" {
			selected = append(selected, *active)
		}
	} else {
		want := make(map[string]bool, len(body.AccountIDs))
		all := false
		for _, id := range body.AccountIDs {
			if id == "all" {
				all = true
			}
			want[id] = true
		}
		for _, u := range users {
			if (all || want[u.ID]) && strings.TrimSpace(u.Token) != "" {
				selected = append(selected, u)
			}
		}
	}

	if len(selected) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Chưa có tài khoản Discord hợp lệ để chạy Multi"})
		return
	}

	started := make([]string, 0, 4)
	tokens := make([]string, 0, len(selected))
	for _, u := range selected {
		tokens = append(tokens, u.Token)
	}

	if body.RunQuests {
		for _, u := range selected {
			tok := u.Token
			uname := u.Username
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if _, err := s.QuestService.StartAllQuests(ctx, tok); err != nil {
					utils.QuestLogs.Warn("[Multi] Auto Quest @%s lỗi: %v", uname, err)
				}
			}()
		}
		started = append(started, fmt.Sprintf("Auto Quest (%d acc)", len(selected)))
	}

	if body.RunPlaytime {
		mode := body.PlaytimeMode
		if mode == "" {
			mode = "playtime"
		}
		hrs := body.PlaytimeHours
		if hrs <= 0 {
			hrs = 100
		}
		count := 0
		for _, u := range selected {
			if j := s.startBadgeJob(u.Token, "", mode, hrs); j != nil {
				count++
			}
		}
		started = append(started, fmt.Sprintf("Cày Giờ Chơi (%d acc)", count))
	}

	if body.RunSniper {
		if _, err := services.GlobalNitroSniper.Start(tokens[0], tokens[1:], body.WebhookURL); err == nil {
			started = append(started, fmt.Sprintf("Nitro & Decor Sniper (%d acc)", len(tokens)))
		}
	}

	if body.RunLyric && len(body.LyricLines) > 0 {
		if _, err := services.GlobalLyricStatus.Start(tokens[0], body.LyricLines, body.LyricEmoji, "online", 5); err == nil {
			started = append(started, "Status Lyric")
		}
	}

	utils.QuestLogs.Success("[Multi-Task] Đã kích hoạt đồng thời: %s", strings.Join(started, ", "))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"started": started,
		"summary": s.collectMultiSummary(),
	})
}

func (s *Server) handleMultiStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	for _, u := range s.UserManager.GetAllUsers() {
		s.QuestService.StopAllQuests(u.Token)
	}
	s.badgeMu.Lock()
	for k, cxl := range s.badgeCxl {
		if cxl != nil {
			cxl()
		}
		delete(s.badgeCxl, k)
	}
	for _, j := range s.badgeJobs {
		if j != nil && j.Status == "running" {
			j.Status = "cancelled"
			j.Message = "Đã dừng bởi Multi-Task."
			j.UpdatedAt = time.Now().UnixMilli()
		}
	}
	s.badgeMu.Unlock()

	services.GlobalNitroSniper.Stop()
	services.GlobalLyricStatus.Stop()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"summary": s.collectMultiSummary(),
	})
}

func (s *Server) handleUsernameSniperStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, username_sniper.GlobalUsernameSniper.Status())
}

func (s *Server) handleUsernameSniperStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var opts username_sniper.StartOptions
	if err := json.NewDecoder(r.Body).Decode(&opts); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	snap, err := username_sniper.GlobalUsernameSniper.Start(opts)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleUsernameSniperStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, username_sniper.GlobalUsernameSniper.Stop())
}

func (s *Server) handleUsernameSniperPause(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, username_sniper.GlobalUsernameSniper.TogglePause())
}

func (s *Server) handleUsernameSniperProxyCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		ProxiesText string `json:"proxiesText"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	writeJSON(w, http.StatusOK, username_sniper.GlobalUsernameSniper.StartProxyCheck(body.ProxiesText))
}
