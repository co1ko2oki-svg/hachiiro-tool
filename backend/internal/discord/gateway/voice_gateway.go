package gateway

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"arychi-web/backend/internal/discord/events"
	"arychi-web/backend/internal/discord/reconnect"
	"arychi-web/backend/internal/discord/rest"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/nacl/secretbox"
)

func GenerateStreamKey(streamType, guildID, channelID, userID string) string {
	if streamType == "call" || guildID == "" {
		return fmt.Sprintf("call:%s:%s", channelID, userID)
	}
	return fmt.Sprintf("guild:%s:%s:%s", guildID, channelID, userID)
}

func ParseStreamKey(streamKey string) (streamType, guildID, channelID, userID string) {
	parts := strings.Split(streamKey, ":")
	if len(parts) == 4 && parts[0] == "guild" {
		return parts[0], parts[1], parts[2], parts[3]
	}
	if len(parts) == 3 && parts[0] == "call" {
		return parts[0], "", parts[1], parts[2]
	}
	return "", "", "", ""
}

type VoiceStreamDescriptor struct {
	Type       string `json:"type"`
	RID        string `json:"rid"`
	Quality    int    `json:"quality"`
	Active     bool   `json:"active,omitempty"`
	SSRC       uint32 `json:"ssrc,omitempty"`
	RTXSSRC    uint32 `json:"rtx_ssrc,omitempty"`
	MaxBitrate int    `json:"max_bitrate,omitempty"`
	MaxFPS     int    `json:"max_framerate,omitempty"`
}

type VoiceReadyPayload struct {
	SSRC    uint32   `json:"ssrc"`
	IP      string   `json:"ip"`
	Port    int      `json:"port"`
	Modes   []string `json:"modes"`
	Streams []struct {
		Type    string `json:"type"`
		RID     string `json:"rid"`
		Quality int    `json:"quality"`
		SSRC    uint32 `json:"ssrc"`
		RTXSSRC uint32 `json:"rtx_ssrc"`
	} `json:"streams"`
}

type VoiceHelloPayload struct {
	HeartbeatInterval float64 `json:"heartbeat_interval"`
}

type VoicePacket struct {
	Op  events.VoiceOpcode `json:"op"`
	D   json.RawMessage    `json:"d,omitempty"`
	Seq *int64             `json:"seq,omitempty"`
}

type MediaMetrics struct {
	State          string `json:"state"`
	VoiceRTTMs     int64  `json:"voiceRttMs"`
	UDPDiscoveryMs int64  `json:"udpDiscoveryMs"`
	Reconnects     int64  `json:"reconnects"`
	HeartbeatsSent int64  `json:"heartbeatsSent"`
	HeartbeatACKs  int64  `json:"heartbeatAcks"`
	PacketsSent    int64  `json:"packetsSent"`
	SelectedMode   string `json:"selectedMode,omitempty"`
	LastError      string `json:"lastError,omitempty"`
}

type MediaConnection struct {
	mu      sync.RWMutex
	writeMu sync.Mutex

	ServerID  string
	UserID    string
	ChannelID string
	SessionID string
	Token     string
	Endpoint  string
	StreamKey string
	IsStream  bool

	conn        *websocket.Conn
	udpConn     *net.UDPConn
	ctx         context.Context
	cancel      context.CancelFunc
	seqAck      atomic.Int64
	readyParams *VoiceReadyPayload
	readyCh     chan struct{}
	readyOnce   sync.Once
	readyErr    error
	loopStarted atomic.Bool
	closed      atomic.Bool

	state           string
	lastError       string
	lastHBSent      atomic.Int64
	awaitingACK     atomic.Bool
	voiceRTTMs      atomic.Int64
	udpDiscoveryMs  atomic.Int64
	reconnects      atomic.Int64
	heartbeatsSent  atomic.Int64
	heartbeatsACKed atomic.Int64
	packetsSent     atomic.Int64

	rtpMu        sync.Mutex
	secretKey    [32]byte
	hasSecretKey bool
	voiceMode    string
	rtpSeq       uint16
	rtpTimestamp uint32
	rtpNonce     uint32
}

