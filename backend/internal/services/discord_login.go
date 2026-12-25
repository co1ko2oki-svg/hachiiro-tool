package services

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"arychi-web/backend/internal/discord/rest"
	"github.com/google/uuid"
)

type discordFingerprint struct {
	UserAgent      string
	SecChUA        string
	Locale         string
	Timezone       string
	ClientVersion  string
	BuildNumber    int
	NativeBuild    int
	InstallationID string
	DCFDuid        string
	SDCFDuid       string
}

// DiscordCheckedUser holds the verified /users/@me profile from a Discord token check.
type DiscordCheckedUser struct {
	ID            string  `json:"id"`
	Username      string  `json:"username"`
	Discriminator string  `json:"discriminator"`
	Email         string  `json:"email"`
	AvatarURL     *string `json:"avatarUrl,omitempty"`
	Verified      bool    `json:"verified"`
	Phone         string  `json:"phone,omitempty"`
}

// DiscordLoginResult represents the outcome of a Discord email/password login attempt.
type DiscordLoginResult struct {
	OK              bool                `json:"ok"`
	Token           string              `json:"token,omitempty"`
	User            *DiscordCheckedUser `json:"user,omitempty"`
	MFARequired     bool                `json:"mfaRequired,omitempty"`
	Ticket          string              `json:"ticket,omitempty"`
	CaptchaRequired bool                `json:"captchaRequired,omitempty"`
	CaptchaSitekey  string `json:"captchaSitekey,omitempty"`
	CaptchaRqdata   string `json:"captchaRqdata,omitempty"`
	CaptchaRqtoken  string `json:"captchaRqtoken,omitempty"`
	CaptchaService  string `json:"captchaService,omitempty"`
	Cookie          string `json:"cookie,omitempty"`
	Error           string `json:"error,omitempty"`
}

func formatJarCookies(jar http.CookieJar, targetURL *url.URL) string {
	if jar == nil || targetURL == nil {
		return ""
	}
	cookies := jar.Cookies(targetURL)
	if len(cookies) == 0 {
		return ""
	}
	parts := make([]string, 0, len(cookies))
	for _, c := range cookies {
		if c.Name != "" && c.Value != "" {
			parts = append(parts, c.Name+"="+c.Value)
		}
	}
	return strings.Join(parts, "; ")
}

func generateDiscordFingerprint() discordFingerprint {
	chromeMajor := "131"
	chromeVersion := chromeMajor + ".0.0.0"
	clientVersion := "1.0.9166"
	electronMajor := 35

	ua := fmt.Sprintf(
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) discord/%s Chrome/%s Electron/%d.0.0 Safari/537.36",
		clientVersion, chromeVersion, electronMajor,
	)
	secChUA := fmt.Sprintf(
		`"Not_A Brand";v="8", "Chromium";v="%s", "Google Chrome";v="%s"`,
		chromeMajor, chromeMajor,
	)

	buildNum := rest.GetClientBuildNumber()
	if buildNum <= 0 {
		buildNum = 700817
	}

	return discordFingerprint{
		UserAgent:      ua,
		SecChUA:        secChUA,
		Locale:         "vi",
		Timezone:       "Asia/Ho_Chi_Minh",
		ClientVersion:  clientVersion,
		BuildNumber:    buildNum,
		NativeBuild:    38411,
		InstallationID: uuid.NewString(),
		DCFDuid:        strings.ReplaceAll(uuid.NewString(), "-", ""),
		SDCFDuid:       strings.ReplaceAll(uuid.NewString(), "-", ""),
	}
}

func buildDiscordSuperProperties(fp discordFingerprint) string {
	payload := map[string]any{
		"os":                  "Windows",
		"browser":             "Discord Client",
		"release_channel":     "stable",
		"client_version":      fp.ClientVersion,
		"os_version":          "10.0.19045",
		"os_arch":             "x64",
		"system_locale":       fp.Locale,
		"client_build_number": fp.BuildNumber,
		"native_build_number": fp.NativeBuild,
		"client_event_source": nil,
	}
	raw, _ := json.Marshal(payload)
	return base64.StdEncoding.EncodeToString(raw)
}

