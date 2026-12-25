//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

const (
	appVirtualOrigin = "https://hachiiro.app"

	wmDestroy       = 0x0002
	wmSize          = 0x0005
	wmActivate      = 0x0006
	wmClose         = 0x0010
	wmGetMinMaxInfo = 0x0024
	wmApp           = 0x8000
	wmQuit          = 0x0012
	wmNCLButtonDown = 0x00A1

	wsOverlappedWindow = 0x00CF0000
	swShow             = 5
	smCxScreen         = 0
	smCyScreen         = 1
	smCxIcon           = 11
	smCyIcon           = 12
	waInactive         = 0
	gaRoot             = 2
	dwmwaDarkMode      = 20
)

var (
	user32                = syscall.NewLazyDLL("user32.dll")
	kernel32              = syscall.NewLazyDLL("kernel32.dll")
	dwmapi                = syscall.NewLazyDLL("dwmapi.dll")
	procRegisterClassExW  = user32.NewProc("RegisterClassExW")
	procCreateWindowExW   = user32.NewProc("CreateWindowExW")
	procDefWindowProcW    = user32.NewProc("DefWindowProcW")
	procDestroyWindow     = user32.NewProc("DestroyWindow")
	procShowWindow        = user32.NewProc("ShowWindow")
	procUpdateWindow      = user32.NewProc("UpdateWindow")
	procSetFocus          = user32.NewProc("SetFocus")
	procGetMessageW       = user32.NewProc("GetMessageW")
	procTranslateMessage  = user32.NewProc("TranslateMessage")
	procDispatchMessageW  = user32.NewProc("DispatchMessageW")
	procPostQuitMessage   = user32.NewProc("PostQuitMessage")
	procPostThreadMessage = user32.NewProc("PostThreadMessageW")
	procPostMessageW      = user32.NewProc("PostMessageW")
	procGetSystemMetrics  = user32.NewProc("GetSystemMetrics")
	procLoadImageW        = user32.NewProc("LoadImageW")
	procGetAncestor       = user32.NewProc("GetAncestor")
	procIsDialogMessageW  = user32.NewProc("IsDialogMessageW")
	procGetCurrentThread  = kernel32.NewProc("GetCurrentThreadId")
	procDwmSetWindowAttr  = dwmapi.NewProc("DwmSetWindowAttribute")
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type winPoint struct {
	X, Y int32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type minMaxInfo struct {
	PtReserved     winPoint
	PtMaxSize      winPoint
	PtMaxPosition  winPoint
	PtMinTrackSize winPoint
	PtMaxTrackSize winPoint
}

type desktopHost struct {
	hwnd       uintptr
	mainThread uintptr
	chromium   *edge.Chromium
	minW, minH int32
	isPrimary  bool
	onClose    func()

	m         sync.Mutex
	bindings  map[string]any
	dispatchQ []func()
}

var (
	hostCtxMu sync.RWMutex
	hostCtx   = map[uintptr]*desktopHost{}
)

func getHost(hwnd uintptr) *desktopHost {
	hostCtxMu.RLock()
	defer hostCtxMu.RUnlock()
	return hostCtx[hwnd]
}

func setHost(hwnd uintptr, h *desktopHost) {
	hostCtxMu.Lock()
	defer hostCtxMu.Unlock()
	hostCtx[hwnd] = h
}

func deleteHost(hwnd uintptr) {
	hostCtxMu.Lock()
	defer hostCtxMu.Unlock()
	delete(hostCtx, hwnd)
}

func hostWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	h := getHost(hwnd)
	if h == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	switch msg {
	case 0x0003, 0x0216: // WM_MOVE, WM_MOVING
		_ = h.chromium.NotifyParentWindowPositionChanged()
	case wmNCLButtonDown:
		_, _, _ = procSetFocus.Call(h.hwnd)
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	case wmSize:
		h.chromium.Resize()
	case wmActivate:
		if wp != waInactive {
			h.chromium.Focus()
		}
	case wmClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
	case wmDestroy:
		deleteHost(hwnd)
		if h.onClose != nil {
			h.onClose()
		}
		if h.isPrimary {
			_, _, _ = procPostQuitMessage.Call(0)
		}
	case wmGetMinMaxInfo:
		if h.minW > 0 && h.minH > 0 {
			p := *(*unsafe.Pointer)(unsafe.Pointer(&lp))
			mmi := (*minMaxInfo)(p)
			mmi.PtMinTrackSize = winPoint{X: h.minW, Y: h.minH}
		}
	default:
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	return 0
}

func newDesktopHost(title string, width, height, minW, minH int, dataPath string, onResource func(uri string) ([]byte, string, bool)) *desktopHost {
	chromium := edge.NewChromium()
	chromium.DataPath = dataPath
	chromium.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateAllow)

	h := &desktopHost{
		chromium:  chromium,
		minW:      int32(minW),
		minH:      int32(minH),
		isPrimary: true,
		bindings:  make(map[string]any),
	}
	tid, _, _ := procGetCurrentThread.Call()
	h.mainThread = tid
	chromium.MessageCallback = h.onMessage
	chromium.WebResourceRequestedCallback = func(req *edge.ICoreWebView2WebResourceRequest, args *edge.ICoreWebView2WebResourceRequestedEventArgs) {
		uri, err := req.GetUri()
		if err != nil {
			return
		}
		if body, contentType, ok := onResource(uri); ok {
			headers := "Content-Type: " + contentType + "\r\nCache-Control: no-store"
			resp, _ := chromium.Environment().CreateWebResourceResponse(body, 200, "OK", headers)
			if resp != nil {
				_ = args.PutResponse(resp)
			}
		}
	}

	var hInstance windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &hInstance)
	icow, _, _ := procGetSystemMetrics.Call(smCxIcon)
	icoh, _, _ := procGetSystemMetrics.Call(smCyIcon)
	icon, _, _ := procLoadImageW.Call(uintptr(hInstance), 32512, icow, icoh, 0)

	className, _ := windows.UTF16PtrFromString("HachiiroDesktopWindow")
	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		HInstance:     hInstance,
		LpszClassName: className,
		HIcon:         windows.Handle(icon),
		HIconSm:       windows.Handle(icon),
		LpfnWndProc:   windows.NewCallback(hostWndProc),
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	winTitle, _ := windows.UTF16PtrFromString(title)
	sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
	posX := (int(sw) - width) / 2
	posY := (int(sh) - height) / 2
	if posX < 0 {
		posX = 40
	}
	if posY < 0 {
		posY = 40
	}

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(winTitle)),
		wsOverlappedWindow,
		uintptr(posX),
		uintptr(posY),
		uintptr(width),
		uintptr(height),
		0,
		0,
		uintptr(hInstance),
		0,
	)
	if hwnd == 0 {
		return nil
	}
	h.hwnd = hwnd
	setHost(hwnd, h)

	dark := int32(1)
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmwaDarkMode, uintptr(unsafe.Pointer(&dark)), unsafe.Sizeof(dark))

	_, _, _ = procShowWindow.Call(hwnd, swShow)
	_, _, _ = procUpdateWindow.Call(hwnd)
	_, _, _ = procSetFocus.Call(hwnd)

	if !chromium.Embed(hwnd) {
		return nil
	}
	chromium.Resize()

	if settings, err := chromium.GetSettings(); err == nil && settings != nil {
		_ = settings.PutAreDefaultContextMenusEnabled(false)
		_ = settings.PutAreDevToolsEnabled(false)
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutIsZoomControlEnabled(false)
	}
	chromium.AddWebResourceRequestedFilter(appVirtualOrigin+"/*", edge.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL)

	return h
}

