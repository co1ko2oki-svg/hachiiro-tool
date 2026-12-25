package username_sniper

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	reScheme    = regexp.MustCompile(`(?i)^(https?|socks4a?|socks5h?)://`)
	reTemplate  = regexp.MustCompile(`(?i)\{(session|rand)\}`)
	reSid       = regexp.MustCompile(`(?i)-sid-[a-z0-9_-]+`)
	reSession   = regexp.MustCompile(`(?i)([_-])session-[a-z0-9_-]+`)
	errAllDead  = errors.New("toàn bộ proxy đã chết / lỗi xác thực")
	errSocks4No = errors.New("socks4 rejected")
)

const tokenChars = "abcdefghijklmnopqrstuvwxyz0123456789"

func randomToken(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = tokenChars[rand.IntN(len(tokenChars))]
	}
	return string(b)
}

func parseProxyLine(line string) string {
	s := strings.TrimSpace(line)
	if s == "" || strings.HasPrefix(s, "#") {
		return ""
	}
	if reScheme.MatchString(s) {
		return s
	}
	schemeFor := func(user string) string {
		if strings.Contains(strings.ToLower(user), "-socks5") {
			return "socks5"
		}
		return "http"
	}
	if at := strings.LastIndex(s, "@"); at >= 0 {
		if _, _, err := net.SplitHostPort(s[at+1:]); err == nil {
			return schemeFor(s[:at]) + "://" + s
		}
	}
	parts := strings.Split(s, ":")
	switch len(parts) {
	case 2:
		return "http://" + s
	case 4:
		host, port, user, pass := parts[0], parts[1], parts[2], parts[3]
		if i := strings.Index(user, "-package-"); i >= 0 {
			user = user[:i]
		}
		if !reTemplate.MatchString(user) {
			user = url.QueryEscape(user)
		}
		if !reTemplate.MatchString(pass) {
			pass = url.QueryEscape(pass)
		}
		return fmt.Sprintf("%s://%s:%s@%s:%s", schemeFor(user), user, pass, host, port)
	}
	return ""
}

func LoadProxyLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	seen := make(map[string]struct{}, 1<<16)
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		u := parseProxyLine(sc.Text())
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out, sc.Err()
}

var dnsCache sync.Map

func lookupIPv4(ctx context.Context, host string) net.IP {
	if ip := net.ParseIP(host); ip != nil {
		return ip.To4()
	}
	if v, ok := dnsCache.Load(host); ok {
		ips := v.([]net.IP)
		return ips[rand.IntN(len(ips))]
	}
	addrs, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil || len(addrs) == 0 {
		return nil
	}
	dnsCache.Store(host, addrs)
	return addrs[rand.IntN(len(addrs))]
}

func socks4DialContext(u *url.URL, d *net.Dialer) func(context.Context, string, string) (net.Conn, error) {
	user := ""
	if u.User != nil {
		user = u.User.Username()
	}
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		host, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			return nil, err
		}
		conn, err := d.DialContext(ctx, "tcp", u.Host)
		if err != nil {
			return nil, err
		}
		if dl, ok := ctx.Deadline(); ok {
			_ = conn.SetDeadline(dl)
		}
		req := []byte{4, 1, byte(port >> 8), byte(port)}
		if ip := lookupIPv4(ctx, host); ip != nil {
			req = append(append(append(req, ip...), user...), 0)
		} else {
			req = append(append(append(req, 0, 0, 0, 1), user...), 0)
			req = append(append(req, host...), 0)
		}
		resp := make([]byte, 8)
		if _, err = conn.Write(req); err == nil {
			_, err = io.ReadFull(conn, resp)
		}
		if err == nil && resp[1] != 0x5a {
			err = errSocks4No
		}
		if err != nil {
			conn.Close()
			return nil, err
		}
		_ = conn.SetDeadline(time.Time{})
		return conn, nil
	}
}

func newTransport(proxyURL string, timeout time.Duration, keepAlive bool) (*http.Transport, error) {
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	t := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       55 * time.Second,
		DisableKeepAlives:     !keepAlive,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			ClientSessionCache: tls.NewLRUClientSessionCache(4),
		},
	}
	if proxyURL == "" {
		return t, nil
	}
	u, err := url.Parse(proxyURL)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		plain := *u
		plain.Scheme = "http"
		t.Proxy = http.ProxyURL(&plain)
	case "socks5", "socks5h":
		t.Proxy = http.ProxyURL(u)
	case "socks4", "socks4a":
		t.DialContext = socks4DialContext(u, dialer)
	default:
		return nil, fmt.Errorf("scheme không hỗ trợ: %s", u.Scheme)
	}
	return t, nil
}