func NewMediaConnection(serverID, userID, channelID string) *MediaConnection {
	ctx, cancel := context.WithCancel(context.Background())
	mc := &MediaConnection{
		ServerID:  serverID,
		UserID:    userID,
		ChannelID: channelID,
		ctx:       ctx,
		cancel:    cancel,
		readyCh:   make(chan struct{}),
		state:     "INIT",
	}
	mc.seqAck.Store(-1)
	mc.voiceRTTMs.Store(-1)
	mc.udpDiscoveryMs.Store(-1)
	return mc
}

func (m *MediaConnection) Metrics() MediaMetrics {
	m.mu.RLock()
	st := m.state
	lastErr := m.lastError
	m.mu.RUnlock()

	m.rtpMu.Lock()
	mode := m.voiceMode
	m.rtpMu.Unlock()

	return MediaMetrics{
		State:          st,
		VoiceRTTMs:     m.voiceRTTMs.Load(),
		UDPDiscoveryMs: m.udpDiscoveryMs.Load(),
		Reconnects:     m.reconnects.Load(),
		HeartbeatsSent: m.heartbeatsSent.Load(),
		HeartbeatACKs:  m.heartbeatsACKed.Load(),
		PacketsSent:    m.packetsSent.Load(),
		SelectedMode:   mode,
		LastError:      lastErr,
	}
}

func (m *MediaConnection) failReady(err error) {
	m.mu.Lock()
	if m.readyErr == nil {
		m.readyErr = err
	}
	if err != nil {
		m.lastError = err.Error()
		m.state = "ERROR"
	}
	m.mu.Unlock()
	m.readyOnce.Do(func() {
		close(m.readyCh)
	})
}

func (m *MediaConnection) markReady() {
	m.mu.Lock()
	m.state = "READY"
	m.lastError = ""
	m.mu.Unlock()
	m.readyOnce.Do(func() {
		close(m.readyCh)
	})
}

func (m *MediaConnection) maybeStartLoop() {
	m.mu.RLock()
	readyToDial := m.SessionID != "" && m.Token != "" && m.Endpoint != ""
	m.mu.RUnlock()
	if readyToDial && !m.closed.Load() && m.loopStarted.CompareAndSwap(false, true) {
		go m.connectLoop(false)
	}
}

func (m *MediaConnection) SetSession(sessionID string) {
	m.mu.Lock()
	m.SessionID = sessionID
	m.mu.Unlock()
	m.maybeStartLoop()
}

func (m *MediaConnection) SetTokens(endpoint, token string) {
	m.mu.Lock()
	m.Endpoint = endpoint
	m.Token = token
	m.mu.Unlock()
	m.maybeStartLoop()
}

func (m *MediaConnection) WaitReady(ctx context.Context) error {
	select {
	case <-m.readyCh:
		m.mu.RLock()
		err := m.readyErr
		m.mu.RUnlock()
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-m.ctx.Done():
		m.mu.RLock()
		err := m.readyErr
		m.mu.RUnlock()
		if err != nil {
			return err
		}
		return fmt.Errorf("media connection closed")
	}
}

func (m *MediaConnection) Close() {
	if !m.closed.CompareAndSwap(false, true) {
		return
	}
	m.cancel()
	m.mu.Lock()
	conn := m.conn
	m.conn = nil
	udp := m.udpConn
	m.udpConn = nil
	m.mu.Unlock()
	if udp != nil {
		_ = udp.Close()
	}
	if conn != nil {
		m.writeMu.Lock()
		_ = conn.Close()
		m.writeMu.Unlock()
	}
}

