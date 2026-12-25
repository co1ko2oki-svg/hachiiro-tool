package tests

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arychi-web/backend/internal/database"
	"arychi-web/backend/internal/discord/gateway"
	"arychi-web/backend/internal/discord/rest"
	questhandler "arychi-web/backend/internal/handlers/quest"
	"arychi-web/backend/internal/services"
	questsvc "arychi-web/backend/internal/services/quest"
	"arychi-web/backend/internal/services/username_sniper"
	"arychi-web/backend/internal/setupack"
)

func TestDiscordWebLoginStartStatusCancel(t *testing.T) {
	tempDir := t.TempDir()
	subMgr := database.NewSubscriptionManager(tempDir)
	userMgr := database.NewUserManager(tempDir)
	srv := questhandler.NewServer(0, subMgr, userMgr, nil)

	closedCalled := false
	srv.SetWebLoginLauncher(func(_ string, _ func(string, map[string]string), _ func()) func() {
		return func() {
			closedCalled = true
		}
	})
	handler := srv.Handler()

	// 1. Start Discord Web login
	req := httptest.NewRequest(http.MethodPost, "/api/auth/discord-web/start", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on start, got %d: %s", rec.Code, rec.Body.String())
	}

	var startResp struct {
		OK        bool   `json:"ok"`
		SessionID string `json:"sessionId"`
		Status    string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &startResp); err != nil {
		t.Fatalf("unmarshal start response: %v", err)
	}
	if !startResp.OK || startResp.SessionID == "" || startResp.Status != "pending" {
		t.Fatalf("unexpected start response: %+v", startResp)
	}

	// 2. Check status is pending
	stReq := httptest.NewRequest(http.MethodGet, "/api/auth/discord-web/status?sessionId="+startResp.SessionID, nil)
	stRec := httptest.NewRecorder()
	handler.ServeHTTP(stRec, stReq)
	if stRec.Code != http.StatusOK || !strings.Contains(stRec.Body.String(), `"pending"`) {
		t.Fatalf("expected pending status, got %d: %s", stRec.Code, stRec.Body.String())
	}

	// 3. Cancel triggers close callback & updates status
	cancelBody, _ := json.Marshal(map[string]string{"sessionId": startResp.SessionID})
	cReq := httptest.NewRequest(http.MethodPost, "/api/auth/discord-web/cancel", bytes.NewReader(cancelBody))
	cRec := httptest.NewRecorder()
	handler.ServeHTTP(cRec, cReq)
	if cRec.Code != http.StatusOK || !closedCalled {
		t.Fatalf("expected 200 and closedCalled=true, got %d closed=%v", cRec.Code, closedCalled)
	}

	stReq2 := httptest.NewRequest(http.MethodGet, "/api/auth/discord-web/status?sessionId="+startResp.SessionID, nil)
	stRec2 := httptest.NewRecorder()
	handler.ServeHTTP(stRec2, stReq2)
	if !strings.Contains(stRec2.Body.String(), `"cancelled"`) {
		t.Fatalf("expected cancelled status, got: %s", stRec2.Body.String())
	}
}