func buildDiscordHeaders(fp discordFingerprint) http.Header {
	h := http.Header{}
	h.Set("accept", "*/*")
	h.Set("accept-language", fp.Locale+",en;q=0.9")
	h.Set("content-type", "application/json")
	h.Set("origin", "https://discord.com")
	h.Set("referer", "https://discord.com/login")
	h.Set("user-agent", fp.UserAgent)
	h.Set("sec-ch-ua", fp.SecChUA)
	h.Set("sec-ch-ua-mobile", "?0")
	h.Set("sec-ch-ua-platform", `"Windows"`)
	h.Set("sec-fetch-dest", "empty")
	h.Set("sec-fetch-mode", "cors")
	h.Set("sec-fetch-site", "same-origin")
	h.Set("priority", "u=1, i")
	h.Set("x-super-properties", buildDiscordSuperProperties(fp))
	h.Set("x-discord-locale", fp.Locale)
	h.Set("x-discord-timezone", fp.Timezone)
	h.Set("x-discord-installation-id", fp.InstallationID)
	h.Set("x-debug-options", "bugreporterenabled")
	return h
}

func decodeDiscordToken(rawToken string) string {
	if rawToken == "" || !strings.Contains(rawToken, ":") {
		return rawToken
	}
	parts := strings.SplitN(rawToken, ":", 2)
	if parts[0] != "dQw4w9WgXcQ" {
		return rawToken
	}
	b64 := parts[1]
	if mod := len(b64) % 4; mod != 0 {
		b64 += strings.Repeat("=", 4-mod)
	}
	decoded, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return rawToken
	}
	return string(decoded)
}

// LoginDiscordAccount authenticates with Discord using email and password and returns the user token.
func LoginDiscordAccount(email, password string) DiscordLoginResult {
	return LoginDiscordAccountWithCaptcha(email, password, "", "")
}

