//go:build nativeui

package main

import (
	"fmt"
	"time"

	webview "github.com/webview/webview_go"
)

func runDesktopUI(port int, stopAllCh <-chan struct{}, shutdown func()) {
	if !waitForHTTP(port, 5*time.Second) {
		shutdown()
		return
	}

	ui := webview.New(false)
	if ui == nil {
		shutdown()
		return
	}
	defer ui.Destroy()
	ui.SetTitle("Hachiiro Tool")
	ui.SetSize(1280, 820, webview.HintNone)
	ui.Navigate(fmt.Sprintf("http://127.0.0.1:%d", port))

	go func() {
		<-stopAllCh
		ui.Terminate()
	}()
	ui.Run()
	shutdown()
}
