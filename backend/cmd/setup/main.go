//go:build windows

package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"arychi-web/backend/internal/security"
	"arychi-web/backend/internal/setupack"
	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed setup_payload.pak
var setupPayload []byte

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	shell32              = windows.NewLazySystemDLL("shell32.dll")
	dwmapi               = windows.NewLazySystemDLL("dwmapi.dll")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procShowWindow       = user32.NewProc("ShowWindow")
	procUpdateWindow     = user32.NewProc("UpdateWindow")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procTranslateMsg     = user32.NewProc("TranslateMessage")
	procDispatchMsgW     = user32.NewProc("DispatchMessageW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procPostMessageW     = user32.NewProc("PostMessageW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procLoadCursorW      = user32.NewProc("LoadCursorW")
	procMessageBoxW      = user32.NewProc("MessageBoxW")
	procDwmSetWindowAttr = dwmapi.NewProc("DwmSetWindowAttr")
)

const (
	wsOverlappedWindow = 0x00CF0000 &^ 0x00010000 &^ 0x00040000 // non-resizable fixed installer window
	swShow             = 5
	wmDestroy          = 0x0002
	wmSize             = 0x0005
	wmClose            = 0x0010
	wmQuit             = 0x0012
	wmApp              = 0x8000
	smCxScreen         = 0
	smCyScreen         = 1
	dwmwaDarkMode      = 20
	idcArrow           = 32512
)

type wndClassExW struct {
	Size, Style         uint32
	WndProc             uintptr
	ClsExtra, WndExtra  int32
	Instance, Icon, Cur uintptr
	Background          uintptr
	MenuName, ClassName *uint16
	IconSm              uintptr
}

type winMsg struct {
	Hwnd, Message    uintptr
	WParam, LParam   uintptr
	Time             uint32
	PtX, PtY         int32
}

type setupHost struct {
	hwnd     uintptr
	chromium *edge.Chromium
	mu       sync.Mutex
	q        []func()
	bindings map[string]any
}

var activeSetupHost *setupHost

func setupWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmSize:
		if activeSetupHost != nil && activeSetupHost.chromium != nil {
			activeSetupHost.chromium.Resize()
		}
		return 0
	case wmClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func (h *setupHost) dispatch(fn func()) {
	h.mu.Lock()
	h.q = append(h.q, fn)
	h.mu.Unlock()
	_, _, _ = procPostMessageW.Call(h.hwnd, wmApp, 0, 0)
}

func (h *setupHost) bind(name string, fn any) {
	h.mu.Lock()
	h.bindings[name] = fn
	h.mu.Unlock()
	nj, _ := json.Marshal(name)
	h.chromium.Init(`(function(){var n=` + string(nj) + `;window._sr=window._sr||{s:1};window[n]=function(){var id=window._sr.s++;return new Promise(function(res,rej){window._sr[id]={res:res,rej:rej};window.external.invoke(JSON.stringify({id:id,m:n,p:Array.prototype.slice.call(arguments)}));});};})();`)
}

func (h *setupHost) onMessage(raw string) {
	var msg struct {
		ID int               `json:"id"`
		M  string            `json:"m"`
		P  []json.RawMessage `json:"p"`
	}
	if json.Unmarshal([]byte(raw), &msg) != nil {
		return
	}
	h.mu.Lock()
	fn, ok := h.bindings[msg.M]
	h.mu.Unlock()
	if !ok {
		return
	}
	go func() {
		fv := reflect.ValueOf(fn)
		ft := fv.Type()
		args := make([]reflect.Value, ft.NumIn())
		for i := 0; i < ft.NumIn(); i++ {
			val := reflect.New(ft.In(i))
			if i < len(msg.P) {
				_ = json.Unmarshal(msg.P[i], val.Interface())
			}
			args[i] = val.Elem()
		}
		outs := fv.Call(args)
		var resVal any
		var errStr string
		for _, o := range outs {
			if o.Type().Implements(reflect.TypeOf((*error)(nil)).Elem()) {
				if !o.IsNil() {
					errStr = o.Interface().(error).Error()
				}
			} else {
				resVal = o.Interface()
			}
		}
		h.dispatch(func() {
			if errStr != "" {
				eb, _ := json.Marshal(errStr)
				h.chromium.Eval(fmt.Sprintf("if(window._sr[%d]){window._sr[%d].rej(%s);delete window._sr[%d];}", msg.ID, msg.ID, string(eb), msg.ID))
			} else {
				rb, _ := json.Marshal(resVal)
				h.chromium.Eval(fmt.Sprintf("if(window._sr[%d]){window._sr[%d].res(%s);delete window._sr[%d];}", msg.ID, msg.ID, string(rb), msg.ID))
			}
		})
	}()
}