// LoginDiscordAccountWithCaptcha authenticates with Discord using email, password, and optional user-solved captcha.
func LoginDiscordAccountWithCaptcha(email, password, captchaKey, captchaRqtoken string) DiscordLoginResult {
	fp := generateDiscordFingerprint()
	headers := buildDiscordHeaders(fp)

	jar, _ := cookiejar.New(nil)
	discordURL, _ := url.Parse("https://discord.com")
	jar.SetCookies(discordURL, []*http.Cookie{
		{Name: "__dcfduid", Value: fp.DCFDuid, Domain: ".discord.com", Path: "/"},
		{Name: "__sdcfduid", Value: fp.SDCFDuid, Domain: ".discord.com", Path: "/"},
		{Name: "locale", Value: fp.Locale, Domain: ".discord.com", Path: "/"},
		{Name: "optanonalertboxclosed", Value: "2024-01-01t00:00:00.000z", Domain: ".discord.com", Path: "/"},
	})

	client := &http.Client{
		Jar:     jar,
		Timeout: 30 * time.Second,
	}

	// Step 1: Fetch /experiments to obtain x-fingerprint
	ctxProps := base64.StdEncoding.EncodeToString([]byte(`{"location":"Login"}`))
	expReq, err := http.NewRequest(http.MethodGet, "https://discord.com/api/v9/experiments", nil)
	if err == nil {
		expReq.Header = headers.Clone()
		expReq.Header.Set("x-context-properties", ctxProps)
		if expResp, expErr := client.Do(expReq); expErr == nil {
			if expResp.StatusCode == http.StatusOK {
				var expData map[string]any
				if json.NewDecoder(expResp.Body).Decode(&expData) == nil {
					if fpVal, ok := expData["fingerprint"].(string); ok && fpVal != "" {
						headers.Set("x-fingerprint", fpVal)
					}
				}
			}
			expResp.Body.Close()
		}
	}

	time.Sleep(1200 * time.Millisecond)

	// Step 2: POST /api/v9/auth/login
	var capKeyVal any = nil
	if strings.TrimSpace(captchaKey) != "" {
		capKeyVal = strings.TrimSpace(captchaKey)
		headers.Set("x-captcha-key", strings.TrimSpace(captchaKey))
		if strings.TrimSpace(captchaRqtoken) != "" {
			headers.Set("x-captcha-rqtoken", strings.TrimSpace(captchaRqtoken))
		}
	}
	loginPayload := map[string]any{
		"login":            email,
		"password":         password,
		"undelete":         false,
		"captcha_key":      capKeyVal,
		"login_source":     nil,
		"gift_code_sku_id": nil,
	}
	bodyBytes, _ := json.Marshal(loginPayload)

	doLogin := func() (*http.Response, []byte, error) {
		req, reqErr := http.NewRequest(http.MethodPost, "https://discord.com/api/v9/auth/login", bytes.NewReader(bodyBytes))
		if reqErr != nil {
			return nil, nil, reqErr
		}
		req.Header = headers.Clone()
		resp, doErr := client.Do(req)
		if doErr != nil {
			return nil, nil, doErr
		}
		defer resp.Body.Close()
		raw, readErr := io.ReadAll(resp.Body)
		return resp, raw, readErr
	}

	resp, rawBody, err := doLogin()
	if err != nil {
		return DiscordLoginResult{OK: false, Error: fmt.Sprintf("Request error: %v", err)}
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		var body429 map[string]any
		retryAfter := 5.0
		if json.Unmarshal(rawBody, &body429) == nil {
			if ra, ok := body429["retry_after"].(float64); ok && ra > 0 {
				retryAfter = ra
			}
		}
		if retryAfter > 30.0 {
			retryAfter = 30.0
		}
		time.Sleep(time.Duration(retryAfter * float64(time.Second)))
		resp, rawBody, err = doLogin()
		if err != nil {
			return DiscordLoginResult{OK: false, Error: fmt.Sprintf("Request error: %v", err)}
		}
	}

	var result map[string]any
	if err := json.Unmarshal(rawBody, &result); err != nil {
		return DiscordLoginResult{OK: false, Error: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(rawBody))}
	}

	if sitekey, hasSitekey := result["captcha_sitekey"].(string); hasSitekey && sitekey != "" {
		rqdata, _ := result["captcha_rqdata"].(string)
		rqtoken, _ := result["captcha_rqtoken"].(string)
		service, _ := result["captcha_service"].(string)
		return DiscordLoginResult{
			OK:              false,
			CaptchaRequired: true,
			CaptchaSitekey:  sitekey,
			CaptchaRqdata:   rqdata,
			CaptchaRqtoken:  rqtoken,
			CaptchaService:  service,
			Error:           "Vui lòng xác minh Captcha để tiếp tục",
		}
	}
	if _, hasCaptcha := result["captcha_key"]; hasCaptcha && result["captcha_key"] != nil {
		return DiscordLoginResult{OK: false, Error: "Discord yêu cầu xác minh Captcha"}
	}

	if resp.StatusCode != http.StatusOK {
		if msg, ok := result["message"].(string); ok && msg != "" {
			return DiscordLoginResult{OK: false, Error: msg}
		}
		return DiscordLoginResult{OK: false, Error: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(rawBody))}
	}

	if mfa, ok := result["mfa"].(bool); ok && mfa {
		ticket, _ := result["ticket"].(string)
		if ticket != "" {
			saveMFASession(ticket, headers, client, jar, parseServerOffset(resp.Header.Get("Date")))
		}
		return DiscordLoginResult{
			OK:          false,
			MFARequired: true,
			Ticket:      ticket,
			Error:       "Vui lòng nhập mã xác thực 2FA/MFA",
		}
	}

	token, _ := result["token"].(string)
	if token == "" {
		return DiscordLoginResult{OK: false, Error: "No token returned from Discord"}
	}

	decoded := decodeDiscordToken(token)
	checked, checkErr := checkDiscordTokenWithSession(decoded, client, headers)
	if checkErr != nil {
		return DiscordLoginResult{OK: false, Error: fmt.Sprintf("Token vừa lấy không hợp lệ (/users/@me): %v", checkErr)}
	}

	return DiscordLoginResult{
		OK:     true,
		Token:  decoded,
		User:   checked,
		Cookie: formatJarCookies(jar, discordURL),
	}
}

