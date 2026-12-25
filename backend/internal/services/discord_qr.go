package services

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"arychi-web/backend/internal/security"
	"arychi-web/backend/internal/utils"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	qrcode "github.com/skip2/go-qrcode"
)

// QRScannedUser holds the Discord user preview returned after scanning the QR code.
type QRScannedUser struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	AvatarURL string `json:"avatarUrl,omitempty"`
}

// QRSessionStatus represents the current state of a Discord QR login session.
type QRSessionStatus struct {
	SessionID       string         `json:"sessionId"`
	Status          string         `json:"status"` // "pending" | "scanned" | "captcha" | "completed" | "cancelled" | "expired" | "error"
	QRURL           string         `json:"qrUrl,omitempty"`
	QRImage         string         `json:"qrImage,omitempty"`
	ScannedUser     *QRScannedUser `json:"scannedUser,omitempty"`
	CaptchaRequired bool           `json:"captchaRequired,omitempty"`
	CaptchaSitekey  string         `json:"captchaSitekey,omitempty"`
	CaptchaRqdata   string         `json:"captchaRqdata,omitempty"`
	CaptchaRqtoken  string         `json:"captchaRqtoken,omitempty"`
	CaptchaService  string         `json:"captchaService,omitempty"`
	Token           string         `json:"token,omitempty"`
	Cookie          string         `json:"cookie,omitempty"`
	Error           string         `json:"error,omitempty"`
}

type qrSession struct {
	mu              sync.RWMutex
	id              string
	privKey         *rsa.PrivateKey
	fp              discordFingerprint
	conn            *websocket.Conn
	status          string
	qrURL           string
	qrImage         string
	scannedUser     *QRScannedUser
	ticket          string
	captchaRequired bool
	captchaSitekey  string
	captchaRqdata   string
	captchaRqtoken  string
	captchaService  string
	token           string
	cookie          string
	errMsg          string
	doneCh          chan struct{}
	closeOnce       sync.Once
	createdAt       time.Time
}

func (s *qrSession) close() {
	s.closeOnce.Do(func() {
		close(s.doneCh)
		if s.conn != nil {
			_ = s.conn.Close()
		}
	})
}

func (s *qrSession) snapshot() QRSessionStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return QRSessionStatus{
		SessionID:       s.id,
		Status:          s.status,
		QRURL:           s.qrURL,
		QRImage:         s.qrImage,
		ScannedUser:     s.scannedUser,
		CaptchaRequired: s.captchaRequired,
		CaptchaSitekey:  s.captchaSitekey,
		CaptchaRqdata:   s.captchaRqdata,
		CaptchaRqtoken:  s.captchaRqtoken,
		CaptchaService:  s.captchaService,
		Token:           s.token,
		Cookie:          s.cookie,
		Error:           s.errMsg,
	}
}

var (
	qrSessionsMu sync.RWMutex
	qrSessions   = make(map[string]*qrSession)
)

func init() {
	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			now := time.Now()
			qrSessionsMu.Lock()
			for id, sess := range qrSessions {
				if now.Sub(sess.createdAt) > 5*time.Minute {
					sess.close()
					delete(qrSessions, id)
				}
			}
			qrSessionsMu.Unlock()
		}
	}()
}