func defaultInstallDir() string {
	localApp, _ := os.UserCacheDir()
	if localApp == "" {
		localApp = os.Getenv("LOCALAPPDATA")
	}
	if localApp == "" {
		localApp = `C:\ProgramData`
	}
	return filepath.Join(localApp, "HachiiroToolApp")
}

func createShortcut(lnkPath, targetExe, workDir string) {
	ps := fmt.Sprintf(`$s=(New-Object -ComObject WScript.Shell).CreateShortcut('%s');$s.TargetPath='%s';$s.WorkingDirectory='%s';$s.Save()`,
		strings.ReplaceAll(lnkPath, "'", "''"),
		strings.ReplaceAll(targetExe, "'", "''"),
		strings.ReplaceAll(workDir, "'", "''"),
	)
	cmd := exec.Command("powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()
}

func writeUninstallEntry(installDir, exePath string) {
	uninstCmd := filepath.Join(installDir, "Uninstall.cmd")
	script := fmt.Sprintf("@echo off\r\ntaskkill /F /IM HachiiroTool.exe >nul 2>&1\r\ndel /Q \"%%USERPROFILE%%\\Desktop\\Hachiiro Tool.lnk\" >nul 2>&1\r\ndel /Q \"%%APPDATA%%\\Microsoft\\Windows\\Start Menu\\Programs\\Hachiiro Tool.lnk\" >nul 2>&1\r\nreg delete \"HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\HachiiroTool\" /f >nul 2>&1\r\ncd /d \"%%TEMP%%\"\r\nrmdir /S /Q \"%s\"\r\n", installDir)
	_ = os.WriteFile(uninstCmd, []byte(script), 0o755)

	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall\HachiiroTool`, registry.SET_VALUE)
	if err == nil {
		defer k.Close()
		_ = k.SetStringValue("DisplayName", "Hachiiro Tool")
		_ = k.SetStringValue("DisplayVersion", "2.0.0")
		_ = k.SetStringValue("Publisher", "Hachiiro")
		_ = k.SetStringValue("DisplayIcon", exePath)
		_ = k.SetStringValue("InstallLocation", installDir)
		_ = k.SetStringValue("UninstallString", `cmd.exe /c "`+uninstCmd+`"`)
		_ = k.SetDWordValue("NoModify", 1)
		_ = k.SetDWordValue("NoRepair", 1)
	}
}

func runInstall(installDir string, desktopLnk, startMenuLnk, launchAfter bool, onProgress func(int, string)) (string, error) {
	if strings.TrimSpace(installDir) == "" {
		installDir = defaultInstallDir()
	}
	installDir = filepath.Clean(installDir)

	if onProgress != nil {
		onProgress(15, "Đang giải mã & kiểm tra toàn vẹn SHA-256 / AES-256-GCM...")
	}
	key, expectedHash := unlockSetupMaterial()
	entries, err := setupack.OpenBundle(key, setupPayload, expectedHash)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return "", fmt.Errorf("không thể tạo thư mục cài đặt: %w", err)
	}
	for _, sub := range []string{"data", "database", "videos", "audio"} {
		_ = os.MkdirAll(filepath.Join(installDir, sub), 0o755)
	}

	total := len(entries)
	var exePath string
	for idx, entry := range entries {
		pct := 25 + ((idx+1)*55)/max(1, total)
		if onProgress != nil {
			onProgress(pct, fmt.Sprintf("Đang giải nén %s...", entry.RelPath))
		}
		targetPath := filepath.Join(installDir, filepath.FromSlash(entry.RelPath))
		_ = os.MkdirAll(filepath.Dir(targetPath), 0o755)
		if err := os.WriteFile(targetPath, entry.Data, os.FileMode(entry.Mode)); err != nil {
			return "", fmt.Errorf("ghi file %s thất bại: %w", entry.RelPath, err)
		}
		if strings.EqualFold(entry.RelPath, "HachiiroTool.exe") {
			exePath = targetPath
		}
	}

	if onProgress != nil {
		onProgress(88, "Đang tạo Shortcut & đăng ký ứng dụng Windows...")
	}
	if exePath != "" {
		writeUninstallEntry(installDir, exePath)
		if desktopLnk {
			if home, err := os.UserHomeDir(); err == nil {
				createShortcut(filepath.Join(home, "Desktop", "Hachiiro Tool.lnk"), exePath, installDir)
			}
		}
		if startMenuLnk {
			appData := os.Getenv("APPDATA")
			if appData != "" {
				createShortcut(filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Hachiiro Tool.lnk"), exePath, installDir)
			}
		}
	}

	if onProgress != nil {
		onProgress(100, "Cài đặt hoàn tất!")
	}
	if launchAfter && exePath != "" {
		cmd := exec.Command(exePath)
		cmd.Dir = installDir
		_ = cmd.Start()
	}
	return exePath, nil
}

const setupHTML = `<!doctype html>
<html lang="vi">
<head>
<meta charset="utf-8" />
<style>
*{box-sizing:border-box;font-family:'Segoe UI',system-ui,sans-serif;margin:0;padding:0;user-select:none}
body{background:#06080b;color:#eef2f7;height:100vh;display:flex;flex-direction:column;justify-content:space-between;padding:24px;background-image:linear-gradient(to right,rgba(34,211,238,.03) 1px,transparent 1px),linear-gradient(to bottom,rgba(16,185,129,.03) 1px,transparent 1px);background-size:28px 28px}
.card{background:#0b0f15;border:1px solid #1b2434;border-radius:10px;padding:18px}
.mono{font-family:'Consolas',monospace}
.badge{display:inline-flex;align-items:center;gap:6px;font-size:11px;padding:3px 9px;border-radius:6px;background:rgba(16,185,129,.12);border:1px solid rgba(16,185,129,.35);color:#34d399}
.title{font-size:20px;font-weight:700;margin-top:10px}
.sub{font-size:12.5px;color:#94a3b8;margin-top:4px;line-height:1.45}
.label{font-size:11.5px;font-weight:600;color:#cbd5e1;margin-bottom:6px;display:block}
.row{display:flex;gap:8px}
input[type=text]{flex:1;height:36px;background:#070a0f;border:1px solid #1e2839;border-radius:7px;padding:0 11px;color:#eef2f7;font-size:12px;font-family:'Consolas',monospace;outline:none}
input[type=text]:focus{border-color:#10b981}
.btn{height:36px;padding:0 14px;border-radius:7px;border:1px solid #263449;background:#111722;color:#e2e8f0;font-size:12px;font-weight:600;cursor:pointer;transition:.12s}
.btn:hover{border-color:#10b981;color:#fff}
.btn-go{width:100%;height:40px;background:#10b981;border:1px solid #34d399;color:#03130d;font-size:13px;font-weight:700;border-radius:8px;cursor:pointer}
.btn-go:hover:not(:disabled){background:#34d399}
.btn-go:disabled{opacity:.5;cursor:not-allowed}
.checks{display:grid;gap:8px;margin-top:14px;font-size:12.5px;color:#cbd5e1}
.checks label{display:flex;align-items:center;gap:8px;cursor:pointer}
.checks input{accent-color:#10b981;width:15px;height:15px}
.bar-bg{height:8px;background:#131a26;border-radius:99px;overflow:hidden;margin-top:10px}
.bar{height:100%;width:0%;background:linear-gradient(90deg,#10b981,#22d3ee);transition:width .2s ease}
.status{font-size:11.5px;color:#94a3b8;margin-top:6px;min-height:16px}
.err{color:#fda4af}
</style>
</head>
<body>
<div class="card">
  <span class="badge mono">&gt;_ AES-256-GCM SEALED INSTALLER</span>
  <div class="title">Cài đặt Hachiiro Tool</div>
  <div class="sub">Trình cài đặt độc lập được mã hóa toàn phần. Bao gồm bộ công cụ Discord Automation, Quests, Playtime (1.000+ game), Sniper &amp; Voice.</div>
</div>

<div class="card">
  <label class="label">Thư mục cài đặt</label>
  <div class="row">
    <input id="dir" type="text" />
    <button class="btn" id="browse" type="button">Chọn thư mục</button>
  </div>
  <div class="checks">
    <label><input type="checkbox" id="desk" checked /> Tạo shortcut ngoài Desktop</label>
    <label><input type="checkbox" id="menu" checked /> Tạo shortcut trong Start Menu</label>
    <label><input type="checkbox" id="launch" checked /> Mở Hachiiro Tool ngay sau khi cài</label>
  </div>
  <div class="bar-bg"><div class="bar" id="bar"></div></div>
  <div class="status mono" id="st">Sẵn sàng giải mã &amp; cài đặt.</div>
</div>

<button class="btn-go" id="go" type="button">Cài đặt ngay</button>

<script>
window.__setProgress = function(pct, msg, isErr) {
  document.getElementById('bar').style.width = pct + '%';
  var el = document.getElementById('st');
  el.textContent = msg;
  el.className = 'status mono' + (isErr ? ' err' : '');
};
(async function(){
  try {
    var d = await window.__setupDefaultDir();
    document.getElementById('dir').value = d;
  } catch(e){}
  document.getElementById('browse').onclick = async function(){
    var picked = await window.__setupBrowseFolder(document.getElementById('dir').value);
    if (picked) document.getElementById('dir').value = picked;
  };
  document.getElementById('go').onclick = async function(){
    var btn = document.getElementById('go');
    btn.disabled = true;
    try {
      await window.__setupStartInstall(
        document.getElementById('dir').value,
        document.getElementById('desk').checked,
        document.getElementById('menu').checked,
        document.getElementById('launch').checked
      );
    } catch(e) {
      btn.disabled = false;
      window.__setProgress(0, 'Lỗi: ' + e, true);
    }
  };
})();
</script>
</body>
</html>`

func main() {
	runtime.LockOSThread()
	security.HardenProcess()

	silent := flag.Bool("silent", false, "Install silently")
	silentWin := flag.Bool("S", false, "Install silently")
	targetFlag := flag.String("dir", defaultInstallDir(), "Target install directory")
	noLaunch := flag.Bool("no-launch", false, "Do not launch after silent install")
	flag.Parse()

	if *silent || *silentWin {
		if _, err := runInstall(*targetFlag, false, false, !*noLaunch, nil); err != nil {
			os.Exit(1)
		}
		return
	}

	var hInst windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &hInst)
	className, _ := windows.UTF16PtrFromString("HachiiroSetupWindow")
	cur, _, _ := procLoadCursorW.Call(0, idcArrow)
	wc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		WndProc:   syscall.NewCallback(setupWndProc),
		Instance:  uintptr(hInst),
		Cur:       cur,
		ClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	w, h := 540, 440
	sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
	px := max(20, (int(sw)-w)/2)
	py := max(20, (int(sh)-h)/2)

	winTitle, _ := windows.UTF16PtrFromString("Hachiiro Tool — Setup")
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(winTitle)),
		wsOverlappedWindow, uintptr(px), uintptr(py), uintptr(w), uintptr(h), 0, 0, uintptr(hInst), 0)
	if hwnd == 0 {
		os.Exit(1)
	}

	dark := int32(1)
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmwaDarkMode, uintptr(unsafe.Pointer(&dark)), unsafe.Sizeof(dark))
	_, _, _ = procShowWindow.Call(hwnd, swShow)
	_, _, _ = procUpdateWindow.Call(hwnd)

	tempWV, _ := os.MkdirTemp("", "hachiiro-setup-wv-*")
	defer os.RemoveAll(tempWV)

	cr := edge.NewChromium()
	cr.DataPath = tempWV

	host := &setupHost{hwnd: hwnd, chromium: cr, bindings: make(map[string]any)}
	activeSetupHost = host
	cr.MessageCallback = host.onMessage

	if !cr.Embed(hwnd) {
		// Headless fallback if WebView2 runtime is unavailable on this host.
		exePath, err := runInstall(defaultInstallDir(), true, true, true, nil)
		msg := "Đã cài đặt Hachiiro Tool thành công vào:\n" + filepath.Dir(exePath)
		if err != nil {
			msg = "Cài đặt thất bại: " + err.Error()
		}
		mt, _ := windows.UTF16PtrFromString("Hachiiro Setup")
		mb, _ := windows.UTF16PtrFromString(msg)
		_, _, _ = procMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(mb)), uintptr(unsafe.Pointer(mt)), 0)
		return
	}
	cr.Resize()
	if s, err := cr.GetSettings(); err == nil && s != nil {
		_ = s.PutAreDefaultContextMenusEnabled(false)
		_ = s.PutAreDevToolsEnabled(false)
		_ = s.PutIsStatusBarEnabled(false)
	}

	host.bind("__setupDefaultDir", func() string { return defaultInstallDir() })
	host.bind("__setupBrowseFolder", func(cur string) string {
		ps := `Add-Type -AssemblyName System.Windows.Forms;$d=New-Object System.Windows.Forms.FolderBrowserDialog;$d.SelectedPath='` +
			strings.ReplaceAll(cur, "'", "''") + `';if($d.ShowDialog() -eq 'OK'){Write-Output $d.SelectedPath}`
		cmd := exec.Command("powershell", "-NoProfile", "-STA", "-WindowStyle", "Hidden", "-Command", ps)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	})
	host.bind("__setupStartInstall", func(dir string, desk, menu, launch bool) (string, error) {
		exe, err := runInstall(dir, desk, menu, launch, func(pct int, msg string) {
			mj, _ := json.Marshal(msg)
			host.dispatch(func() {
				cr.Eval(fmt.Sprintf("if(window.__setProgress)window.__setProgress(%d,%s,false);", pct, string(mj)))
			})
		})
		if err != nil {
			return "", err
		}
		host.dispatch(func() {
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		})
		return exe, nil
	})
	cr.NavigateToString(setupHTML)

	var msg winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if r == 0 || int32(r) == -1 {
			break
		}
		if msg.Message == wmApp {
			host.mu.Lock()
			q := append([]func(){}, host.q...)
			host.q = nil
			host.mu.Unlock()
			for _, fn := range q {
				fn()
			}
			continue
		}
		if msg.Message == wmQuit {
			break
		}
		_, _, _ = procTranslateMsg.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMsgW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}
