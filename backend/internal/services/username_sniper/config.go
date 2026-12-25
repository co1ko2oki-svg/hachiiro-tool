package username_sniper

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

var defaultEndpoints = []string{
	"https://discord.com/api/v10/unique-username/username-attempt-unauthed",
	"https://discord.com/api/v9/unique-username/username-attempt-unauthed",
}

type Semi3LConfig struct {
	Letters  string   `json:"letters"`
	Patterns []string `json:"patterns"`
}

type ProxyConfig struct {
	File                 string `json:"file"`
	Rotating             bool   `json:"rotating"`
	RequestsBeforeRotate int    `json:"requestsBeforeRotate"`
	MinIntervalMs        int    `json:"minIntervalMs"`
	MaxIntervalMs        int    `json:"maxIntervalMs"`
	MaxRateLimitWaitMs   int    `json:"maxRateLimitWaitMs"`
	MaxConsecutiveErrors int    `json:"maxConsecutiveErrors"`
	GatewayDelayMs       int    `json:"gatewayDelayMs"`
	AutoRotateSession    bool   `json:"autoRotateSession"`
}

type ProxyCheckConfig struct {
	Concurrency     int    `json:"concurrency"`
	TimeoutMs       int    `json:"timeoutMs"`
	KeepRateLimited bool   `json:"keepRateLimited"`
	OutputFile      string `json:"outputFile"`
}

type Config struct {
	Endpoints     []string         `json:"endpoints"`
	Mode          string           `json:"mode"`
	Generation    string           `json:"generation"`
	Charset       string           `json:"charset"`
	Semi3L        Semi3LConfig     `json:"semi3l"`
	Concurrency   int              `json:"concurrency"`
	DelayMs       int              `json:"delayMs"`
	DelayJitterMs int              `json:"delayJitterMs"`
	TimeoutMs     int              `json:"timeoutMs"`
	MaxRetries    int              `json:"maxRetries"`
	SkipChecked   bool             `json:"skipChecked"`
	Proxy         ProxyConfig      `json:"proxy"`
	ProxyCheck    ProxyCheckConfig `json:"proxyCheck"`
	WebhookURL    string           `json:"webhookUrl"`

	MaxNames int `json:"maxNames,omitempty"`
}

func DefaultConfig() Config {
	return Config{
		Endpoints:  append([]string(nil), defaultEndpoints...),
		Mode:       "4l",
		Generation: "random",
		Charset:    letters,
		Semi3L: Semi3LConfig{
			Letters:  letters,
			Patterns: []string{"L_LL", "LL_L", "_LLL", "LLL_", "L.LL", "LL.L"},
		},
		Concurrency:   250,
		DelayMs:       1500,
		DelayJitterMs: 500,
		TimeoutMs:     6000,
		MaxRetries:    5,
		SkipChecked:   true,
		Proxy: ProxyConfig{
			File:                 "auto",
			RequestsBeforeRotate: 2,
			MinIntervalMs:        1000,
			MaxIntervalMs:        2000,
			MaxRateLimitWaitMs:   30000,
			MaxConsecutiveErrors: 3,
			GatewayDelayMs:       0,
			AutoRotateSession:    true,
		},
		ProxyCheck: ProxyCheckConfig{
			Concurrency:     500,
			TimeoutMs:       6000,
			KeepRateLimited: true,
			OutputFile:      "proxies_live.txt",
		},
	}
}

func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("config.json lỗi: %w", err)
	}
	cfg.Normalize()
	return cfg, nil
}

func (c *Config) Normalize() {
	d := DefaultConfig()
	if len(c.Endpoints) == 0 {
		c.Endpoints = d.Endpoints
	}
	if c.Mode == "" {
		c.Mode = d.Mode
	}
	if c.Generation == "" {
		c.Generation = d.Generation
	}
	if c.Charset == "" {
		c.Charset = letters
	}
	if c.Semi3L.Letters == "" {
		c.Semi3L.Letters = letters
	}
	if len(c.Semi3L.Patterns) == 0 {
		c.Semi3L.Patterns = d.Semi3L.Patterns
	}
	c.Concurrency = clampInt(c.Concurrency, 1, 20000)
	c.TimeoutMs = clampInt(c.TimeoutMs, 1000, 60000)
	c.MaxRetries = clampInt(c.MaxRetries, 0, 50)
	c.Proxy.RequestsBeforeRotate = clampInt(c.Proxy.RequestsBeforeRotate, 1, 1000)
	c.Proxy.MinIntervalMs = clampInt(c.Proxy.MinIntervalMs, 0, 60000)
	c.Proxy.MaxIntervalMs = clampInt(c.Proxy.MaxIntervalMs, c.Proxy.MinIntervalMs, 120000)
	if c.Proxy.MaxRateLimitWaitMs <= 0 {
		c.Proxy.MaxRateLimitWaitMs = d.Proxy.MaxRateLimitWaitMs
	}
	if c.Proxy.File == "" {
		c.Proxy.File = "auto"
	}
	c.ProxyCheck.Concurrency = clampInt(c.ProxyCheck.Concurrency, 1, 20000)
	c.ProxyCheck.TimeoutMs = clampInt(c.ProxyCheck.TimeoutMs, 1000, 60000)
	if c.ProxyCheck.OutputFile == "" {
		c.ProxyCheck.OutputFile = d.ProxyCheck.OutputFile
	}
}

func SaveConfig(path string, cfg Config) error {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

func (c *Config) ResolveProxyFile(root string) string {
	if c.Proxy.File != "auto" && c.Proxy.File != "" {
		if filepath.IsAbs(c.Proxy.File) {
			return c.Proxy.File
		}
		return filepath.Join(root, c.Proxy.File)
	}
	live := filepath.Join(root, c.ProxyCheck.OutputFile)
	if st, err := os.Stat(live); err == nil && st.Size() > 0 {
		return live
	}
	return filepath.Join(root, "proxies.txt")
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
