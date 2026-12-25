<div align="center">

# Hachiiro Tool

**Native Windows Discord Automation Desktop Suite built with Go + WebView2 + React**

[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![React](https://img.shields.io/badge/React-18-10B981?style=flat-square&logo=react&logoColor=white)](https://react.dev/)
[![Platform](https://img.shields.io/badge/Platform-Windows%2010%2F11-0B0F15?style=flat-square)](https://github.com/co1ko2oki-svg/hachiiro-tool)
[![Version](https://img.shields.io/badge/Release-v2.0.0-22D3EE?style=flat-square)](https://github.com/co1ko2oki-svg/hachiiro-tool/releases)

</div>

---

## Overview

**Hachiiro Tool** is a zero-port native Windows desktop application combining a Go core engine with an embedded Edge WebView2 Chromium UI. All backend services run in-process via direct RPC bindings (`window.__hachiiroRPC`), eliminating exposed local HTTP/WebSocket ports while encrypting local credentials and obfuscating release builds.

---

## Features

| Category | Module | Capabilities |
| :--- | :--- | :--- |
| **Auth & Session** | Discord WebView2 Auth | Isolated official `discord.com/login` WebView2 flow syncing `User-Agent`, `Sec-Ch-Ua`, `X-Super-Properties`, `X-Fingerprint`, and cookies (`cf_clearance`, `__dcfduid`, `__sdcfduid`) across REST & Gateway. |
| **Automation** | Discord Quests | Active & automatable quest filtering (`VIDEO`, `WATCH_VIDEO_ON_MOBILE`, `PLAY_ON_DESKTOP`, `PLAY_ACTIVITY`, `ACHIEVEMENT_IN_ACTIVITY`), paced concurrency (`2` slots, `2.5s` stagger), auto-halt on `401`. |
| **Automation** | Game Playtime & Library | 1,000+ game playtime tracker and 1-click played-library marking with automatic WebView2 cookie sync. |
| **Automation** | Voice AFK & Audio | Persistent Gateway + Media UDP/Opus voice connection, Soundboard playback, and local MP3/WAV/OGG streaming (`ffmpeg`). |
| **Automation** | Stream & Viewer Farm | Video stream broadcasting into Discord Voice Channels and concurrent viewer session management. |
| **Snipers** | Nitro & Decor Auto-Sniper | Continuous multi-account Gateway listener for `discord.gift` codes plus periodic server/quest Decor reward auto-claim with Discord Webhook alerts. |
| **Snipers** | Username Sniper | High-throughput Go username availability scanner (`3l`, `4l`, `3c`, `4c`, `3n`, `4n`, `5n`, `semi3c`, `semi3l`, `list`), proxy checker (`HTTP`/`SOCKS4`/`SOCKS5`), live RPS telemetry, and Webhook notifications. |
| **Account & Multi** | Cày Multi Hub | Run Auto Quest, Game Playtime, Nitro & Decor Sniper, and Status Lyric concurrently across multiple saved accounts. |
| **Profile & Cleanup** | Status Lyric & Cleanup | Rotating Custom Status via Discord PreloadedUserSettings Protobuf (`/users/@me/settings-proto/1`) + Gateway Op 3; Message Purger, Server Cloner, Guild/Friend/Block managers. |
| **Updates** | GitHub Auto-Updater | Built-in update check (`GitHub Releases API` + `release.json`), trusted-host HTTPS verification, PE/SHA-256 verification, and atomic self-restart. |

---

## Architecture

```text
HachiiroTool.exe (Native Win32 + WebView2 + Go Runtime)
├── frontend/                      # React 18 + TypeScript + Tailwind UI (packed into encrypted ui.pak)
└── backend/
    ├── cmd/
    │   ├── hachiiro/              # Main desktop entrypoint & WebView2 host (0 open ports)
    │   ├── packsetup/             # AES-256-GCM payload sealer for distribution
    │   └── setup/                 # Self-contained native installer wizard (HachiiroSetup.exe)
    └── internal/
        ├── database/              # DPAPI + AES-256-GCM encrypted account/pref vaults
        ├── discord/               # REST client, Gateway client, Voice Gateway & reconnect logic
        ├── handlers/              # HTTP/RPC handlers (quest, multi-runner, stream)
        ├── security/              # Anti-debug watchdog, string masking, DPAPI vault
        ├── setupack/              # Tamper-checked AES-256-GCM + Gzip bundle format
        └── services/              # Quests, Spoofer, Nitro/Decor & Username Snipers, Updater
```

---

## Installation (End Users)

1. Download **`HachiiroSetup.exe`** from [GitHub Releases](https://github.com/co1ko2oki-svg/hachiiro-tool/releases).
2. Run **`HachiiroSetup.exe`**, choose your install folder (defaults to `%LocalAppData%\HachiiroToolApp`), and click **Cài đặt ngay**.
3. Sign in once using the built-in **Discord Web** login window — session tokens and cookies are stored encrypted locally on your machine using **Windows DPAPI + AES-256-GCM**.

> **Silent Install:**
> ```powershell
> .\HachiiroSetup.exe -S -dir "C:\Path\To\HachiiroTool"
> ```

---

## Build from Source (Developers)

### Prerequisites
- **Windows 10 / 11** with **Microsoft Edge WebView2 Runtime**
- **Go 1.27+**
- **Node.js 18+** & **npm**
- Optional (for obfuscated release builds): `garble` (`mvdan.cc/garble v0.18.0+`)

### Setup & Verification
```powershell
# Install frontend dependencies
npm --prefix frontend install

# Typecheck & run Go tests
npx --prefix frontend tsc -p frontend/tsconfig.json --noEmit
go vet ./backend/...
go test -v ./backend/tests/...
```

### Build Release & Encrypted Installer
```powershell
# Standard release binary (HachiiroTool.exe)
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build-release.ps1

# Obfuscated release + AES-256-GCM Setup Wizard (HachiiroTool.exe + HachiiroSetup.exe + release.json)
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build-release.ps1 -Setup
```

---

## Releasing Updates (GitHub Auto-Update)

1. Bump `"version"` in `package.json`.
2. Build obfuscated release & installer artifacts:
   ```powershell
   powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build-release.ps1 -Setup
   ```
3. Commit, push, and create a release tag:
   ```powershell
   powershell -NoProfile -ExecutionPolicy Bypass -File scripts/push-github.ps1 -TagRelease
   ```
4. Upload `HachiiroTool.exe` and `HachiiroSetup.exe` to the corresponding GitHub Release (`v<version>`). Existing installations will detect the new release and update automatically on click.

---

## Security Notes

- **Zero Secrets in Git:** `.gitignore` excludes `database/*.vault`, `database/.vault.key`, `database/*.json`, `.env*`, `data/*.json`, `data/username_sniper/`, and compiled `.exe` / `.pak` artifacts.
- **Encrypted Local Vaults:** Saved Discord tokens, session headers, cookies, and preferences are encrypted at rest via Windows DPAPI + AES-256-GCM (`database/`).
- **Tamper & Binary Protection:** Release binaries compile with `garble -literals -tiny -seed=random`, symbol stripping (`-s -w`), runtime anti-debug checks, and SHA-256 payload verification.