func (h *desktopHost) Init(js string) {
	h.chromium.Init(js)
}

func (h *desktopHost) Eval(js string) {
	h.chromium.Eval(js)
}

func (h *desktopHost) Navigate(url string) {
	h.chromium.Navigate(url)
}

func (h *desktopHost) Dispatch(f func()) {
	h.m.Lock()
	h.dispatchQ = append(h.dispatchQ, f)
	h.m.Unlock()
	_, _, _ = procPostThreadMessage.Call(h.mainThread, wmApp, 0, 0)
}

func (h *desktopHost) Terminate() {
	_, _, _ = procPostQuitMessage.Call(0)
}

func (h *desktopHost) Destroy() {
	_, _, _ = procPostMessageW.Call(h.hwnd, wmClose, 0, 0)
}

type comHttpRequestHeadersVtbl struct {
	queryInterface uintptr
	addRef         uintptr
	release        uintptr
	getHeader      uintptr
}

type comHttpRequestHeaders struct {
	vtbl *comHttpRequestHeadersVtbl
}

func readWebRequestHeader(req *edge.ICoreWebView2WebResourceRequest, name string) string {
	if req == nil {
		return ""
	}
	reqPtr := unsafe.Pointer(req)
	reqVtbl := *(**[10]uintptr)(reqPtr)
	if reqVtbl == nil || reqVtbl[9] == 0 {
		return ""
	}
	var headers *comHttpRequestHeaders
	r1, _, _ := syscall.SyscallN(reqVtbl[9], uintptr(reqPtr), uintptr(unsafe.Pointer(&headers)))
	if r1 != 0 || headers == nil || headers.vtbl == nil {
		return ""
	}
	defer func() {
		if headers.vtbl.release != 0 {
			_, _, _ = syscall.SyscallN(headers.vtbl.release, uintptr(unsafe.Pointer(headers)))
		}
	}()
	if headers.vtbl.getHeader == 0 {
		return ""
	}
	nameUTF16, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return ""
	}
	var valUTF16 *uint16
	r2, _, _ := syscall.SyscallN(
		headers.vtbl.getHeader,
		uintptr(unsafe.Pointer(headers)),
		uintptr(unsafe.Pointer(nameUTF16)),
		uintptr(unsafe.Pointer(&valUTF16)),
	)
	if r2 != 0 || valUTF16 == nil {
		return ""
	}
	val := windows.UTF16PtrToString(valUTF16)
	windows.CoTaskMemFree(unsafe.Pointer(valUTF16))
	return val
}

