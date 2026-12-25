//go:build windows

package main

import (
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

type iUnknownComVtbl struct {
	QueryInterface edge.ComProc
	AddRef         edge.ComProc
	Release        edge.ComProc
}

// iCoreWebView2_2FullVtbl mirrors IUnknown (3) + ICoreWebView2 (58) + ICoreWebView2_2 methods.
type iCoreWebView2_2FullVtbl struct {
	iUnknownComVtbl
	baseMethods                       [58]edge.ComProc
	AddWebResourceResponseReceived    edge.ComProc
	RemoveWebResourceResponseReceived edge.ComProc
	NavigateWithWebResourceRequest    edge.ComProc
	AddDomContentLoaded               edge.ComProc
	RemoveDomContentLoaded            edge.ComProc
	GetCookieManager                  edge.ComProc
	GetEnvironment                    edge.ComProc
}

type iCoreWebView2_2Raw struct {
	vtbl *iCoreWebView2_2FullVtbl
}

type iCoreWebView2CookieVtbl struct {
	iUnknownComVtbl
	GetName       edge.ComProc
	GetValue      edge.ComProc
	PutValue      edge.ComProc
	GetDomain     edge.ComProc
	GetPath       edge.ComProc
	GetExpires    edge.ComProc
	PutExpires    edge.ComProc
	GetIsHttpOnly edge.ComProc
	PutIsHttpOnly edge.ComProc
	GetSameSite   edge.ComProc
	PutSameSite   edge.ComProc
	GetIsSecure   edge.ComProc
	PutIsSecure   edge.ComProc
	GetIsSession  edge.ComProc
}

type iCoreWebView2Cookie struct {
	vtbl *iCoreWebView2CookieVtbl
}

func (c *iCoreWebView2Cookie) getString(proc edge.ComProc) string {
	var ptr *uint16
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(&ptr)))
	if r != 0 || ptr == nil {
		return ""
	}
	s := windows.UTF16PtrToString(ptr)
	windows.CoTaskMemFree(unsafe.Pointer(ptr))
	return s
}

type iCoreWebView2CookieListVtbl struct {
	iUnknownComVtbl
	GetCount        edge.ComProc
	GetValueAtIndex edge.ComProc
}

type iCoreWebView2CookieList struct {
	vtbl *iCoreWebView2CookieListVtbl
}

type iCoreWebView2CookieManagerVtbl struct {
	iUnknownComVtbl
	CreateCookie                edge.ComProc
	CopyCookie                  edge.ComProc
	GetCookies                  edge.ComProc
	AddOrUpdateCookie           edge.ComProc
	DeleteCookie                edge.ComProc
	DeleteCookies               edge.ComProc
	DeleteCookiesWithDomainPath edge.ComProc
	DeleteAllCookies            edge.ComProc
}

type iCoreWebView2CookieManager struct {
	vtbl *iCoreWebView2CookieManagerVtbl
}

type iCoreWebView2GetCookiesCompletedHandlerVtbl struct {
	iUnknownComVtbl
	Invoke edge.ComProc
}

type getCookiesCompletedHandler struct {
	vtbl *iCoreWebView2GetCookiesCompletedHandlerVtbl
	done func(cookieHeader string)
}

var pendingCookieHandlers sync.Map // uintptr -> *getCookiesCompletedHandler

func getCookiesHandlerQueryInterface(this uintptr, _ uintptr, obj *uintptr) uintptr {
	if obj != nil {
		*obj = this
	}
	return 0
}
func getCookiesHandlerAddRef(uintptr) uintptr  { return 1 }
func getCookiesHandlerRelease(uintptr) uintptr { return 1 }
func getCookiesHandlerInvoke(this, errCode uintptr, list *iCoreWebView2CookieList) uintptr {
	val, ok := pendingCookieHandlers.LoadAndDelete(this)
	if !ok {
		return 0
	}
	h := val.(*getCookiesCompletedHandler)
	if errCode != 0 || list == nil {
		h.done("")
		return 0
	}
	listPtr := uintptr(unsafe.Pointer(list))
	var count uint32
	r, _, _ := list.vtbl.GetCount.Call(listPtr, uintptr(unsafe.Pointer(&count)))
	if r != 0 || count == 0 {
		h.done("")
		return 0
	}
	parts := make([]string, 0, count)
	for i := uint32(0); i < count; i++ {
		var cookie *iCoreWebView2Cookie
		rc, _, _ := list.vtbl.GetValueAtIndex.Call(listPtr, uintptr(i), uintptr(unsafe.Pointer(&cookie)))
		if rc != 0 || cookie == nil {
			continue
		}
		name := cookie.getString(cookie.vtbl.GetName)
		cval := cookie.getString(cookie.vtbl.GetValue)
		_, _, _ = cookie.vtbl.Release.Call(uintptr(unsafe.Pointer(cookie)))
		if name != "" && cval != "" {
			parts = append(parts, name+"="+cval)
		}
	}
	h.done(strings.Join(parts, "; "))
	return 0
}

var cookieCompletedHandlerVtbl = iCoreWebView2GetCookiesCompletedHandlerVtbl{
	iUnknownComVtbl: iUnknownComVtbl{
		QueryInterface: edge.NewComProc(getCookiesHandlerQueryInterface),
		AddRef:         edge.NewComProc(getCookiesHandlerAddRef),
		Release:        edge.NewComProc(getCookiesHandlerRelease),
	},
	Invoke: edge.NewComProc(getCookiesHandlerInvoke),
}

// readWebView2Cookies fetches all cookies (including HttpOnly such as cf_clearance and __dcfduid)
// for uri on the UI thread via WebView2 ICoreWebView2CookieManager.
func readWebView2Cookies(mainHost *desktopHost, chromium *edge.Chromium, uri string) string {
	if mainHost == nil || chromium == nil || uri == "" {
		return ""
	}
	ch := make(chan string, 1)
	var once sync.Once
	finish := func(val string) {
		once.Do(func() { ch <- val })
	}

	mainHost.Dispatch(func() {
		wv3 := chromium.GetICoreWebView2_3()
		if wv3 == nil {
			finish("")
			return
		}
		wv2 := (*iCoreWebView2_2Raw)(unsafe.Pointer(wv3))
		var mgr *iCoreWebView2CookieManager
		r, _, _ := wv2.vtbl.GetCookieManager.Call(uintptr(unsafe.Pointer(wv2)), uintptr(unsafe.Pointer(&mgr)))
		if r != 0 || mgr == nil {
			finish("")
			return
		}
		mgrPtr := uintptr(unsafe.Pointer(mgr))
		u16, err := windows.UTF16PtrFromString(uri)
		if err != nil {
			_, _, _ = mgr.vtbl.Release.Call(mgrPtr)
			finish("")
			return
		}
		var handlerPtr uintptr
		handler := &getCookiesCompletedHandler{
			vtbl: &cookieCompletedHandlerVtbl,
			done: func(s string) {
				_, _, _ = mgr.vtbl.Release.Call(mgrPtr)
				finish(s)
			},
		}
		handlerPtr = uintptr(unsafe.Pointer(handler))
		pendingCookieHandlers.Store(handlerPtr, handler)
		rc, _, _ := mgr.vtbl.GetCookies.Call(mgrPtr, uintptr(unsafe.Pointer(u16)), handlerPtr)
		if rc != 0 {
			pendingCookieHandlers.Delete(handlerPtr)
			_, _, _ = mgr.vtbl.Release.Call(mgrPtr)
			finish("")
		}
	})

	select {
	case out := <-ch:
		return out
	case <-time.After(1500 * time.Millisecond):
		return ""
	}
}