func (m *MediaConnection) connectLoop(resuming bool) {
	backoff := reconnect.NewBackoff(500*time.Millisecond, 15*time.Second, 5)
	for !m.closed.Load() && m.ctx.Err() == nil {
		m.mu.RLock()
		endpoint := m.Endpoint
		m.mu.RUnlock()
		if endpoint == "" {
			m.failReady(fmt.Errorf("missing voice endpoint"))
			return
		}

		m.mu.Lock()
		m.state = "CONNECTING"
		m.mu.Unlock()

		wsURL := endpoint
		if !strings.HasPrefix(wsURL, "wss://") && !strings.HasPrefix(wsURL, "ws://") {
			wsURL = "wss://" + strings.TrimSuffix(wsURL, ":80") + "/?v=8"
		} else if !strings.Contains(wsURL, "?") {
			wsURL = strings.TrimRight(wsURL, "/") + "/?v=8"
		}

		dialer := websocket.Dialer{
			HandshakeTimeout: 10 * time.Second,
			Proxy:            http.ProxyFromEnvironment,
		}
		headers := http.Header{}
		headers.Set("User-Agent", rest.DesktopUserAgent)

		conn, _, err := dialer.DialContext(m.ctx, wsURL, headers)
		if err != nil {
			delay, ok := backoff.NextDelay()
			if !ok {
				m.failReady(fmt.Errorf("voice websocket dial failed: %w", err))
				return
			}
			m.mu.Lock()
			m.lastError = err.Error()
			m.state = "RECONNECTING"
			m.mu.Unlock()
			m.reconnects.Add(1)
			timer := time.NewTimer(delay)
			select {
			case <-m.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				continue
			}
		}

		m.mu.Lock()
		m.conn = conn
		m.mu.Unlock()
		m.awaitingACK.Store(false)

		if resuming {
			_ = m.sendResume()
		} else {
			_ = m.sendIdentify()
		}

		hbCtx, hbCancel := context.WithCancel(m.ctx)
		shouldResume := false
		shouldRetry := false

		for {
			_ = conn.SetReadDeadline(time.Now().Add(45 * time.Second))
			msgType, data, err := conn.ReadMessage()
			if err != nil {
				hbCancel()
				if closeErr, ok := err.(*websocket.CloseError); ok {
					act := reconnect.ClassifyVoiceCloseCode(closeErr.Code)
					m.mu.Lock()
					m.lastError = act.Reason
					m.mu.Unlock()
					if act.CanReconnect {
						shouldRetry = true
						shouldResume = !act.ShouldClearSession
					} else {
						m.failReady(fmt.Errorf("voice closed (%d): %s", closeErr.Code, act.Reason))
					}
				} else if !m.closed.Load() && m.ctx.Err() == nil {
					shouldRetry = true
					shouldResume = true
				}
				break
			}
			if msgType == websocket.BinaryMessage {
				if len(data) >= 2 {
					seq := int64(uint16(data[0])<<8 | uint16(data[1]))
					m.seqAck.Store(seq)
				}
				continue
			}

			var pkt VoicePacket
			if err := json.Unmarshal(data, &pkt); err != nil {
				continue
			}
			if pkt.Seq != nil {
				m.seqAck.Store(*pkt.Seq)
			}

			switch pkt.Op {
			case events.VoiceOpHello:
				var hello VoiceHelloPayload
				if err := json.Unmarshal(pkt.D, &hello); err == nil && hello.HeartbeatInterval > 0 {
					go m.heartbeatLoop(hbCtx, time.Duration(hello.HeartbeatInterval)*time.Millisecond)
				}

			case events.VoiceOpHeartbeatAck:
				now := time.Now().UnixMilli()
				m.awaitingACK.Store(false)
				m.heartbeatsACKed.Add(1)
				sent := m.lastHBSent.Load()
				if sent > 0 && now >= sent {
					m.voiceRTTMs.Store(now - sent)
				}

			case events.VoiceOpReady:
				var ready VoiceReadyPayload
				if err := json.Unmarshal(pkt.D, &ready); err == nil {
					m.mu.Lock()
					m.readyParams = &ready
					m.mu.Unlock()
					go func(r VoiceReadyPayload) {
						if discErr := m.discoverUDPAndSelectProtocol(&r); discErr != nil {
							m.mu.Lock()
							m.lastError = discErr.Error()
							m.mu.Unlock()
							_ = conn.Close()
						}
					}(ready)
				}

			case events.VoiceOpSelectProtocolAck:
				var ack struct {
					Mode      string `json:"mode"`
					SecretKey []int  `json:"secret_key"`
				}
				if json.Unmarshal(pkt.D, &ack) == nil && len(ack.SecretKey) == 32 {
					m.rtpMu.Lock()
					m.voiceMode = ack.Mode
					for i, b := range ack.SecretKey {
						m.secretKey[i] = byte(b)
					}
					m.hasSecretKey = true
					m.rtpMu.Unlock()
				}
				backoff.Reset()
				m.markReady()

			case events.VoiceOpResumed:
				backoff.Reset()
				m.markReady()

			case events.VoiceOpDavePrepareTransition:
				var d struct {
					TransitionID int `json:"transition_id"`
				}
				if json.Unmarshal(pkt.D, &d) == nil && d.TransitionID != 0 {
					_ = m.SendOpcode(events.VoiceOpDaveTransitionReady, map[string]interface{}{
						"transition_id": d.TransitionID,
					})
				}
			}
		}

		hbCancel()
		_ = conn.Close()
		m.mu.Lock()
		if m.conn == conn {
			m.conn = nil
		}
		m.mu.Unlock()

		if !shouldRetry || m.closed.Load() || m.ctx.Err() != nil {
			return
		}
		resuming = shouldResume
		m.reconnects.Add(1)
		delay, ok := backoff.NextDelay()
		if !ok {
			m.failReady(fmt.Errorf("voice reconnect limit reached"))
			return
		}
		timer := time.NewTimer(delay)
		select {
		case <-m.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (m *MediaConnection) heartbeatLoop(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if m.awaitingACK.Load() {
				m.mu.RLock()
				conn := m.conn
				m.mu.RUnlock()
				if conn != nil {
					_ = conn.Close()
				}
				return
			}
			m.lastHBSent.Store(time.Now().UnixMilli())
			m.awaitingACK.Store(true)
			m.heartbeatsSent.Add(1)
			if err := m.SendOpcode(events.VoiceOpHeartbeat, map[string]interface{}{
				"t":       time.Now().UnixMilli(),
				"seq_ack": m.seqAck.Load(),
			}); err != nil {
				return
			}
		}
	}
}

func pickBestVoiceMode(modes []string) string {
	preferred := []string{
		"aead_xchacha20_poly1305_rtpsize",
		"aead_aes256_gcm_rtpsize",
		"xsalsa20_poly1305_lite",
		"xsalsa20_poly1305_suffix",
		"xsalsa20_poly1305",
	}
	for _, want := range preferred {
		for _, avail := range modes {
			if avail == want {
				return want
			}
		}
	}
	if len(modes) > 0 {
		return modes[0]
	}
	return "xsalsa20_poly1305"
}

func (m *MediaConnection) discoverUDPAndSelectProtocol(ready *VoiceReadyPayload) error {
	if ready == nil || ready.IP == "" || ready.Port <= 0 {
		return fmt.Errorf("invalid voice ready endpoint")
	}

	discStart := time.Now()
	raddr := &net.UDPAddr{
		IP:   net.ParseIP(ready.IP),
		Port: ready.Port,
	}
	udpConn, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		return err
	}

	m.mu.Lock()
	if m.udpConn != nil {
		_ = m.udpConn.Close()
	}
	m.udpConn = udpConn
	m.mu.Unlock()

	// Discord 74-byte IP Discovery packet
	req := make([]byte, 74)
	binary.BigEndian.PutUint16(req[0:2], 1)  // Type: Request
	binary.BigEndian.PutUint16(req[2:4], 70) // Length: 70
	binary.BigEndian.PutUint32(req[4:8], ready.SSRC)

	_ = udpConn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if _, err := udpConn.Write(req); err != nil {
		return err
	}

	resp := make([]byte, 74)
	_ = udpConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, err := udpConn.Read(resp)
	if err != nil || n < 74 {
		if err != nil {
			return err
		}
		return fmt.Errorf("short UDP discovery response: %d", n)
	}
	m.udpDiscoveryMs.Store(time.Since(discStart).Milliseconds())

	ipRaw := resp[8:72]
	ipStr := strings.TrimRight(string(ipRaw), "\x00")
	port := int(binary.BigEndian.Uint16(resp[72:74]))
	mode := pickBestVoiceMode(ready.Modes)

	if err := m.SendOpcode(events.VoiceOpSelectProtocol, map[string]interface{}{
		"protocol": "udp",
		"data": map[string]interface{}{
			"address": ipStr,
			"port":    port,
			"mode":    mode,
		},
		"codecs": []map[string]interface{}{
			{"name": "opus", "type": "audio", "priority": 1000, "payload_type": 120},
			{"name": "H264", "type": "video", "priority": 1000, "payload_type": 101, "rtx_payload_type": 102, "encode": true, "decode": true},
			{"name": "H265", "type": "video", "priority": 1000, "payload_type": 103, "rtx_payload_type": 104, "encode": true, "decode": true},
			{"name": "VP8", "type": "video", "priority": 1000, "payload_type": 105, "rtx_payload_type": 106, "encode": true, "decode": true},
		},
	}); err != nil {
		return err
	}

	// Maintain UDP NAT mapping & Discord media keepalive
	go m.udpKeepaliveLoop(udpConn)
	return nil
}