func TestRegisteredBrowserSessionAndAndroidIsolation(t *testing.T) {
	token := "unit-test-web-session-token-12345"
	webProps := base64.StdEncoding.EncodeToString([]byte(`{"os":"Windows","browser":"Chrome","browser_version":"145.0.0.0","client_build_number":499123}`))
	webUA := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/145.0.0.0 Safari/537.36 Edg/145.0.0.0"

	rest.RegisterTokenHeaders(token, map[string]string{
		"user-agent":         webUA,
		"x-super-properties": webProps,
		"x-discord-locale":   "vi",
		"x-fingerprint":      "fp-test-999",
		"cookie":             "__dcfduid=abc; __sdcfduid=xyz",
	})

	// 1. Desktop/Web call inherits Web UA, matched Edge Sec-Ch-Ua, cookie, and Web X-Super-Properties
	webHdr := rest.MakeHeaders(rest.GetRegisteredTokenHeaders(token), rest.CreateDesktopProperties())
	if webHdr.Get("User-Agent") != webUA {
		t.Fatalf("expected Web UA, got %q", webHdr.Get("User-Agent"))
	}
	if !strings.Contains(webHdr.Get("Sec-Ch-Ua"), `"Chromium";v="145"`) {
		t.Fatalf("expected derived Sec-Ch-Ua v145, got %q", webHdr.Get("Sec-Ch-Ua"))
	}
	if webHdr.Get("X-Super-Properties") != webProps {
		t.Fatalf("expected Web X-Super-Properties to stay intact")
	}
	if webHdr.Get("Cookie") != "__dcfduid=abc; __sdcfduid=xyz" || webHdr.Get("X-Fingerprint") != "fp-test-999" {
		t.Fatalf("expected Cookie & X-Fingerprint preserved, got cookie=%q fp=%q", webHdr.Get("Cookie"), webHdr.Get("X-Fingerprint"))
	}

	// 2. AndroidRequest must NOT leak Windows/Desktop customProps into Android X-Super-Properties
	androidHdr := rest.MakeHeaders(map[string]string{"AndroidRequest": "true"}, rest.CreateDesktopProperties())
	decodedAndroid := rest.DecodeSuperProperties(androidHdr.Get("X-Super-Properties"))
	if osVal, _ := decodedAndroid["os"].(string); osVal != "Android" {
		t.Fatalf("AndroidRequest leaked non-Android X-Super-Properties: %+v", decodedAndroid)
	}

	// 3. Vault persistence keeps headers encrypted and restores Gateway identity cleanly
	dir := t.TempDir()
	if err := rest.SaveTokenHeadersVault(dir); err != nil {
		t.Fatalf("SaveTokenHeadersVault failed: %v", err)
	}
	rawVault, err := os.ReadFile(filepath.Join(dir, "token_sessions.vault"))
	if err != nil {
		t.Fatalf("expected token_sessions.vault on disk: %v", err)
	}
	if strings.Contains(string(rawVault), webUA) {
		t.Fatalf("token_sessions.vault must be encrypted, found plaintext UA")
	}
	rest.LoadTokenHeadersVault(dir)

	gw := gateway.NewClient(gateway.Options{Token: token})
	defer gw.Close()
	if gw == nil {
		t.Fatalf("expected gateway client")
	}
}

func TestFilterQuestsValidToDoSkipsStreamOnDesktop(t *testing.T) {
	rc := rest.NewClient("dummy-token")
	qStream := questsvc.QuestShape{
		ID: "q-stream",
		Config: questsvc.QuestConfigData{
			ExpiresAt: "2099-01-01T00:00:00Z",
			Messages:  struct{ QuestName string `json:"quest_name"` }{QuestName: "Stream Quest"},
		},
	}
	qStream.Config.TaskConfigV2.Tasks = map[string]questsvc.QuestTaskEntry{
		questsvc.TaskStreamOnDesktop: {Target: 900},
	}
	qVideo := questsvc.QuestShape{
		ID: "q-video",
		Config: questsvc.QuestConfigData{
			ExpiresAt: "2099-01-01T00:00:00Z",
			Messages:  struct{ QuestName string `json:"quest_name"` }{QuestName: "Video Quest"},
		},
	}
	qVideo.Config.TaskConfigV2.Tasks = map[string]questsvc.QuestTaskEntry{
		questsvc.TaskWatchVideo: {Target: 30},
	}

	resp := questsvc.AllQuestsResponse{
		Quests: []questsvc.QuestShape{qStream, qVideo},
	}

	qm := questsvc.FromResponse(t.Context(), rc, resp, false)
	valid := qm.FilterQuestsValidToDo()
	if len(valid) != 1 || valid[0].ID() != "q-video" {
		t.Fatalf("expected only automatable quest q-video, got %d quests", len(valid))
	}
}