// openWebLoginWindow opens a clean isolated WebView2 browser window to discord.com/login
// and extracts the user's Discord Authorization token once login completes.
func openWebLoginWindow(
	mainHost *desktopHost,
	title string,
	targetURL string,
	dataPath string,
	onToken func(token string, headers map[string]string),
	onClosed func(),
) func() {
	var mu sync.Mutex
	var loginHost *desktopHost
	closed := false
	captured := false
	capturedToken := ""
	capturedHeaders := make(map[string]string)

	cleanupData := func() {
		if dataPath != "" {
			time.AfterFunc(1200*time.Millisecond, func() {
				_ = os.RemoveAll(dataPath)
			})
		}
	}

	closeFn := func() {
		mu.Lock()
		if closed {
			mu.Unlock()
			return
		}
		closed = true
		lh := loginHost
		mu.Unlock()
		if lh != nil && lh.hwnd != 0 {
			_, _, _ = procPostMessageW.Call(lh.hwnd, wmClose, 0, 0)
		}
	}

	mainHost.Dispatch(func() {
		mu.Lock()
		if closed {
			mu.Unlock()
			return
		}
		mu.Unlock()

		_ = os.MkdirAll(dataPath, 0o755)
		chromium := edge.NewChromium()
		chromium.DataPath = dataPath

		lh := &desktopHost{
			chromium:   chromium,
			mainThread: mainHost.mainThread,
			minW:       720,
			minH:       560,
			isPrimary:  false,
			bindings:   make(map[string]any),
			onClose: func() {
				mu.Lock()
				closed = true
				mu.Unlock()
				cleanupData()
				if onClosed != nil {
					go onClosed()
				}
			},
		}

		headerPairs := [][2]string{
			{"User-Agent", "user-agent"},
			{"Sec-Ch-Ua", "sec-ch-ua"},
			{"Sec-Ch-Ua-Mobile", "sec-ch-ua-mobile"},
			{"Sec-Ch-Ua-Platform", "sec-ch-ua-platform"},
			{"X-Super-Properties", "x-super-properties"},
			{"X-Discord-Locale", "x-discord-locale"},
			{"X-Discord-Timezone", "x-discord-timezone"},
			{"X-Fingerprint", "x-fingerprint"},
			{"Cookie", "cookie"},
			{"Origin", "origin"},
			{"Referer", "referer"},
		}

		chromium.WebResourceRequestedCallback = func(req *edge.ICoreWebView2WebResourceRequest, _ *edge.ICoreWebView2WebResourceRequestedEventArgs) {
			uri, err := req.GetUri()
			if err != nil || !strings.HasPrefix(uri, "https://discord.com/api/") || strings.Contains(uri, "/auth/") {
				return
			}
			auth := strings.TrimSpace(readWebRequestHeader(req, "Authorization"))
			if auth == "" || strings.HasPrefix(auth, "Bearer ") || strings.HasPrefix(auth, "Bot ") {
				return
			}

			mu.Lock()
			firstCapture := !captured
			if firstCapture {
				captured = true
				capturedToken = auth
			} else if auth != capturedToken {
				capturedToken = auth
			}
			for _, pair := range headerPairs {
				if val := readWebRequestHeader(req, pair[0]); val != "" {
					if pair[1] == "x-super-properties" || capturedHeaders[pair[1]] == "" {
						capturedHeaders[pair[1]] = val
					}
				}
			}
			mu.Unlock()

			if firstCapture {
				go func() {
					// Let Discord Web finish its /channels/@me & /quests/@me bootstrap and merge complete headers.
					time.Sleep(2500 * time.Millisecond)
					wvCookies := readWebView2Cookies(mainHost, chromium, "https://discord.com")
					mu.Lock()
					finalToken := capturedToken
					finalHdrs := make(map[string]string, len(capturedHeaders)+1)
					for k, v := range capturedHeaders {
						finalHdrs[k] = v
					}
					if wvCookies != "" {
						finalHdrs["cookie"] = wvCookies
					}
					mu.Unlock()
					if onToken != nil && finalToken != "" {
						onToken(finalToken, finalHdrs)
					}
					closeFn()
				}()
			}
		}

		var hInstance windows.Handle
		_ = windows.GetModuleHandleEx(0, nil, &hInstance)
		className, _ := windows.UTF16PtrFromString("HachiiroDesktopWindow")
		winTitle, _ := windows.UTF16PtrFromString(title)

		width, height := 980, 740
		sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
		sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
		posX := (int(sw) - width) / 2
		posY := (int(sh) - height) / 2
		if posX < 0 {
			posX = 40
		}
		if posY < 0 {
			posY = 40
		}

		hwnd, _, _ := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(className)),
			uintptr(unsafe.Pointer(winTitle)),
			wsOverlappedWindow,
			uintptr(posX),
			uintptr(posY),
			uintptr(width),
			uintptr(height),
			mainHost.hwnd,
			0,
			uintptr(hInstance),
			0,
		)
		if hwnd == 0 {
			cleanupData()
			if onClosed != nil {
				go onClosed()
			}
			return
		}
		lh.hwnd = hwnd
		setHost(hwnd, lh)

		dark := int32(1)
		_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmwaDarkMode, uintptr(unsafe.Pointer(&dark)), unsafe.Sizeof(dark))
		_, _, _ = procShowWindow.Call(hwnd, swShow)
		_, _, _ = procUpdateWindow.Call(hwnd)
		_, _, _ = procSetFocus.Call(hwnd)

		if !chromium.Embed(hwnd) {
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
			return
		}
		chromium.Resize()
		if settings, err := chromium.GetSettings(); err == nil && settings != nil {
			_ = settings.PutAreDefaultContextMenusEnabled(false)
			_ = settings.PutAreDevToolsEnabled(false)
			_ = settings.PutIsStatusBarEnabled(false)
		}
		chromium.AddWebResourceRequestedFilter("https://discord.com/api/*", edge.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL)
		chromium.Navigate(targetURL)

		mu.Lock()
		loginHost = lh
		mu.Unlock()
	})

	return closeFn
}

