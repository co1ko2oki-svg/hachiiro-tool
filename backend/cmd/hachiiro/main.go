package main

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"arychi-web/backend/internal/config"
	"arychi-web/backend/internal/database"
	"arychi-web/backend/internal/discord/rest"
	questhandler "arychi-web/backend/internal/handlers/quest"
	streamhandler "arychi-web/backend/internal/handlers/stream"
	"arychi-web/backend/internal/security"
	"arychi-web/backend/internal/services"
	questsvc "arychi-web/backend/internal/services/quest"
	"arychi-web/backend/internal/utils"
)

//go:embed ui.pak
var encryptedUIPak []byte

type uiAssetBundle struct {
	assets map[string][]byte
}

func loadUIAssetBundle() (*uiAssetBundle, error) {
	const seed uint32 = 0x7A91E3C5
	gz := make([]byte, len(encryptedUIPak))
	state := seed
	for i, b := range encryptedUIPak {
		state = state*1664525 + 1013904223
		keyByte := byte((state >> 16) ^ uint32(i*31))
		gz[i] = b ^ keyByte
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	rawJSON, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	var encoded map[string]string
	if err := json.Unmarshal(rawJSON, &encoded); err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(encoded))
	for k, b64 := range encoded {
		decoded, decErr := base64.StdEncoding.DecodeString(b64)
		if decErr != nil {
			return nil, decErr
		}
		out[k] = decoded
	}
	return &uiAssetBundle{assets: out}, nil
}

func (b *uiAssetBundle) Lookup(rawURI string) ([]byte, string, bool) {
	u, err := url.Parse(rawURI)
	if err != nil {
		return nil, "", false
	}
	p := u.Path
	if p == "" || p == "/" {
		p = "/index.html"
	}
	data, ok := b.assets[p]
	if !ok {
		// SPA fallback to index.html for unknown routes without an extension.
		if !strings.Contains(filepath.Base(p), ".") {
			data, ok = b.assets["/index.html"]
			p = "/index.html"
		}
	}
	if !ok {
		return nil, "", false
	}
	return data, mimeTypeForPath(p), true
}

func mimeTypeForPath(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".json":
		return "application/json; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	default:
		return "application/octet-stream"
	}
}

type prefsStore struct {
	mu    sync.Mutex
	dir   string
	path  string
	items map[string]string
}

func newPrefsStore() *prefsStore {
	root := config.ResolveWorkspaceRoot()
	dir := filepath.Join(root, "database")
	_ = os.MkdirAll(dir, 0o700)
	p := &prefsStore{
		dir:   dir,
		path:  filepath.Join(dir, "ui_prefs.vault"),
		items: make(map[string]string),
	}
	p.load()
	return p
}

func (p *prefsStore) load() {
	p.mu.Lock()
	defer p.mu.Unlock()
	raw, err := os.ReadFile(p.path)
	if err != nil || len(raw) == 0 {
		return
	}
	if plain, openErr := security.OpenJSON(p.dir, raw); openErr == nil {
		_ = json.Unmarshal(plain, &p.items)
	}
}

func (p *prefsStore) saveLocked() {
	raw, err := json.Marshal(p.items)
	if err != nil {
		return
	}
	if sealed, sealErr := security.SealJSON(p.dir, raw); sealErr == nil {
		_ = os.WriteFile(p.path, sealed, 0o600)
	}
}

func (p *prefsStore) Set(k, v string) {
	p.mu.Lock()
	p.items[k] = v
	p.saveLocked()
	p.mu.Unlock()
}

func (p *prefsStore) Delete(k string) {
	p.mu.Lock()
	delete(p.items, k)
	p.saveLocked()
	p.mu.Unlock()
}

func (p *prefsStore) Clear() {
	p.mu.Lock()
	p.items = make(map[string]string)
	p.saveLocked()
	p.mu.Unlock()
}

func (p *prefsStore) SnapshotJSON() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	b, _ := json.Marshal(p.items)
	return string(b)
}