// CheckDiscordToken decodes an optional encrypted Discord token and verifies it against /api/v9/users/@me
// using official client headers, matching the check_token verification flow.
func CheckDiscordToken(rawToken string, extraHeaders map[string]string) (*DiscordCheckedUser, string, error) {
	token := strings.TrimSpace(rawToken)
	if token == "" {
		return nil, "", fmt.Errorf("empty token")
	}
	decoded := decodeDiscordToken(token)

	fp := generateDiscordFingerprint()
	headers := buildDiscordHeaders(fp)
	if len(extraHeaders) > 0 {
		headers = rest.MakeHeaders(extraHeaders, nil)
	}
	checked, err := checkDiscordTokenWithSession(decoded, &http.Client{Timeout: 10 * time.Second}, headers)
	if err != nil {
		return nil, "", err
	}
	rest.RegisterTokenHeaders(decoded, extraHeaders)
	return checked, decoded, nil
}

func checkDiscordTokenWithSession(token string, client *http.Client, baseHeaders http.Header) (*DiscordCheckedUser, error) {
	req, err := http.NewRequest(http.MethodGet, "https://discord.com/api/v9/users/@me", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("authorization", token)
	req.Header.Set("accept", "*/*")
	req.Header.Set("content-type", "application/json")
	if org := baseHeaders.Get("origin"); org != "" {
		req.Header.Set("origin", org)
	} else {
		req.Header.Set("origin", "https://discord.com")
	}
	if ref := baseHeaders.Get("referer"); ref != "" {
		req.Header.Set("referer", ref)
	} else {
		req.Header.Set("referer", "https://discord.com/channels/@me")
	}
	if ua := baseHeaders.Get("user-agent"); ua != "" {
		req.Header.Set("user-agent", ua)
	}
	if scu := baseHeaders.Get("sec-ch-ua"); scu != "" {
		req.Header.Set("sec-ch-ua", scu)
	}
	if scum := baseHeaders.Get("sec-ch-ua-mobile"); scum != "" {
		req.Header.Set("sec-ch-ua-mobile", scum)
	} else {
		req.Header.Set("sec-ch-ua-mobile", "?0")
	}
	if scup := baseHeaders.Get("sec-ch-ua-platform"); scup != "" {
		req.Header.Set("sec-ch-ua-platform", scup)
	} else {
		req.Header.Set("sec-ch-ua-platform", `"Windows"`)
	}
	req.Header.Set("sec-fetch-dest", "empty")
	req.Header.Set("sec-fetch-mode", "cors")
	req.Header.Set("sec-fetch-site", "same-origin")
	if sp := baseHeaders.Get("x-super-properties"); sp != "" {
		req.Header.Set("x-super-properties", sp)
	}
	if loc := baseHeaders.Get("x-discord-locale"); loc != "" {
		req.Header.Set("x-discord-locale", loc)
		req.Header.Set("accept-language", loc+",en;q=0.9")
	} else {
		req.Header.Set("x-discord-locale", "en-US")
		req.Header.Set("accept-language", "en-US,en;q=0.9")
	}
	if tz := baseHeaders.Get("x-discord-timezone"); tz != "" {
		req.Header.Set("x-discord-timezone", tz)
	} else {
		req.Header.Set("x-discord-timezone", "Asia/Ho_Chi_Minh")
	}
	if fp := baseHeaders.Get("x-fingerprint"); fp != "" {
		req.Header.Set("x-fingerprint", fp)
	}
	if ck := baseHeaders.Get("cookie"); ck != "" {
		req.Header.Set("cookie", ck)
	}

	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(rawBody))
	}

	var u struct {
		ID            string  `json:"id"`
		Username      string  `json:"username"`
		GlobalName    string  `json:"global_name"`
		Discriminator string  `json:"discriminator"`
		Email         string  `json:"email"`
		Verified      bool    `json:"verified"`
		Phone         string  `json:"phone"`
		Avatar        *string `json:"avatar"`
	}
	if err := json.Unmarshal(rawBody, &u); err != nil || u.ID == "" {
		return nil, fmt.Errorf("invalid /users/@me response")
	}

	displayName := u.GlobalName
	if displayName == "" {
		displayName = u.Username
	}
	var avatarURL *string
	if u.Avatar != nil && *u.Avatar != "" {
		av := fmt.Sprintf("https://cdn.discordapp.com/avatars/%s/%s.png", u.ID, *u.Avatar)
		avatarURL = &av
	}
	disc := u.Discriminator
	if disc == "" {
		disc = "0"
	}

	return &DiscordCheckedUser{
		ID:            u.ID,
		Username:      displayName,
		Discriminator: disc,
		Email:         u.Email,
		AvatarURL:     avatarURL,
		Verified:      u.Verified,
		Phone:         u.Phone,
	}, nil
}

