package username_sniper

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"arychi-web/backend/internal/config"
	"arychi-web/backend/internal/utils"
)

type ManagerSnapshot struct {
	Running       bool                `json:"running"`
	ProxyChecking bool                `json:"proxyChecking"`
	Config        Config              `json:"config"`
	Modes         []UsernameSet       `json:"modes"`
	ProxyCount    int                 `json:"proxyCount"`
	Stats         Snapshot            `json:"stats"`
	ProxyCheck    *ProxyCheckSnapshot `json:"proxyCheck,omitempty"`
	LastError     string              `json:"lastError,omitempty"`
}

type StartOptions struct {
	Mode        string `json:"mode"`
	Generation  string `json:"generation"`
	Concurrency int    `json:"concurrency"`
	DelayMs     int    `json:"delayMs"`
	TimeoutMs   int    `json:"timeoutMs"`
	MaxRetries  int    `json:"maxRetries"`
	SkipChecked *bool  `json:"skipChecked,omitempty"`
	Rotating    *bool  `json:"rotating,omitempty"`
	WebhookURL  string `json:"webhookUrl"`
	CustomNames string `json:"customNames,omitempty"`
	ProxiesText string `json:"proxiesText,omitempty"`
}

type Manager struct {
	mu            sync.RWMutex
	root          string
	cfg           Config
	running       bool
	proxyChecking bool
	engine        *Engine
	lastSnap      Snapshot
	checker       *ProxyChecker
	cancelRun     context.CancelFunc
	cancelCheck   context.CancelFunc
	lastError     string
}

var GlobalUsernameSniper = NewManager()

func NewManager() *Manager {
	root := filepath.Join(config.ResolveWorkspaceRoot(), "data", "username_sniper")
	_ = os.MkdirAll(root, 0o755)
	cfg, _ := LoadConfig(filepath.Join(root, "config.json"))
	cfg.Normalize()
	return &Manager{
		root: root,
		cfg:  cfg,
	}
}

func (m *Manager) Status() ManagerSnapshot {
	m.mu.RLock()
	cfg := m.cfg
	eng := m.engine
	chk := m.checker
	running := m.running
	checking := m.proxyChecking
	lastErr := m.lastError
	snap := m.lastSnap
	m.mu.RUnlock()

	if running && eng != nil {
		select {
		case <-eng.started:
			snap = eng.Snapshot()
		default:
		}
	}

	var chkSnap *ProxyCheckSnapshot
	if chk != nil {
		cs := chk.Snapshot()
		chkSnap = &cs
	}

	proxyLines, _ := LoadProxyLines(cfg.ResolveProxyFile(m.root))

	return ManagerSnapshot{
		Running:       running,
		ProxyChecking: checking,
		Config:        cfg,
		Modes:         UsernameSets,
		ProxyCount:    len(proxyLines),
		Stats:         snap,
		ProxyCheck:    chkSnap,
		LastError:     lastErr,
	}
}

func (m *Manager) Start(opts StartOptions) (ManagerSnapshot, error) {
	m.Stop()

	m.mu.Lock()
	cfg := m.cfg
	if opts.Mode != "" {
		cfg.Mode = strings.ToLower(strings.TrimSpace(opts.Mode))
	}
	if opts.Generation != "" {
		cfg.Generation = strings.ToLower(strings.TrimSpace(opts.Generation))
	}
	if opts.Concurrency > 0 {
		cfg.Concurrency = opts.Concurrency
	}
	if opts.DelayMs >= 0 {
		cfg.DelayMs = opts.DelayMs
	}
	if opts.TimeoutMs > 0 {
		cfg.TimeoutMs = opts.TimeoutMs
	}
	if opts.MaxRetries >= 0 {
		cfg.MaxRetries = opts.MaxRetries
	}
	if opts.SkipChecked != nil {
		cfg.SkipChecked = *opts.SkipChecked
	}
	if opts.Rotating != nil {
		cfg.Proxy.Rotating = *opts.Rotating
	}
	cfg.WebhookURL = strings.TrimSpace(opts.WebhookURL)
	cfg.Normalize()
	m.cfg = cfg

	_ = os.MkdirAll(m.root, 0o755)
	_ = SaveConfig(filepath.Join(m.root, "config.json"), cfg)

	if strings.TrimSpace(opts.CustomNames) != "" {
		_ = os.WriteFile(filepath.Join(m.root, "usernames.txt"), []byte(opts.CustomNames+"\n"), 0o644)
	}
	if strings.TrimSpace(opts.ProxiesText) != "" {
		_ = os.WriteFile(filepath.Join(m.root, "proxies.txt"), []byte(opts.ProxiesText+"\n"), 0o644)
		// Force using fresh inline proxies if user supplied them directly.
		_ = os.Remove(filepath.Join(m.root, cfg.ProxyCheck.OutputFile))
	}

	eng := NewEngine(&cfg, m.root)
	ctx, cancel := context.WithCancel(context.Background())
	m.engine = eng
	m.cancelRun = cancel
	m.running = true
	m.lastError = ""
	m.mu.Unlock()

	go func() {
		finalSnap, err := eng.Run(ctx)
		m.mu.Lock()
		m.running = false
		m.cancelRun = nil
		if err != nil {
			m.lastError = err.Error()
			utils.QuestLogs.Error("[Username Sniper] Lỗi: %v", err)
		} else {
			m.lastSnap = finalSnap
			utils.QuestLogs.Success("[Username Sniper] Hoàn tất: %d checked, %d available.", finalSnap.Checked, finalSnap.Available)
		}
		m.mu.Unlock()
	}()

	utils.QuestLogs.Info("[Username Sniper] Đã khởi động mode=%s (%d luồng).", strings.ToUpper(cfg.Mode), cfg.Concurrency)
	return m.Status(), nil
}

func (m *Manager) Stop() ManagerSnapshot {
	m.mu.Lock()
	cancel := m.cancelRun
	eng := m.engine
	m.mu.Unlock()
	if eng != nil {
		eng.Stop()
	}
	if cancel != nil {
		cancel()
	}
	return m.Status()
}

func (m *Manager) TogglePause() ManagerSnapshot {
	m.mu.RLock()
	eng := m.engine
	running := m.running
	m.mu.RUnlock()
	if running && eng != nil {
		eng.TogglePause()
	}
	return m.Status()
}

func (m *Manager) StartProxyCheck(proxiesText string) ManagerSnapshot {
	m.StopProxyCheck()

	m.mu.Lock()
	cfg := m.cfg
	if strings.TrimSpace(proxiesText) != "" {
		_ = os.WriteFile(filepath.Join(m.root, "proxies.txt"), []byte(proxiesText+"\n"), 0o644)
	}
	inPath := filepath.Join(m.root, "proxies.txt")
	outPath := filepath.Join(m.root, cfg.ProxyCheck.OutputFile)
	chk := NewProxyChecker(&cfg, inPath, outPath)
	ctx, cancel := context.WithCancel(context.Background())
	m.checker = chk
	m.cancelCheck = cancel
	m.proxyChecking = true
	m.lastError = ""
	m.mu.Unlock()

	go func() {
		err := chk.Run(ctx)
		m.mu.Lock()
		m.proxyChecking = false
		m.cancelCheck = nil
		if err != nil {
			m.lastError = err.Error()
		}
		m.mu.Unlock()
	}()

	return m.Status()
}

func (m *Manager) StopProxyCheck() {
	m.mu.Lock()
	c := m.cancelCheck
	m.cancelCheck = nil
	m.mu.Unlock()
	if c != nil {
		c()
	}
}