func buildBridgeInitScript(initialPrefsJSON string) string {
	return `(() => {
  window.__HACHIIRO_DESKTOP__ = true;

  // Hydrate encrypted preferences into localStorage and sync writes back to DPAPI vault.
  try {
    const saved = ` + initialPrefsJSON + `;
    for (const [k, v] of Object.entries(saved)) {
      if (window.localStorage.getItem(k) === null) {
        window.localStorage.setItem(k, String(v));
      }
    }
    const origSet = Storage.prototype.setItem;
    const origDel = Storage.prototype.removeItem;
    const origClr = Storage.prototype.clear;
    Storage.prototype.setItem = function(k, v) {
      origSet.call(this, k, v);
      if (this === window.localStorage && typeof window.__hachiiroPrefSet === 'function') {
        window.__hachiiroPrefSet(String(k), String(v)).catch(() => {});
      }
    };
    Storage.prototype.removeItem = function(k) {
      origDel.call(this, k);
      if (this === window.localStorage && typeof window.__hachiiroPrefDel === 'function') {
        window.__hachiiroPrefDel(String(k)).catch(() => {});
      }
    };
    Storage.prototype.clear = function() {
      origClr.call(this);
      if (this === window.localStorage && typeof window.__hachiiroPrefClear === 'function') {
        window.__hachiiroPrefClear().catch(() => {});
      }
    };
  } catch {}

  // Lock browser devtools / reload hotkeys for native app feel.
  window.addEventListener('keydown', (e) => {
    if (
      e.key === 'F12' ||
      e.key === 'F5' ||
      ((e.ctrlKey || e.metaKey) && (e.key === 'r' || e.key === 'R' || e.key === 'u' || e.key === 'U')) ||
      ((e.ctrlKey || e.metaKey) && e.shiftKey && (e.key === 'i' || e.key === 'I' || e.key === 'j' || e.key === 'J' || e.key === 'c' || e.key === 'C'))
    ) {
      e.preventDefault();
    }
  });

  // Visible fatal error fallback so the app never silently shows a blank screen.
  const showFatalFallback = (title, detail) => {
    const root = document.getElementById('root');
    if (!root || root.childElementCount > 0) return;
    root.innerHTML = '<div style="min-height:100vh;display:flex;align-items:center;justify-content:center;background:#060709;color:#f3f4f6;font-family:Segoe UI,sans-serif;padding:24px;"><div style="max-width:480px;background:#0d0f13;border:1px solid #1e222b;border-radius:12px;padding:24px;"><h2 style="margin:0 0 8px;font-size:16px;">' + title + '</h2><p style="margin:0;font-size:13px;color:#9ca3af;word-break:break-word;">' + detail + '</p></div></div>';
  };
  window.addEventListener('error', (ev) => {
    if (ev && ev.message) showFatalFallback('Không thể khởi tạo giao diện', ev.message);
  });
  window.addEventListener('unhandledrejection', (ev) => {
    const reason = ev && ev.reason ? (ev.reason.message || String(ev.reason)) : '';
    if (reason) showFatalFallback('Lỗi khởi chạy giao diện', reason);
  });

  // Async in-process RPC bridge (zero localhost ports).
  let nextReqId = 1;
  const pending = new Map();
  window.__hachiiroResolve = (id, payload) => {
    const p = pending.get(id);
    if (!p) return;
    pending.delete(id);
    if (payload && payload.error) {
      p.reject(new Error(payload.error));
    } else {
      p.resolve(payload);
    }
  };

  const origFetch = window.fetch.bind(window);
  window.fetch = async (input, init = {}) => {
    const rawUrl = typeof input === 'string' ? input : (input && input.url ? input.url : '');
    let target = '';
    let path = rawUrl;
    if (rawUrl.includes(':3001')) {
      target = 'quest';
      path = rawUrl.split(':3001')[1] || '/';
    } else if (rawUrl.includes(':3000')) {
      target = 'stream';
      path = rawUrl.split(':3000')[1] || '/';
    } else if (rawUrl.startsWith('/api/')) {
      target = 'quest';
      path = rawUrl;
    } else {
      return origFetch(input, init);
    }

    const method = (init && init.method ? init.method : 'GET').toUpperCase();
    let bodyStr = '';
    if (init && init.body != null) {
      if (typeof init.body === 'string') {
        bodyStr = init.body;
      } else if (typeof FormData !== 'undefined' && init.body instanceof FormData) {
        const files = [];
        for (const [k, val] of init.body.entries()) {
          if (val instanceof File) {
            const buf = await val.arrayBuffer();
            const bytes = new Uint8Array(buf);
            let bin = '';
            for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
            files.push({ field: k, name: val.name, base64: btoa(bin) });
          }
        }
        bodyStr = JSON.stringify({ __hachiiroUploadFiles: files });
      } else {
        bodyStr = String(init.body);
      }
    }

    const reqId = nextReqId++;
    const res = await new Promise((resolve, reject) => {
      pending.set(reqId, { resolve, reject });
      window.__hachiiroRPC(reqId, target, method, path, bodyStr).catch((err) => {
        pending.delete(reqId);
        reject(err);
      });
    });

    return new Response(res.body || '', {
      status: res.status || 200,
      headers: { 'Content-Type': res.contentType || 'application/json' },
    });
  };

  // In-process WebSocket bridge.
  const wsSockets = [];
  window.__hachiiroPushEvent = (channel, payload) => {
    const dataStr = JSON.stringify(payload);
    for (const s of wsSockets) {
      if (s._channel === channel && s.readyState === 1 && typeof s.onmessage === 'function') {
        try { s.onmessage({ data: dataStr }); } catch {}
      }
    }
  };

  const OrigWebSocket = window.WebSocket;
  window.WebSocket = function(url, protocols) {
    if (typeof url === 'string' && (url.includes(':3001/ws') || url.includes(':3000/ws'))) {
      const channel = url.includes(':3000') ? 'stream' : 'quest';
      const sock = {
        url,
        readyState: 1,
        onopen: null,
        onclose: null,
        onerror: null,
        onmessage: null,
        _channel: channel,
        send() {},
        close() {
          this.readyState = 3;
          const idx = wsSockets.indexOf(this);
          if (idx !== -1) wsSockets.splice(idx, 1);
        },
      };
      wsSockets.push(sock);
      setTimeout(() => {
        if (sock.readyState === 1 && typeof sock.onopen === 'function') {
          sock.onopen({ type: 'open' });
        }
        if (channel === 'quest' && typeof window.__hachiiroRequestInit === 'function') {
          window.__hachiiroRequestInit().catch(() => {});
        }
      }, 25);
      return sock;
    }
    return new OrigWebSocket(url, protocols);
  };
})();`
}