type pendingMFASession struct {
	headers      http.Header
	client       *http.Client
	jar          http.CookieJar
	serverOffset time.Duration
	createdAt    time.Time
}

var (
	mfaSessionsMu sync.Mutex
	mfaSessions   = make(map[string]*pendingMFASession)
)

const mfaSessionTTL = 10 * time.Minute

func parseServerOffset(dateHeader string) time.Duration {
	if strings.TrimSpace(dateHeader) == "" {
		return 0
	}
	serverTime, err := http.ParseTime(dateHeader)
	if err != nil {
		return 0
	}
	return serverTime.Sub(time.Now().UTC())
}

func saveMFASession(ticket string, headers http.Header, client *http.Client, jar http.CookieJar, offset time.Duration) {
	now := time.Now()
	mfaSessionsMu.Lock()
	defer mfaSessionsMu.Unlock()
	for k, s := range mfaSessions {
		if now.Sub(s.createdAt) > mfaSessionTTL {
			delete(mfaSessions, k)
		}
	}
	mfaSessions[ticket] = &pendingMFASession{
		headers:      headers.Clone(),
		client:       client,
		jar:          jar,
		serverOffset: offset,
		createdAt:    now,
	}
}

func getMFASession(ticket string) *pendingMFASession {
	mfaSessionsMu.Lock()
	defer mfaSessionsMu.Unlock()
	s, ok := mfaSessions[ticket]
	if !ok {
		return nil
	}
	if time.Since(s.createdAt) > mfaSessionTTL {
		delete(mfaSessions, ticket)
		return nil
	}
	return s
}

func deleteMFASession(ticket string) {
	mfaSessionsMu.Lock()
	defer mfaSessionsMu.Unlock()
	delete(mfaSessions, ticket)
}

func isASCIIAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isASCIIAlphaNum(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

// ComputeTOTP generates a 6-digit RFC 6238 SHA-1 TOTP code from a Base32 secret at the given UTC time.
func ComputeTOTP(secret string, now time.Time) (string, bool) {
	clean := strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "\t", "", "\r", "", "\n", "").Replace(secret))
	if len(clean) < 16 {
		return "", false
	}
	for i := 0; i < len(clean); i++ {
		c := clean[i]
		isB32 := (c >= 'A' && c <= 'Z') || (c >= '2' && c <= '7') || c == '='
		if !isB32 {
			return "", false
		}
	}
	if pad := len(clean) % 8; pad != 0 {
		clean += strings.Repeat("=", 8-pad)
	}
	key, err := base32.StdEncoding.DecodeString(clean)
	if err != nil || len(key) < 10 {
		return "", false
	}

	counter := uint64(now.UTC().Unix() / 30)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)

	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	codeNum := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]&0xff) << 16) |
		(uint32(sum[offset+2]&0xff) << 8) |
		uint32(sum[offset+3]&0xff)
	return fmt.Sprintf("%06d", codeNum%1000000), true
}

