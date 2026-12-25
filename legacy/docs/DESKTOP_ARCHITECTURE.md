# Hachiiro desktop architecture

## Current implementation

The packaged application is a single Go process:

1. `backend/cmd/hachiiro` starts the quest and optional stream services.
2. The React bundle is embedded into the executable at build time.
3. The API/asset bridge binds to `127.0.0.1` only.
4. The `nativeui` build tag hosts that local UI in an embedded WebView2 window. It does not launch Chrome, Edge, or a browser tab.

Build it on Windows with WebView2 Runtime, CGO, and a C/C++ toolchain:

```powershell
npm run build:desktop
```

For source checks that do not need the native window:

```powershell
go test ./backend/tests/...
npm --prefix frontend run build
```

The frontend bundle must be copied to `backend/cmd/hachiiro/webui` before packaging. `scripts/build.bat` and `npm run build:desktop` are the supported paths.

## Simplified runtime boundary

The UI uses the existing REST/WebSocket contracts, so the feature modules can be migrated incrementally. Runtime services are owned by the desktop process and are shut down together when the window closes. The separate `launcher.mjs` remains useful for development, but is not part of the packaged desktop runtime.

## Protection model

Go stripping, `-trimpath`, an empty build ID, signed releases, and server-side secret handling reduce casual copying and tampering. They cannot make a client binary impossible to reverse engineer: a local attacker controls the machine and can inspect memory. Tokens and licensing decisions must therefore stay on a service that the client does not contain. Do not embed long-lived Discord credentials or encryption keys in the executable.

## Gateway upgrade

The gateway client now guards against duplicate run loops, makes reconnect delays cancellable, reports dial failures, and records heartbeat state only after a successful send. Session resume and non-recoverable close-code handling remain in the existing gateway state machine.