func (m *MediaConnection) udpKeepaliveLoop(udpConn *net.UDPConn) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var counter uint32
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			if m.closed.Load() {
				return
			}
			counter++
			pkt := make([]byte, 9)
			pkt[0] = 0xC9
			binary.BigEndian.PutUint32(pkt[1:5], counter)
			_ = udpConn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if _, err := udpConn.Write(pkt); err != nil {
				return
			}
		}
	}
}

func (m *MediaConnection) sendIdentify() error {
	m.mu.RLock()
	serverID := m.ServerID
	userID := m.UserID
	sessionID := m.SessionID
	token := m.Token
	m.mu.RUnlock()

	return m.SendOpcode(events.VoiceOpIdentify, map[string]interface{}{
		"server_id":  serverID,
		"user_id":    userID,
		"session_id": sessionID,
		"token":      token,
		"video":      true,
		"streams": []map[string]interface{}{
			{"type": "video", "rid": "100", "quality": 100},
		},
		"max_dave_protocol_version": 0,
	})
}

func (m *MediaConnection) sendResume() error {
	m.mu.RLock()
	serverID := m.ServerID
	sessionID := m.SessionID
	token := m.Token
	m.mu.RUnlock()

	return m.SendOpcode(events.VoiceOpResume, map[string]interface{}{
		"server_id":  serverID,
		"session_id": sessionID,
		"token":      token,
		"seq_ack":    m.seqAck.Load(),
	})
}