// ResolveMFAInput classifies user 2FA input into Discord's target endpoint and normalized code.
func ResolveMFAInput(rawCode string, now time.Time) (endpoint string, normalizedCode string, autoSecret bool) {
	trimmed := strings.TrimSpace(rawCode)
	if strings.HasPrefix(strings.ToLower(trimmed), "otpauth://") {
		if parsed, err := url.Parse(trimmed); err == nil {
			if sec := parsed.Query().Get("secret"); sec != "" {
				if totp, ok := ComputeTOTP(sec, now); ok {
					return "https://discord.com/api/v9/auth/mfa/totp", totp, true
				}
			}
		}
	}
	if strings.Contains(trimmed, "|") {
		for _, part := range strings.Split(trimmed, "|") {
			if totp, ok := ComputeTOTP(part, now); ok {
				return "https://discord.com/api/v9/auth/mfa/totp", totp, true
			}
		}
	}

	stripped := strings.NewReplacer(" ", "", "\t", "", "\r", "", "\n", "").Replace(trimmed)
	compact := strings.ReplaceAll(stripped, "-", "")

	if len(compact) == 6 && isASCIIAllDigits(compact) {
		return "https://discord.com/api/v9/auth/mfa/totp", compact, false
	}
	if totp, ok := ComputeTOTP(stripped, now); ok {
		return "https://discord.com/api/v9/auth/mfa/totp", totp, true
	}
	if len(compact) == 8 && isASCIIAlphaNum(compact) {
		return "https://discord.com/api/v9/auth/mfa/backup", strings.ToLower(compact), false
	}
	return "https://discord.com/api/v9/auth/mfa/totp", stripped, false
}

// VerifyDiscordMFA completes a Discord login that requires 2FA/TOTP using the MFA ticket and code.
func VerifyDiscordMFA(ticket, code string) DiscordLoginResult {
	return VerifyDiscordMFAWithCaptcha(ticket, code, "", "")
}