// StartDiscordQRLogin initializes a Discord Remote Auth v2 WebSocket session and returns the QR code image.
func StartDiscordQRLogin() (QRSessionStatus, error) {
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return QRSessionStatus{}, fmt.Errorf("không thể tạo khóa RSA: %w", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	if err != nil {
		return QRSessionStatus{}, fmt.Errorf("không thể xuất khóa công khai: %w", err)
	}
	encodedPubKey := base64.StdEncoding.EncodeToString(pubDER)

	fp := generateDiscordFingerprint()
	wsHeader := http.Header{}
	wsHeader.Set("Origin", "https://discord.com")
	wsHeader.Set("User-Agent", fp.UserAgent)

	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	conn, _, err := dialer.Dial(security.RemoteAuthQRURL(), wsHeader)
	if err != nil {
		return QRSessionStatus{}, fmt.Errorf("không thể kết nối Discord Remote Auth: %w", err)
	}

	sess := &qrSession{
		id:        uuid.NewString(),
		privKey:   privKey,
		fp:        fp,
		conn:      conn,
		status:    "pending",
		doneCh:    make(chan struct{}),
		createdAt: time.Now(),
	}

	qrSessionsMu.Lock()
	qrSessions[sess.id] = sess
	qrSessionsMu.Unlock()

	readyCh := make(chan error, 1)
	go sess.runLoop(encodedPubKey, readyCh)

	select {
	case readyErr := <-readyCh:
		if readyErr != nil {
			sess.close()
			return QRSessionStatus{}, readyErr
		}
		return sess.snapshot(), nil
	case <-time.After(15 * time.Second):
		sess.close()
		return QRSessionStatus{}, fmt.Errorf("hết thời gian chờ mã QR từ Discord")
	}
}

// GetDiscordQRStatus returns the current status of a QR login session.
func GetDiscordQRStatus(sessionID string) (QRSessionStatus, bool) {
	qrSessionsMu.RLock()
	sess, ok := qrSessions[sessionID]
	qrSessionsMu.RUnlock()
	if !ok {
		return QRSessionStatus{}, false
	}
	return sess.snapshot(), true
}

// CancelDiscordQRLogin cancels an active QR login session.
func CancelDiscordQRLogin(sessionID string) {
	qrSessionsMu.Lock()
	sess, ok := qrSessions[sessionID]
	if ok {
		delete(qrSessions, sessionID)
	}
	qrSessionsMu.Unlock()
	if ok {
		sess.mu.Lock()
		if sess.status == "pending" || sess.status == "scanned" {
			sess.status = "cancelled"
		}
		sess.mu.Unlock()
		sess.close()
	}
}

func (s *qrSession) runLoop(encodedPubKey string, readyCh chan<- error) {
	defer s.close()
	readySent := false
	signalReady := func(err error) {
		if !readySent {
			readySent = true
			readyCh <- err
		}
	}

	var writeMu sync.Mutex
	sendJSON := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return s.conn.WriteJSON(v)
	}

	for {
		_, rawMsg, err := s.conn.ReadMessage()
		if err != nil {
			s.mu.Lock()
			if s.status == "pending" || s.status == "scanned" {
				s.status = "expired"
				s.errMsg = "Mã QR đã hết hạn"
			}
			s.mu.Unlock()
			signalReady(fmt.Errorf("kết nối Remote Auth bị ngắt: %w", err))
			return
		}

		var msg map[string]any
		if json.Unmarshal(rawMsg, &msg) != nil {
			continue
		}
		op, _ := msg["op"].(string)

		switch op {
		case "hello":
			hbMs := 41250.0
			if v, ok := msg["heartbeat_interval"].(float64); ok && v > 0 {
				hbMs = v
			}
			timeoutMs := 120000.0
			if v, ok := msg["timeout_ms"].(float64); ok && v > 0 {
				timeoutMs = v
			}

			go func(interval time.Duration, maxLife time.Duration) {
				hbTicker := time.NewTicker(interval)
				expTimer := time.NewTimer(maxLife)
				defer hbTicker.Stop()
				defer expTimer.Stop()
				for {
					select {
					case <-s.doneCh:
						return
					case <-hbTicker.C:
						_ = sendJSON(map[string]string{"op": "heartbeat"})
					case <-expTimer.C:
						s.mu.Lock()
						if s.status == "pending" || s.status == "scanned" {
							s.status = "expired"
							s.errMsg = "Mã QR đã hết hạn"
						}
						s.mu.Unlock()
						s.close()
						return
					}
				}
			}(time.Duration(hbMs)*time.Millisecond, time.Duration(timeoutMs)*time.Millisecond)

			if err := sendJSON(map[string]string{
				"op":                 "init",
				"encoded_public_key": encodedPubKey,
			}); err != nil {
				signalReady(err)
				return
			}

		case "nonce_proof":
			encNonceB64, _ := msg["encrypted_nonce"].(string)
			encNonce, decErr := base64.StdEncoding.DecodeString(encNonceB64)
			if decErr != nil {
				signalReady(decErr)
				return
			}
			nonce, rsaErr := rsa.DecryptOAEP(sha256.New(), rand.Reader, s.privKey, encNonce, nil)
			if rsaErr != nil {
				signalReady(rsaErr)
				return
			}
			sum := sha256.Sum256(nonce)
			proof := base64.RawURLEncoding.EncodeToString(sum[:])
			if err := sendJSON(map[string]string{
				"op":    "nonce_proof",
				"proof": proof,
			}); err != nil {
				signalReady(err)
				return
			}

		case "pending_remote_init":
			fingerprint, _ := msg["fingerprint"].(string)
			qrURL := "https://discord.com/ra/" + fingerprint
			pngBytes, pngErr := qrcode.Encode(qrURL, qrcode.Medium, 256)
			if pngErr != nil {
				signalReady(pngErr)
				return
			}
			s.mu.Lock()
			s.qrURL = qrURL
			s.qrImage = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
			s.mu.Unlock()
			signalReady(nil)

		case "pending_ticket":
			encPayloadB64, _ := msg["encrypted_user_payload"].(string)
			if encPayload, err := base64.StdEncoding.DecodeString(encPayloadB64); err == nil {
				if payload, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, s.privKey, encPayload, nil); err == nil {
					parts := strings.SplitN(string(payload), ":", 4)
					if len(parts) >= 4 {
						uid, _, avatarHash, username := parts[0], parts[1], parts[2], parts[3]
						avatarURL := ""
						if avatarHash != "" {
							avatarURL = fmt.Sprintf("https://cdn.discordapp.com/avatars/%s/%s.png", uid, avatarHash)
						}
						s.mu.Lock()
						s.status = "scanned"
						s.scannedUser = &QRScannedUser{
							ID:        uid,
							Username:  username,
							AvatarURL: avatarURL,
						}
						s.mu.Unlock()
					}
				}
			}

		case "pending_login":
			ticket, _ := msg["ticket"].(string)
			token, cookieStr, capInfo, exchErr := s.exchangeQRTicket(ticket, "", "")
			s.mu.Lock()
			s.ticket = ticket
			if capInfo != nil {
				s.status = "captcha"
				s.captchaRequired = true
				s.captchaSitekey = capInfo.sitekey
				s.captchaRqdata = capInfo.rqdata
				s.captchaRqtoken = capInfo.rqtoken
				s.captchaService = capInfo.service
				s.errMsg = "Vui lòng giải Captcha để hoàn tất đăng nhập QR"
			} else if exchErr != nil {
				s.status = "error"
				s.errMsg = exchErr.Error()
			} else {
				s.status = "completed"
				s.token = token
				s.cookie = cookieStr
			}
			s.mu.Unlock()
			return

		case "cancel":
			s.mu.Lock()
			s.status = "cancelled"
			s.errMsg = "Đã hủy đăng nhập QR trên điện thoại"
			s.mu.Unlock()
			return
		}
	}
}