func (m *MediaConnection) SetVideoAttributes(enabled bool, width, height, fps int) error {
	m.mu.RLock()
	rp := m.readyParams
	m.mu.RUnlock()
	if rp == nil {
		return nil
	}

	var videoSSRC, rtxSSRC uint32
	if len(rp.Streams) > 0 {
		videoSSRC = rp.Streams[0].SSRC
		rtxSSRC = rp.Streams[0].RTXSSRC
	}

	if !enabled {
		return m.SendOpcode(events.VoiceOpVideo, map[string]interface{}{
			"audio_ssrc": rp.SSRC,
			"video_ssrc": 0,
			"rtx_ssrc":   0,
			"streams":    []interface{}{},
		})
	}

	return m.SendOpcode(events.VoiceOpVideo, map[string]interface{}{
		"audio_ssrc": rp.SSRC,
		"video_ssrc": videoSSRC,
		"rtx_ssrc":   rtxSSRC,
		"streams": []map[string]interface{}{
			{
				"type":          "video",
				"rid":           "100",
				"ssrc":          videoSSRC,
				"active":        true,
				"quality":       100,
				"rtx_ssrc":      rtxSSRC,
				"max_bitrate":   10000000,
				"max_framerate": fps,
				"max_resolution": map[string]interface{}{
					"type":   "fixed",
					"width":  width,
					"height": height,
				},
			},
		},
	})
}

func (m *MediaConnection) SetSpeaking(speaking int) error {
	m.mu.RLock()
	rp := m.readyParams
	m.mu.RUnlock()
	if rp == nil {
		return nil
	}
	return m.SendOpcode(events.VoiceOpSpeaking, map[string]interface{}{
		"delay":    0,
		"speaking": speaking,
		"ssrc":     rp.SSRC,
	})
}