type Proxy struct {
	template string
	rotating bool
	sticky   bool

	mu       sync.Mutex
	current  string
	client   *http.Client
	uses     int
	fails    int
	dead     bool
	isDirect bool
}

func newProxy(raw string) *Proxy {
	p := &Proxy{template: raw, current: raw, isDirect: raw == ""}
	if raw == "" {
		return p
	}
	lower := strings.ToLower(raw)
	hasTemplate := strings.Contains(raw, "{") && reTemplate.MatchString(raw)
	hasSid := strings.Contains(lower, "-sid-")
	p.sticky = hasSid || (strings.Contains(lower, "session-") && reSession.MatchString(raw))
	p.rotating = hasTemplate || ((strings.Contains(lower, "nyanproxy.com") || strings.Contains(lower, "flashproxy.io")) && !hasSid)
	return p
}

func (p *Proxy) acquireClient(timeout time.Duration) (c *http.Client, ephemeral bool, err error) {
	if strings.Contains(p.template, "{") && reTemplate.MatchString(p.template) {
		concrete := reTemplate.ReplaceAllStringFunc(p.template, func(string) string { return randomToken(10) })
		t, err := newTransport(concrete, timeout, false)
		if err != nil {
			return nil, false, err
		}
		return &http.Client{Transport: t}, true, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client == nil {
		t, err := newTransport(p.current, timeout, !p.rotating)
		if err != nil {
			return nil, false, err
		}
		p.client = &http.Client{Transport: t}
	}
	return p.client, false, nil
}

func (p *Proxy) closeConnsLocked() {
	if p.client != nil {
		p.client.CloseIdleConnections()
		p.client = nil
	}
}

func (p *Proxy) rotateSessionLocked() bool {
	if !p.sticky {
		return false
	}
	next := p.current
	if reSid.MatchString(next) {
		next = reSid.ReplaceAllString(next, "-sid-"+randomToken(8))
	} else {
		next = reSession.ReplaceAllString(next, "${1}session-"+randomToken(8))
	}
	if next == p.current {
		return false
	}
	p.current = next
	p.closeConnsLocked()
	return true
}

func redactProxy(raw string) string {
	if raw == "" {
		return "direct"
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	return fmt.Sprintf("%s://%s:***@%s", u.Scheme, u.User.Username(), u.Host)
}

type outcome int

const (
	outOK outcome = iota
	outRateLimit
	outError
	outAuth
	outLocal
)

type PoolHealth struct {
	Total   int `json:"total"`
	Alive   int `json:"alive"`
	Ready   int `json:"ready"`
	Cooling int `json:"cooling"`
}

type Pool struct {
	proxies []*Proxy
	ready   chan *Proxy
	alive   atomic.Int64
	cooling atomic.Int64
	direct  bool

	rbr         int
	minRestMs   atomic.Int64
	maxRestMs   atomic.Int64
	maxRLWait   time.Duration
	maxErrors   int
	gatewayWait time.Duration
	autoRotate  bool
	directDelay int
	directJit   int
}

func newPool(lines []string, cfg *Config) *Pool {
	p := &Pool{
		rbr:         cfg.Proxy.RequestsBeforeRotate,
		maxRLWait:   time.Duration(cfg.Proxy.MaxRateLimitWaitMs) * time.Millisecond,
		maxErrors:   cfg.Proxy.MaxConsecutiveErrors,
		gatewayWait: time.Duration(cfg.Proxy.GatewayDelayMs) * time.Millisecond,
		autoRotate:  cfg.Proxy.AutoRotateSession,
		directDelay: cfg.DelayMs,
		directJit:   cfg.DelayJitterMs,
	}
	p.minRestMs.Store(int64(cfg.Proxy.MinIntervalMs))
	p.maxRestMs.Store(int64(cfg.Proxy.MaxIntervalMs))

	if len(lines) == 0 {
		p.direct = true
		p.proxies = []*Proxy{newProxy("")}
	} else {
		p.proxies = make([]*Proxy, len(lines))
		for i, l := range lines {
			px := newProxy(l)
			if cfg.Proxy.Rotating && !px.isDirect {
				px.rotating = true
			}
			p.proxies[i] = px
		}
		rand.Shuffle(len(p.proxies), func(i, j int) { p.proxies[i], p.proxies[j] = p.proxies[j], p.proxies[i] })
	}

	slots := 1
	if len(p.proxies) == 1 && p.proxies[0].rotating {
		slots = cfg.Concurrency
	}
	p.ready = make(chan *Proxy, len(p.proxies)*slots)
	for _, px := range p.proxies {
		for i := 0; i < slots; i++ {
			p.ready <- px
		}
	}
	p.alive.Store(int64(len(p.proxies)))
	return p
}

func (p *Pool) Count() int { return len(p.proxies) }

func (p *Pool) Acquire(ctx context.Context) (*Proxy, error) {
	for {
		select {
		case px := <-p.ready:
			if !px.isDeadSafe() {
				return px, nil
			}
			continue
		default:
		}
		if p.alive.Load() <= 0 {
			return nil, errAllDead
		}
		select {
		case px := <-p.ready:
			if !px.isDeadSafe() {
				return px, nil
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (px *Proxy) isDeadSafe() bool {
	px.mu.Lock()
	defer px.mu.Unlock()
	return px.dead
}

func (p *Pool) restDelay() time.Duration {
	lo, hi := p.minRestMs.Load(), p.maxRestMs.Load()
	if hi <= lo {
		return time.Duration(lo) * time.Millisecond
	}
	return time.Duration(lo+rand.Int64N(hi-lo+1)) * time.Millisecond
}

func (p *Pool) SetRest(minMs, maxMs int) {
	p.minRestMs.Store(int64(minMs))
	p.maxRestMs.Store(int64(max(minMs, maxMs)))
}

func jittered(baseMs, jitterMs int) time.Duration {
	if baseMs <= 0 {
		return 0
	}
	if jitterMs <= 0 {
		return time.Duration(baseMs) * time.Millisecond
	}
	d := baseMs + rand.IntN(2*jitterMs+1) - jitterMs
	return time.Duration(max(50, d)) * time.Millisecond
}

func (p *Pool) Release(px *Proxy, o outcome, retryAfter time.Duration) {
	if o == outLocal {
		p.returnAfter(px, 200*time.Millisecond)
		return
	}
	if px.rotating {
		if o == outAuth {
			p.kill(px)
			return
		}
		p.returnAfter(px, p.gatewayWait)
		return
	}
	if p.direct {
		if o == outRateLimit {
			p.returnAfter(px, retryAfter)
			return
		}
		p.returnAfter(px, jittered(p.directDelay, p.directJit))
		return
	}

	px.mu.Lock()
	var delay time.Duration
	kill := false
	switch o {
	case outOK:
		px.fails = 0
		px.uses++
		if px.uses >= p.rbr {
			px.uses = 0
			delay = p.restDelay()
		}
	case outRateLimit:
		px.uses = 0
		if p.autoRotate && px.rotateSessionLocked() {
			delay = p.restDelay()
		} else {
			delay = min(max(retryAfter, p.restDelay()), p.maxRLWait)
		}
	case outError:
		px.uses = 0
		px.fails++
		px.closeConnsLocked()
		kill = p.maxErrors > 0 && px.fails >= p.maxErrors
		delay = p.restDelay()
	case outAuth:
		kill = true
	}
	px.mu.Unlock()

	if kill {
		p.kill(px)
		return
	}
	p.returnAfter(px, delay)
}

func (p *Pool) returnAfter(px *Proxy, d time.Duration) {
	if d <= 0 {
		p.ready <- px
		return
	}
	p.cooling.Add(1)
	time.AfterFunc(d, func() {
		p.cooling.Add(-1)
		p.ready <- px
	})
}

func (p *Pool) kill(px *Proxy) {
	px.mu.Lock()
	defer px.mu.Unlock()
	if px.dead {
		return
	}
	px.dead = true
	px.closeConnsLocked()
	p.alive.Add(-1)
}

func (p *Pool) Health() PoolHealth {
	return PoolHealth{
		Total:   len(p.proxies),
		Alive:   int(p.alive.Load()),
		Ready:   len(p.ready),
		Cooling: int(p.cooling.Load()),
	}
}

func (p *Pool) Close() {
	for _, px := range p.proxies {
		px.mu.Lock()
		px.closeConnsLocked()
		px.mu.Unlock()
	}
}