type qrCaptchaChallenge struct {
	sitekey string
	rqdata  string
	rqtoken string
	service string
}

// SubmitDiscordQRCaptcha completes a QR login that paused for a user-solved captcha.
func SubmitDiscordQRCaptcha(sessionID, captchaKey string) (QRSessionStatus, error) {
	qrSessionsMu.RLock()
	sess, ok := qrSessions[sessionID]
	qrSessionsMu.RUnlock()
	if !ok {
		return QRSessionStatus{}, fmt.Errorf("Phiên QR không tồn tại hoặc đã hết hạn")
	}

	sess.mu.RLock()
	ticket := sess.ticket
	rqtoken := sess.captchaRqtoken
	sess.mu.RUnlock()

	if ticket == "" {
		return QRSessionStatus{}, fmt.Errorf("Chưa có ticket QR để xác thực")
	}

	token, cookieStr, capInfo, err := sess.exchangeQRTicket(ticket, captchaKey, rqtoken)
	sess.mu.Lock()
	if capInfo != nil {
		sess.status = "captcha"
		sess.captchaRequired = true
		sess.captchaSitekey = capInfo.sitekey
		sess.captchaRqdata = capInfo.rqdata
		sess.captchaRqtoken = capInfo.rqtoken
		sess.captchaService = capInfo.service
		sess.errMsg = "Captcha chưa hợp lệ, vui lòng thử lại"
	} else if err != nil {
		sess.status = "error"
		sess.errMsg = err.Error()
	} else {
		sess.status = "completed"
		sess.captchaRequired = false
		sess.token = token
		sess.cookie = cookieStr
		sess.errMsg = ""
	}
	sess.mu.Unlock()
	return sess.snapshot(), err
}