func (m *MediaConnection) SelectWebRTCProtocol(sdp string) error {
	return m.SendOpcode(events.VoiceOpSelectProtocol, map[string]interface{}{
		"protocol":          "webrtc",
		"data":              sdp,
		"sdp":               sdp,
		"rtc_connection_id": uuid.NewString(),
		"codecs": []map[string]interface{}{
			{"name": "opus", "type": "audio", "priority": 1000, "payload_type": 120},
			{"name": "H264", "type": "video", "priority": 1000, "payload_type": 101, "rtx_payload_type": 102, "encode": true, "decode": true},
			{"name": "H265", "type": "video", "priority": 1000, "payload_type": 103, "rtx_payload_type": 104, "encode": true, "decode": true},
			{"name": "VP8", "type": "video", "priority": 1000, "payload_type": 105, "rtx_payload_type": 106, "encode": true, "decode": true},
			{"name": "VP9", "type": "video", "priority": 1000, "payload_type": 107, "rtx_payload_type": 108, "encode": true, "decode": true},
			{"name": "AV1", "type": "video", "priority": 1000, "payload_type": 109, "rtx_payload_type": 110, "encode": true, "decode": true},
		},
	})
}

func (m *MediaConnection) SendOpcode(op events.VoiceOpcode, data interface{}) error {
	raw, err := json.Marshal(map[string]interface{}{
		"op": op,
		"d":  data,
	})
	if err != nil {
		return err
	}
	return m.SendMessageRaw(raw)
}

func (m *MediaConnection) SendMessageRaw(raw []byte) error {
	m.mu.RLock()
	conn := m.conn
	m.mu.RUnlock()
	if conn == nil {
		return fmt.Errorf("voice websocket not connected")
	}
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return conn.WriteMessage(websocket.TextMessage, raw)
}

// SendOpusFrame encrypts a 20ms Opus frame into a Discord Voice RTP packet and sends it over UDP.
func (m *MediaConnection) SendOpusFrame(opus []byte) error {
	if len(opus) == 0 {
		return nil
	}
	m.mu.RLock()
	udp := m.udpConn
	rp := m.readyParams
	m.mu.RUnlock()
	if udp == nil || rp == nil {
		return fmt.Errorf("voice UDP not ready")
	}

	m.rtpMu.Lock()
	if !m.hasSecretKey {
		m.rtpMu.Unlock()
		return fmt.Errorf("voice secret_key not received yet")
	}
	m.rtpSeq++
	seq := m.rtpSeq
	ts := m.rtpTimestamp
	m.rtpTimestamp += 960 // 20ms @ 48kHz
	m.rtpNonce++
	nonceVal := m.rtpNonce
	mode := m.voiceMode
	key := m.secretKey
	m.rtpMu.Unlock()

	header := make([]byte, 12)
	header[0] = 0x80
	header[1] = 0x78
	binary.BigEndian.PutUint16(header[2:4], seq)
	binary.BigEndian.PutUint32(header[4:8], ts)
	binary.BigEndian.PutUint32(header[8:12], rp.SSRC)

	var packet []byte
	switch {
	case strings.Contains(mode, "xchacha20_poly1305"):
		aead, err := chacha20poly1305.NewX(key[:])
		if err != nil {
			return err
		}
		var nonce24 [24]byte
		binary.BigEndian.PutUint32(nonce24[0:4], nonceVal)
		sealed := aead.Seal(nil, nonce24[:], opus, header)
		packet = make([]byte, 12+len(sealed)+4)
		copy(packet[0:12], header)
		copy(packet[12:12+len(sealed)], sealed)
		copy(packet[12+len(sealed):], nonce24[0:4])

	default:
		var nonce24 [24]byte
		if strings.Contains(mode, "lite") {
			binary.BigEndian.PutUint32(nonce24[0:4], nonceVal)
		} else {
			copy(nonce24[0:12], header)
		}
		sealed := secretbox.Seal(nil, opus, &nonce24, &key)
		if strings.Contains(mode, "lite") {
			packet = make([]byte, 12+len(sealed)+4)
			copy(packet[0:12], header)
			copy(packet[12:12+len(sealed)], sealed)
			copy(packet[12+len(sealed):], nonce24[0:4])
		} else {
			packet = make([]byte, 12+len(sealed))
			copy(packet[0:12], header)
			copy(packet[12:], sealed)
		}
	}

	_ = udp.SetWriteDeadline(time.Now().Add(1 * time.Second))
	if _, err := udp.Write(packet); err != nil {
		return err
	}
	m.packetsSent.Add(1)
	return nil
}