func (h *desktopHost) Run() {
	var msg winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if r == 0 || int32(r) == -1 {
			return
		}
		if msg.Message == wmApp {
			h.m.Lock()
			q := append([]func(){}, h.dispatchQ...)
			h.dispatchQ = nil
			h.m.Unlock()
			for _, fn := range q {
				fn()
			}
			continue
		}
		if msg.Message == wmQuit {
			return
		}
		root, _, _ := procGetAncestor.Call(msg.Hwnd, gaRoot)
		dlg, _, _ := procIsDialogMessageW.Call(root, uintptr(unsafe.Pointer(&msg)))
		if dlg != 0 {
			continue
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

type hostRPCMsg struct {
	ID     int               `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
}

func (h *desktopHost) Bind(name string, f any) error {
	v := reflect.ValueOf(f)
	if v.Kind() != reflect.Func {
		return errors.New("only functions can be bound")
	}
	if v.Type().NumOut() > 2 {
		return errors.New("function may only return a value or a value+error")
	}
	h.m.Lock()
	h.bindings[name] = f
	h.m.Unlock()

	nameJSON, _ := json.Marshal(name)
	h.Init("(function(){var name=" + string(nameJSON) + `;
		var RPC=window._rpc=(window._rpc||{nextSeq:1});
		window[name]=function(){
			var seq=RPC.nextSeq++;
			var p=new Promise(function(resolve,reject){RPC[seq]={resolve:resolve,reject:reject};});
			window.external.invoke(JSON.stringify({id:seq,method:name,params:Array.prototype.slice.call(arguments)}));
			return p;
		};
	})();`)
	return nil
}

func (h *desktopHost) onMessage(msg string) {
	var d hostRPCMsg
	if err := json.Unmarshal([]byte(msg), &d); err != nil {
		log.Printf("invalid RPC message: %v", err)
		return
	}
	id := strconv.Itoa(d.ID)
	res, err := h.callBinding(d)
	if err != nil {
		errJSON, _ := json.Marshal(err.Error())
		h.Dispatch(func() {
			h.Eval("if(window._rpc&&window._rpc[" + id + "]){window._rpc[" + id + "].reject(" + string(errJSON) + ");window._rpc[" + id + "]=undefined;}")
		})
		return
	}
	resJSON, mErr := json.Marshal(res)
	if mErr != nil {
		errJSON, _ := json.Marshal(mErr.Error())
		h.Dispatch(func() {
			h.Eval("if(window._rpc&&window._rpc[" + id + "]){window._rpc[" + id + "].reject(" + string(errJSON) + ");window._rpc[" + id + "]=undefined;}")
		})
		return
	}
	h.Dispatch(func() {
		h.Eval("if(window._rpc&&window._rpc[" + id + "]){window._rpc[" + id + "].resolve(" + string(resJSON) + ");window._rpc[" + id + "]=undefined;}")
	})
}

func (h *desktopHost) callBinding(d hostRPCMsg) (any, error) {
	h.m.Lock()
	f, ok := h.bindings[d.Method]
	h.m.Unlock()
	if !ok {
		return nil, nil
	}
	v := reflect.ValueOf(f)
	numIn := v.Type().NumIn()
	if len(d.Params) != numIn {
		return nil, errors.New("function arguments mismatch")
	}
	args := make([]reflect.Value, 0, numIn)
	for i := range d.Params {
		arg := reflect.New(v.Type().In(i))
		if err := json.Unmarshal(d.Params[i], arg.Interface()); err != nil {
			return nil, err
		}
		args = append(args, arg.Elem())
	}
	res := v.Call(args)
	errType := reflect.TypeOf((*error)(nil)).Elem()
	switch len(res) {
	case 0:
		return nil, nil
	case 1:
		if res[0].Type().Implements(errType) {
			if !res[0].IsNil() {
				return nil, res[0].Interface().(error)
			}
			return nil, nil
		}
		return res[0].Interface(), nil
	case 2:
		if !res[1].IsNil() {
			return res[0].Interface(), res[1].Interface().(error)
		}
		return res[0].Interface(), nil
	default:
		return nil, errors.New("unexpected return count")
	}
}