func (s *qrSession) exchangeQRTicket(ticket, captchaKey, captchaRqtoken string) (string, string, *qrCaptchaChallenge, error) {
	headers := buildDiscordHeaders(s.fp)
	if strings.TrimSpace(captchaKey) != "" {
		headers.Set("x-captcha-key", strings.TrimSpace(captchaKey))
		if strings.TrimSpace(captchaRqtoken) != "" {
			headers.Set("x-captcha-rqtoken", strings.TrimSpace(captchaRqtoken))
		}
	}
	jar, _ := cookiejar.New(nil)
	discordURL, _ := url.Parse("https://discord.com")
	jar.SetCookies(discordURL, []*http.Cookie{
		{Name: "__dcfduid", Value: s.fp.DCFDuid, Domain: ".discord.com", Path: "/"},
		{Name: "__sdcfduid", Value: s.fp.SDCFDuid, Domain: ".discord.com", Path: "/"},
		{Name: "locale", Value: s.fp.Locale, Domain: ".discord.com", Path: "/"},
		{Name: "optanonalertboxclosed", Value: "2024-01-01t00:00:00.000z", Domain: ".discord.com", Path: "/"},
	})

	client := &http.Client{
		Jar:     jar,
		Timeout: 20 * time.Second,
	}

	// Obtain x-fingerprint from /experiments to satisfy Discord anti-abuse checks
	ctxProps := base64.StdEncoding.EncodeToString([]byte(`{"location":"Login"}`))
	if expReq, expErr := http.NewRequest(http.MethodGet, "https://discord.com/api/v9/experiments", nil); expErr == nil {
		expReq.Header = headers.Clone()
		expReq.Header.Set("x-context-properties", ctxProps)
		if expResp, doErr := client.Do(expReq); doErr == nil {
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

	payload, _ := json.Marshal(map[string]string{"ticket": ticket})
	req, err := http.NewRequest(http.MethodPost, "https://discord.com/api/v9/users/@me/remote-auth/login", bytes.NewReader(payload))
	if err != nil {
		return "", "", nil, err
	}
	req.Header = headers

	resp, err := client.Do(req)
	if err != nil {
		return "", "", nil, err
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", nil, err
	}

	var data map[string]any
	if err := json.Unmarshal(rawBody, &data); err != nil {
		return "", "", nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(rawBody))
	}
	if sitekey, hasSitekey := data["captcha_sitekey"].(string); hasSitekey && sitekey != "" {
		rqdata, _ := data["captcha_rqdata"].(string)
		rqtoken, _ := data["captcha_rqtoken"].(string)
		service, _ := data["captcha_service"].(string)
		return "", "", &qrCaptchaChallenge{
			sitekey: sitekey,
			rqdata:  rqdata,
			rqtoken: rqtoken,
			service: service,
		}, nil
	}
	if resp.StatusCode != http.StatusOK {
		utils.AddQuestLog("error", fmt.Sprintf("[QR] remote-auth/login HTTP %d: %s", resp.StatusCode, string(rawBody)))
		if _, hasCaptcha := data["captcha_key"]; hasCaptcha {
			return "", "", nil, fmt.Errorf("Discord yêu cầu xác minh Captcha")
		}
		if msg, ok := data["message"].(string); ok && msg != "" {
			return "", "", nil, fmt.Errorf("%s", msg)
		}
		return "", "", nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(rawBody))
	}

	encTokenB64, _ := data["encrypted_token"].(string)
	if encTokenB64 == "" {
		return "", "", nil, fmt.Errorf("không nhận được encrypted_token từ Discord")
	}
	encToken, err := base64.StdEncoding.DecodeString(encTokenB64)
	if err != nil {
		return "", "", nil, err
	}
	decToken, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, s.privKey, encToken, nil)
	if err != nil {
		return "", "", nil, err
	}
	return decodeDiscordToken(string(decToken)), formatJarCookies(jar, discordURL), nil, nil
}