func TestEncodePreloadedStatusProtoAndUsernameSniperEndpoints(t *testing.T) {
	b64 := services.EncodePreloadedStatusProto("dnd", "Hello Lyric", "🎵", false)
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) == 0 {
		t.Fatalf("invalid base64 proto: %v", err)
	}
	if !strings.Contains(string(raw), "Hello Lyric") || !strings.Contains(string(raw), "dnd") {
		t.Fatalf("expected presence and custom text in encoded proto payload")
	}
	cleared := services.EncodePreloadedStatusProto("", "", "", true)
	if cleared == "" {
		t.Fatalf("expected non-empty clear custom status proto")
	}

	if !username_sniper.IsValidDiscordUsername("abc_1") || username_sniper.IsValidDiscordUsername(".bad.") {
		t.Fatalf("unexpected username validation behavior")
	}
	cfg := username_sniper.DefaultConfig()
	cfg.Mode = "3n"
	cfg.MaxNames = 15
	targets, total, err := username_sniper.BuildTargets(&cfg, "", nil)
	if err != nil || total != 1000 || len(targets) != 15 {
		t.Fatalf("unexpected 3n target build: len=%d total=%d err=%v", len(targets), total, err)
	}

	subMgr := database.NewSubscriptionManager(t.TempDir())
	userMgr := database.NewUserManager(t.TempDir())
	srv := questhandler.NewServer(0, subMgr, userMgr, nil)
	h := srv.Handler()

	for _, ep := range []string{"/api/multi/status", "/api/sniper/username/status", "/api/sniper/nitro/status"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, ep, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 on %s, got %d: %s", ep, rec.Code, rec.Body.String())
		}
	}
}

func TestSetupBundleSealOpenAndTamperDetection(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	samplePayload := []byte("MZ-stub-test-binary-content")
	entries := []setupack.BundleEntry{
		{RelPath: "HachiiroTool.exe", Data: samplePayload, Mode: 0o755},
		{RelPath: "data/games.json", Data: []byte(`{"games":[]}`), Mode: 0o644},
	}

	sealed, pkgHash, err := setupack.SealBundle(key, entries)
	if err != nil {
		t.Fatalf("SealBundle failed: %v", err)
	}
	if bytes.Contains(sealed, samplePayload) {
		t.Fatalf("sealed payload leaked plaintext binary")
	}

	opened, err := setupack.OpenBundle(key, sealed, pkgHash)
	if err != nil || len(opened) != 2 || !bytes.Equal(opened[0].Data, samplePayload) {
		t.Fatalf("OpenBundle failed: len=%d err=%v", len(opened), err)
	}

	// Tampering 1 byte must be rejected immediately
	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 0xFF
	if _, err := setupack.OpenBundle(key, tampered, pkgHash); err == nil {
		t.Fatalf("expected error on tampered setup bundle")
	}

	// Wrong AES key must fail
	badKey := []byte("ffffffffffffffffffffffffffffffff")
	if _, err := setupack.OpenBundle(badKey, sealed, pkgHash); err == nil {
		t.Fatalf("expected error on wrong decryption key")
	}

	if services.CompareSemver("2.0.0", "2.0.1") >= 0 || services.CompareSemver("v2.1.0", "2.0.9") <= 0 || services.CompareSemver("2.0.0", "v2.0.0") != 0 {
		t.Fatalf("unexpected CompareSemver behavior")
	}

	subMgr := database.NewSubscriptionManager(t.TempDir())
	userMgr := database.NewUserManager(t.TempDir())
	srv := questhandler.NewServer(0, subMgr, userMgr, nil)
	h := srv.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/system/update/check", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"currentVersion"`) {
		t.Fatalf("expected 200 on update/check, got %d: %s", rec.Code, rec.Body.String())
	}
}