type rpcResponse struct {
	Status      int    `json:"status"`
	ContentType string `json:"contentType"`
	Body        string `json:"body"`
	Error       string `json:"error,omitempty"`
}

func main() {
	security.HardenProcess()
	services.CleanupOldUpdateArtifacts()

	for _, dir := range []string{"database", "data", "videos", "audio"} {
		_ = os.MkdirAll(dir, 0o755)
	}
	config.LoadEnv()

	bundle, err := loadUIAssetBundle()
	if err != nil {
		utils.QuestLogs.Error("Failed to decode embedded UI pack: %v", err)
		os.Exit(1)
	}

	subMgr := database.NewSubscriptionManager()
	userMgr := database.NewUserManager()
	rest.LoadTokenHeadersVault("database")
	go rest.UpdateLatestBuildVersion(false)
	questService := questsvc.NewQuestService()
	prefs := newPrefsStore()

	questSrv := questhandler.NewServer(3001, subMgr, userMgr, questService)
	questHandler := questSrv.Handler()

	streamCfg := config.LoadStreamConfig()
	streamSrv := streamhandler.NewServer(streamCfg, subMgr)
	streamHandler := streamSrv.Handler()

	if active := userMgr.GetActiveUser(); active != nil && active.Token != "" {
		go questSrv.EnsureGateway(active.Token)
	}

	localAppData, _ := os.UserConfigDir()
	dataPath := filepath.Join(localAppData, "HachiiroTool", "WebView2")
	_ = os.MkdirAll(dataPath, 0o755)

	host := newDesktopHost("Hachiiro Tool", 1320, 840, 960, 640, dataPath, bundle.Lookup)
	if host == nil {
		utils.QuestLogs.Error("Không thể khởi tạo cửa sổ WebView2 native")
		os.Exit(1)
	}

	var stopOnce sync.Once
	shutdownAll := func() {
		stopOnce.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			_ = questSrv.Shutdown(ctx)
			_ = streamSrv.Shutdown(ctx)
			subMgr.Close()
		})
	}
	questSrv.SetShutdownHandler(func() {
		shutdownAll()
		host.Dispatch(func() { host.Terminate() })
	})
	questSrv.SetWebLoginLauncher(func(sessionID string, onToken func(token string, headers map[string]string), onClosed func()) func() {
		loginDataPath := filepath.Join(localAppData, "HachiiroTool", "WebLogin_"+sessionID)
		return openWebLoginWindow(
			host,
			"Đăng nhập Discord Web — Hachiiro Tool",
			"https://discord.com/login",
			loginDataPath,
			onToken,
			onClosed,
		)
	})

	pushEvent := func(channel string, msgType string, data any) {
		raw, err := json.Marshal(map[string]any{
			"type": msgType,
			"data": data,
		})
		if err != nil {
			return
		}
		host.Dispatch(func() {
			host.Eval("if (window.__hachiiroPushEvent) window.__hachiiroPushEvent(" + quoteJS(channel) + ", " + string(raw) + ");")
		})
	}

	unsubQuestLogs := utils.QuestLogs.Subscribe(func(entry utils.LogEntry) {
		pushEvent("quest", "log", entry)
	})
	defer unsubQuestLogs()

	unsubStreamLogs := utils.StreamLogs.Subscribe(func(entry utils.LogEntry) {
		pushEvent("stream", "log", entry)
	})
	defer unsubStreamLogs()

	unsubQuestJobs := questService.Subscribe(func(evType string, job questsvc.QuestJob) {
		mapped := "job_progress"
		switch job.Status {
		case "enrolling":
			mapped = "job_started"
		case "completed":
			mapped = "job_completed"
		case "error":
			mapped = "job_error"
		}
		pushEvent("quest", mapped, job)
	})
	defer unsubQuestJobs()

	questSrv.SetPushHook(func(msgType string, data any) {
		if msgType == "telemetry:pulse" {
			pushEvent("quest", msgType, data)
		}
	})

	_ = host.Bind("__hachiiroPrefSet", func(k, v string) error {
		prefs.Set(k, v)
		return nil
	})
	_ = host.Bind("__hachiiroPrefDel", func(k string) error {
		prefs.Delete(k)
		return nil
	})
	_ = host.Bind("__hachiiroPrefClear", func() error {
		prefs.Clear()
		return nil
	})
	_ = host.Bind("__hachiiroQuit", func() error {
		shutdownAll()
		host.Dispatch(func() { host.Terminate() })
		return nil
	})
	_ = host.Bind("__hachiiroRequestInit", func() error {
		go func() {
			utils.QuestLogs.Info("[Desktop] Giao diện native đã kết nối IPC.")
			pushEvent("quest", "init", map[string]any{
				"logs": utils.QuestLogs.GetLogs(100),
			})
			pushEvent("stream", "status", streamSrv.GetFullStatus())
		}()
		return nil
	})

	_ = host.Bind("__hachiiroRPC", func(reqID int, target, method, pathWithQuery, body string) error {
		go func() {
			var h http.Handler = questHandler
			if target == "stream" {
				h = streamHandler
			}
			var req *http.Request
			if strings.Contains(body, `"__hachiiroUploadFiles"`) {
				var up struct {
					Files []struct {
						Field  string `json:"field"`
						Name   string `json:"name"`
						Base64 string `json:"base64"`
					} `json:"__hachiiroUploadFiles"`
				}
				if json.Unmarshal([]byte(body), &up) == nil && len(up.Files) > 0 {
					var buf bytes.Buffer
					mw := multipart.NewWriter(&buf)
					for _, f := range up.Files {
						rawFile, err := base64.StdEncoding.DecodeString(f.Base64)
						if err != nil {
							continue
						}
						fw, err := mw.CreateFormFile(f.Field, f.Name)
						if err != nil {
							continue
						}
						_, _ = fw.Write(rawFile)
					}
					_ = mw.Close()
					req = httptest.NewRequest(method, pathWithQuery, &buf)
					req.Header.Set("Content-Type", mw.FormDataContentType())
				}
			}
			if req == nil {
				req = httptest.NewRequest(method, pathWithQuery, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			ct := rec.Header().Get("Content-Type")
			if ct == "" {
				ct = "application/json"
			}
			respBytes, _ := json.Marshal(rpcResponse{
				Status:      rec.Code,
				ContentType: ct,
				Body:        rec.Body.String(),
			})
			idBytes, _ := json.Marshal(reqID)
			host.Dispatch(func() {
				host.Eval("if (window.__hachiiroResolve) window.__hachiiroResolve(" + string(idBytes) + ", " + string(respBytes) + ");")
			})
		}()
		return nil
	})

	host.Init(buildBridgeInitScript(prefs.SnapshotJSON()))
	host.Navigate(appVirtualOrigin + "/")

	host.Run()
	host.Destroy()
	shutdownAll()
}

func quoteJS(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
