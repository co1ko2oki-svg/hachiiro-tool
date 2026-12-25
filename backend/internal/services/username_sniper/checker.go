package username_sniper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	userAgent       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	maxResponseSize = 32 << 10
	defaultRetry    = 5 * time.Second
)

type checkStatus int

const (
	stAvailable checkStatus = iota
	stTaken
	stInvalid
	stRateLimit
	stProxyAuth
	stError
)

type errKind int

const (
	ekNone errKind = iota
	ekTimeout
	ekProxy
	ekHTTP
	ekLocal
)

type CheckResult struct {
	Status     checkStatus
	Kind       errKind
	RetryAfter time.Duration
	Message    string
	Latency    time.Duration
}

type attemptResponse struct {
	Taken      *bool    `json:"taken"`
	RetryAfter *float64 `json:"retry_after"`
	Message    string   `json:"message"`
}

func endpointTag(u string) string {
	switch {
	case strings.Contains(u, "/v10/"):
		return "v10"
	case strings.Contains(u, "/v9/"):
		return "v9"
	}
	return "api"
}

func checkUsername(parent context.Context, px *Proxy, endpoint, username string, timeout time.Duration) CheckResult {
	client, ephemeral, err := px.acquireClient(timeout)
	if err != nil {
		return CheckResult{Status: stError, Kind: ekProxy, Message: err.Error()}
	}
	if ephemeral {
		defer client.CloseIdleConnections()
	}

	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	body := `{"username":"` + username + `"}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return CheckResult{Status: stError, Kind: ekHTTP, Message: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		r := classifyNetError(err, ctx)
		r.Latency = time.Since(start)
		return r
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	latency := time.Since(start)
	if err != nil {
		r := classifyNetError(err, ctx)
		r.Latency = latency
		return r
	}
	r := classifyResponse(resp.StatusCode, resp.Header, raw)
	r.Latency = latency
	return r
}

func classifyResponse(status int, h http.Header, raw []byte) CheckResult {
	var data attemptResponse
	parsed := json.Unmarshal(raw, &data) == nil

	switch status {
	case http.StatusOK:
		if parsed && data.Taken != nil {
			if *data.Taken {
				return CheckResult{Status: stTaken}
			}
			return CheckResult{Status: stAvailable}
		}
		return CheckResult{Status: stError, Kind: ekHTTP, Message: "unexpected 200 payload"}
	case http.StatusTooManyRequests:
		return CheckResult{Status: stRateLimit, RetryAfter: retryAfter(parsed, data, h)}
	case http.StatusBadRequest:
		msg := data.Message
		if msg == "" {
			msg = "Bad Request"
		}
		return CheckResult{Status: stInvalid, Message: msg}
	case http.StatusProxyAuthRequired:
		return CheckResult{Status: stProxyAuth, Kind: ekProxy, Message: "Proxy 407: sai tài khoản/token hoặc hết GB"}
	}
	msg := "HTTP " + strconv.Itoa(status)
	if data.Message != "" {
		msg += " " + data.Message
	}
	return CheckResult{Status: stError, Kind: ekHTTP, Message: msg}
}

func retryAfter(parsed bool, data attemptResponse, h http.Header) time.Duration {
	const pad = 150 * time.Millisecond
	if parsed && data.RetryAfter != nil && *data.RetryAfter >= 0 {
		return time.Duration(*data.RetryAfter*float64(time.Second)) + pad
	}
	if v, err := strconv.ParseFloat(h.Get("Retry-After"), 64); err == nil && v >= 0 {
		return time.Duration(v*float64(time.Second)) + pad
	}
	return defaultRetry
}

func classifyNetError(err error, ctx context.Context) CheckResult {
	msg := err.Error()
	lower := strings.ToLower(msg)
	var ne net.Error
	switch {
	case strings.Contains(msg, "407") || strings.Contains(lower, "proxy authentication"):
		return CheckResult{Status: stProxyAuth, Kind: ekProxy, Message: "Proxy 407: sai tài khoản/token hoặc hết GB"}
	case strings.Contains(lower, "only one usage of each socket address"),
		strings.Contains(lower, "address already in use"),
		strings.Contains(lower, "no buffer space"):
		return CheckResult{Status: stError, Kind: ekLocal, Message: "EADDRINUSE"}
	case errors.Is(ctx.Err(), context.DeadlineExceeded),
		errors.As(err, &ne) && ne.Timeout():
		return CheckResult{Status: stError, Kind: ekTimeout, Message: "ETIMEDOUT"}
	}
	return CheckResult{Status: stError, Kind: ekProxy, Message: shortError(msg)}
}

func shortError(msg string) string {
	if i := strings.LastIndex(msg, ": "); i >= 0 && i+2 < len(msg) {
		return msg[i+2:]
	}
	return msg
}

var webhookClient = &http.Client{Timeout: 5 * time.Second}

func sendWebhook(webhookURL, username, mode, endpoint string) {
	if webhookURL == "" {
		return
	}
	payload := map[string]any{
		"embeds": []map[string]any{{
			"title": "Username Available!",
			"color": 0x57f287,
			"fields": []map[string]any{
				{"name": "Username", "value": "`" + username + "`", "inline": true},
				{"name": "Mode", "value": "`" + strings.ToUpper(mode) + "`", "inline": true},
				{"name": "Endpoint", "value": "`" + endpointTag(endpoint) + "`", "inline": true},
			},
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		}},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	go func() {
		resp, err := webhookClient.Post(webhookURL, "application/json", bytes.NewReader(raw))
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}()
}
