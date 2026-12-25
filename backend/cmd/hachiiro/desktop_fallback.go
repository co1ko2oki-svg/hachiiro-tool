//go:build !nativeui

package main

// Native UI is intentionally required for the packaged desktop application.
// This fallback keeps non-native Go tooling (tests, vet, and source analysis)
// compilable without a WebView2/CGO toolchain.
func runDesktopUI(_ int, _ <-chan struct{}, shutdown func()) {
	shutdown()
}