// VerifyDiscordMFAWithCaptcha completes a Discord MFA challenge while reusing the original login session and optional captcha token.
func VerifyDiscordMFAWithCaptcha(ticket, code, captchaKey, captchaRqtoken string) DiscordLoginResult {
	discordURL, _ := url.Parse("https://discord.com")
	var headers http.Header
	var client *http.Client
	var jar http.CookieJar
	var serverOffset time.Duration

	if sess := getMFASession(ticket); sess != nil {
		headers = sess.headers.Clone()
		client = sess.client
		jar = sess.jar
		serverOffset = sess.serverOffset
	} else {
		fp := generateDiscordFingerprint()
		headers = buildDiscordHeaders(fp)
		jar, _ = cookiejar.New(nil)
		jar.SetCookies(discordURL, []*http.Cookie{
			{Name: "__dcfduid", Value: fp.DCFDuid, Domain: ".discord.com", Path: "/"},
			{Name: "__sdcfduid", Value: fp.SDCFDuid, Domain: ".discord.com", Path: "/"},
			{Name: "locale", Value: fp.Locale, Domain: ".discord.com", Path: "/"},
			{Name: "OptanonAlertBoxClosed", Value: "2024-01-01t00:00:00.000z", Domain: ".discord.com", Path: "/"},
		})
		client = &http.Client{Jar: jar, Timeout: 30 * time.Second}
	}

	headers.Del("x-captcha-key")
	headers.Del("x-captcha-rqtoken")
	if strings.TrimSpace(captchaKey) != "" {
		headers.Set("x-captcha-key", strings.TrimSpace(captchaKey))
		if strings.TrimSpace(captchaRqtoken) != "" {
			headers.Set("x-captcha-rqtoken", strings.TrimSpace(captchaRqtoken))
		}
	}

	serverNow := time.Now().UTC().Add(serverOffset)
	endpoint, normalizedCode, autoSecret := ResolveMFAInput(code, serverNow)

	postMFA := func(targetURL, codeVal string) (*http.Response, []byte, error) {
		payload := map[string]any{
			"code":             codeVal,
			"ticket":           ticket,
			"login_source":     nil,
			"gift_code_sku_id": nil,
		}
		if strings.TrimSpace(captchaKey) != "" {
			payload["captcha_key"] = strings.TrimSpace(captchaKey)
		}
		bodyBytes, _ := json.Marshal(payload)

		req, reqErr := http.NewRequest(http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
		if reqErr != nil {
			return nil, nil, reqErr
		}
		req.Header = headers.Clone()
		resp, doErr := client.Do(req)
		if doErr != nil {
			return nil, nil, doErr
		}
		defer resp.Body.Close()
		raw, readErr := io.ReadAll(resp.Body)
		return resp, raw, readErr
	}

	resp, rawBody, err := postMFA(endpoint, normalizedCode)
	if err != nil {
		return DiscordLoginResult{OK: false, Error: fmt.Sprintf("Request error: %v", err)}
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		var body429 map[string]any
		retryAfter := 5.0
		if json.Unmarshal(rawBody, &body429) == nil {
			if ra, ok := body429["retry_after"].(float64); ok && ra > 0 {
				retryAfter = ra
			}
		}
		if retryAfter > 30.0 {
			retryAfter = 30.0
		}
		time.Sleep(time.Duration(retryAfter * float64(time.Second)))
		resp, rawBody, err = postMFA(endpoint, normalizedCode)
		if err != nil {
			return DiscordLoginResult{OK: false, Error: fmt.Sprintf("Request error: %v", err)}
		}
	}

	var result map[string]any
	if err := json.Unmarshal(rawBody, &result); err != nil {
		return DiscordLoginResult{OK: false, Error: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(rawBody))}
	}

	if sitekey, hasSitekey := result["captcha_sitekey"].(string); hasSitekey && sitekey != "" {
		rqdata, _ := result["captcha_rqdata"].(string)
		rqtoken, _ := result["captcha_rqtoken"].(string)
		service, _ := result["captcha_service"].(string)
		return DiscordLoginResult{
			OK:              false,
			CaptchaRequired: true,
			CaptchaSitekey:  sitekey,
			CaptchaRqdata:   rqdata,
			CaptchaRqtoken:  rqtoken,
			CaptchaService:  service,
			Error:           "Vui lòng xác minh Captcha để hoàn tất 2FA",
		}
	}

	if resp.StatusCode != http.StatusOK {
		errCode, _ := result["code"].(float64)
		msg, _ := result["message"].(string)
		rawStr := string(rawBody)

		if strings.Contains(rawStr, "MFA_INVALID_TICKET") {
			deleteMFASession(ticket)
			return DiscordLoginResult{
				OK:    false,
				Error: "Phiên xác thực 2FA đã hết hạn, vui lòng quay lại nhập Email & Mật khẩu để thử lại.",
			}
		}
		if errCode == 60008 {
			if autoSecret {
				return DiscordLoginResult{
					OK:    false,
					Error: "Secret Key 2FA không khớp với tài khoản này. Vui lòng kiểm tra lại Secret Key hoặc dùng mã 6 số / mã dự phòng 8 ký tự.",
				}
			}
			return DiscordLoginResult{
				OK:    false,
				Error: "Mã hai lớp không hợp lệ hoặc đã hết hạn 30s. Hãy chờ mã mới trên app 2FA, hoặc dán trực tiếp 2FA Secret Key / mã dự phòng 8 ký tự.",
			}
		}
		if msg != "" {
			return DiscordLoginResult{OK: false, Error: msg}
		}
		return DiscordLoginResult{OK: false, Error: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, rawStr)}
	}

	token, _ := result["token"].(string)
	if token == "" {
		return DiscordLoginResult{OK: false, Error: "No token returned from Discord"}
	}

	decoded := decodeDiscordToken(token)
	checked, checkErr := checkDiscordTokenWithSession(decoded, client, headers)
	if checkErr != nil {
		return DiscordLoginResult{OK: false, Error: fmt.Sprintf("Token vừa lấy không hợp lệ (/users/@me): %v", checkErr)}
	}

	deleteMFASession(ticket)
	return DiscordLoginResult{
		OK:     true,
		Token:  decoded,
		User:   checked,
		Cookie: formatJarCookies(jar, discordURL),
	}
}
