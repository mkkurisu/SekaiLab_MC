# SekaiLab MC — Project State

> Module: `github.com/mkkurisu/sekailab-mc` | Repo: `mkkurisu/SekaiLab_MC` | Version: `0.1.0` (`v0.1.0-dev`, pre-release) | License: `GPL-3.0-only`

## 1. Overview & Tech Stack
- **Architecture**: Single Go core (`127.0.0.1:25580` HTTP/WS API) + embedded React SPA (`web/embed.go`), hosted by 3 thin platform wrappers (Wails desktop, headless daemon/VPS relay, Android ForegroundService + WebView).
- **Backend**: Go `1.27.0`. Direct deps (`go.mod`): `wails/v2 v2.17.1`, `quic-go v0.65.0`, `gorilla/websocket v1.5.3`, `gopsutil/v4 v4.25.2`, `huin/goupnp v1.3.0`, `golang.org/x/crypto v0.57.0` (+ `x509roots/fallback`), `golang.org/x/net v0.60.0`.
- **Frontend**: React `18.3.1`, TypeScript `5.7.2`, Vite `6.0.7`, Tailwind CSS `3.4.17`, `framer-motion`, `lucide-react`, `qrcode.react`, `recharts`. Outputs to `web/dist/`.
- **Android Wrapper**: Kotlin (JVM 17), Gradle `8.10.2`, `applicationId`/`namespace` `io.github.mkkurisu.sekailabmc`, `compileSdk 34`, `minSdk 26`, **`targetSdk 28`**, ABI `arm64-v8a` only. Deps: `androidx.webkit`, `androidx.browser`, `commons-compress 1.27.1`, `tukaani/xz 1.10`.
- **Targets**: Windows `amd64`, Linux `amd64`/`arm64` (Desktop Wails + `.deb`/`.rpm`/`.tar.gz` + NixOS Flake), Android `arm64-v8a` APK.
- **Runtime Deps**: Managed/system JRE (Eclipse Temurin on Desktop/Linux; AngelAuraMC Android ARM64 JRE 25/21 via `JreManager.kt`); optional tunnel sidecars (`playit`, `pwrp`, `dumbpipe`); Linux GUI needs `gtk3` + `webkit2gtk-4.1`.

## 2. Directory Structure
```text
.
├── main.go                          # Desktop Wails entry + `--headless` mode
├── app.go                           # Wails App bindings, 12s exit watchdog, runtime wiring
├── wails.json                       # Wails v2 project & build metadata
├── flake.nix / nix/release.json     # Hybrid NixOS Flake (source build until `useDeb: true`)
├── packaging/                       # nfpm-amd64.yaml (.deb/.rpm) & .desktop entry
├── .github/workflows/               # release-and-build.yml & update-nix-flake.yml
├── cmd/sekailab-daemon/main.go      # Headless API daemon + `--relay` BYO VPS QUIC server
├── web/embed.go                     # `//go:embed all:dist` SPA filesystem
├── plugins/sekailab-chat-hints/     # Bukkit/Paper tab-complete helper plugin source + stubs
├── android/
│   ├── app/build.gradle.kts         # targetSdk=28, arm64-v8a, useLegacyPackaging=true
│   └── app/src/main/
│       ├── AndroidManifest.xml      # Permissions, FileProvider, MainActivity, ForegroundService
│       └── java/.../sekailabmc/     # MainActivity.kt, ServerForegroundService.kt, JreManager.kt
├── frontend/
│   ├── package.json / vite.config.ts# Frontend manifest & Vite build -> ../web/dist
│   ├── wailsjs/go/main/App.{d.ts,js}# Generated Wails bindings (GetAPIBaseURL)
│   └── src/
│       ├── App.tsx / types.ts       # App shell, 3.5s live poller, lazy tabs, JRE setup hook
│       ├── lib/{api,i18n,seeds}.ts  # Fetch/WS/remote auth, platform save/copy/share, TR/EN dict
│       ├── pages/                   # Dashboard, Console, Worlds, Addons, PacksShaders, Network, RemoteConnect, Settings
│       └── components/              # WorldlineGraph, CreateServerModal, DependencySetupOverlay, InviteCardModal, NicknamePromptModal, QrShareModal
└── internal/
    ├── models/models.go             # Shared domain, API, WS, Worldline, and all tunnel state structs
    ├── config/                      # DataDir, ArchiveDir (SHGetFolderPathW), fixed SystemLanguage, PairingToken
    ├── storage/store.go             # Thread-safe atomic JSON store (config.json, instances.json)
    ├── api/server.go                # HTTP ServeMux (all REST routes), auth middleware, gzip pool, WS console
    ├── engine/                      # 7 MC engines, Java mgr, properties, watchdog, eco/SleepProxy, chat cmds, LAN beacon
    ├── worlds/                      # World CRUD, auto/live backups, Worldline DAG/snapshots, pure-Go MCA map PNG
    ├── portable/                    # Streaming .slsf/.slwp/.sltp async export/import jobs & manifest
    ├── addons/                      # 5-source mod/plugin search/install, pack HTTP server, PNG skin studio + 6-site gallery
    └── network/                     # Direct P2P+TURN, Iroh/dumbpipe, BYO VPS, e4mc, pinggy, bore, playit, PortWarp, UPnP, CGNAT, Android TLS/DNS
```

## 3. Core Modules & Entry Points
| Path | Responsibility | Key Types / Exports |
| :--- | :--- | :--- |
| `main.go`, `app.go` | Wails GUI bootstrap, `--headless` flag, graceful/watchdog shutdown | `App`, `NewApp`, `GetAPIBaseURL`, `SaveImageFile`, `OpenExternalURL`, `createRuntimeServices` |
| `cmd/sekailab-daemon/main.go` | Headless daemon (`--port/--host/--data-dir`) & BYO VPS relay (`--relay*`) | `main()` -> `network.RunVPSRelayServer` or `api.NewServer` |
| `internal/models/models.go` | All JSON contracts (servers, configs incl. `Nickname`/`NicknamePrompted`, metrics, WS, worldlines, `WorldInfo.DisplayName`, tunnels) | `ServerInstance`, `AppConfig`, `WorldlineGraph`, `P2PState`, `IrohState`, `BYOVPSState`, `TunnelState`, `PortwarpState`, `WSMessage` |
| `internal/config/*.go` | OS data/archive dir resolution, immutable `SystemLanguage`, pairing token | `DefaultDataDir`, `DefaultArchiveDir`, `ResolveArchiveSubdirs`, `DetectSystemLanguage`, `GeneratePairingToken` |
| `internal/storage/store.go` | In-memory `RWMutex` + temp-rename atomic JSON persistence | `Store`, `NewStore`, `GetConfig`/`UpdateConfig`, `ListInstances`/`GetInstance` |
| `internal/api/server.go` | REST/WS server, loopback/token auth, pooled gzip, SPA fallback | `Server`, `NewServer`, `StartListening`, `Shutdown`, `ActualURL` |
| `internal/engine/*.go` | Engine downloads (Paper/Purpur/Fabric/NeoForge/Vanilla/BDS/PNX), JRE install, concurrent bounded pre-start plugin checks (4s/req, 6s total), multi-server port auto-assign (incl. Geyser NetherNet `+1` UDP) & pre-start conflict probe, Geyser default MTU `1200`, process tree, watchdog, eco `SleepProxy`, `!sekai`/`!reskin` chat parser, embedded `SekaiLabChatHints.jar`, Java LAN beacon | `Manager`, `JavaInfo`, `InstallManagedJRE`, `SleepProxy`, `StartSleepProxy`, `RunJavaLANBroadcaster`, `ReadProperties` |
| `internal/worlds/*.go` | World listing/import/export, timestamped backups, Worldline DAG snapshots, pure-Go Anvil `.mca`/NBT top-down PNG renderer | `ListWorlds`, `CreateAutoBackup`, `CreateWorldlineFromLive`, `SwitchWorldline`, `SyncActiveWorldlineAfterStop`, `RenderJavaWorldMapPNG` |
| `internal/portable/*.go` | 64 KB buffered streaming ZIP `.slsf`/`.slwp`/`.sltp` jobs, secret/binary filtering, BDS->PNX Android adaptation | `Manager`, `PackageManifest`, `ServerSnapshot`, `JobStatus`, `BuildBranchFolderName` |
| `internal/addons/*.go` | Modrinth/Hangar/Spiget/CurseForge/URL installs, dependency inspector, pack server (`/packs/{id}/{file}`), SkinsRestorer/MineSkin v2 + Bedrock `.mcpack` + 6-site skin gallery + 2D PNG renderer | `SkinModeForEngine`, `LookupAssignedSkin`, `SavePlayerSkinAssignment`, `HasSkinsRestorerPlugin` |
| `internal/network/*.go` | All tunnel/P2P/relay managers, signaling bus, RFC 5766 TURN, UPnP/NAT-PMP/PCP, CGNAT/RTT diagnostics, Android TLS/DNS init | `P2PManager`, `IrohManager`, `VPSBridgeManager`, `RunVPSRelayServer`, `PlayitManager`, `PortwarpManager`, `E4mcManager`, `PinggyManager`, `BoreManager`, `RunDiagnostics`, `InitTLSRootCAs`, `InitDNSResolver` |
| `android/.../*.kt` | Foreground service supervising `libsekailab_core.so`, Wake/WiFi/Multicast locks, live notification actions, WebView JS bridge, Android ARM64 JRE installer | `MainActivity` (`AndroidJsBridge`), `ServerForegroundService`, `JreManager` |

## 4. UI / IPC / Event Contracts
- **Primary Transport**: Frontend talks to Go over HTTP REST + WebSocket (`http://127.0.0.1:25580` locally, or `localStorage["sekailab_remote_conn"]` `{enabled, baseUrl, token}` in Remote Companion mode; `window.location.origin` when served over HTTP/HTTPS outside `wails.localhost`).
- **Auth & CORS (`api/server.go:withMiddleware`)**: Loopback requests (`net.IP.IsLoopback` with no `X-Forwarded-For`) bypass auth. Non-loopback `/api/*` (except `/api/health`) require `AppConfig.PairingToken` via `X-Sekai-Token` header, `Authorization: Bearer <token>`, or `?token=` query param (used for WS & media URLs).
- **Wails Bindings (`app.go`)**: `window.go.main.App.GetAPIBaseURL()`, `SaveImageFile(filename, base64Data)` (native Save dialog), and `OpenExternalURL(url)` (`wailsRuntime.BrowserOpenURL`). Note: CI builds pass `-skipbindings`, so `frontend/wailsjs/go/main/App.d.ts` only declares `GetAPIBaseURL`; `api.ts` invokes `SaveImageFile` and `OpenExternalURL` dynamically.
- **Android JS Bridge (`window.SekaiAndroid` in `MainActivity.kt`)**: `getPlatform`, `setAppLanguage`, `isJreInstalled`, `isJreInstalling`, `getJreStatusJson`, `ensureLatestJre`, `installArm64Jre`, `importArm64JreFile`, `copyToClipboard`, `readFromClipboard`, `saveTextFile`, `saveImageFile` (SAF `CreateDocument`), `copyImageToClipboard`/`shareImageFile` (`FileProvider`), `openExternalUrl` (Custom Tabs), `setMonitorTarget(baseUrl, token)`, `stopLocalService`, `requestBatteryUnrestricted`.
- **Android -> WebView Events & Back Handler**: `MainActivity.notifyJreStatus` dispatches `window` `CustomEvent('sekai-jre-status', { detail: { message, done, installed, installing, percent, silent } })` and `CustomEvent('sekai-jre-updated')`. `App.tsx` exposes `window.__sekaiHandleBack()` (closing overlays/modals via `lib/backNav.ts` and Settings sub-sections before returning `"handled" | "exit_running" | "exit_idle"`). `MainActivity.kt` clears initial splash history via `webView.clearHistory()` on first local `onPageFinished`, then shows a localized 2-option exit dialog (`exit_idle`) or 3-option dialog (`exit_running`: Cancel / Keep in Background / Stop Server & Exit).
- **REST Endpoint Groups (`internal/api/server.go:routes`)**:
  - System/Config: `/api/health`, `/api/system`, `/api/overview/live`, `/api/system/deps/{status,ensure}`, `/api/config`, `/api/config/regenerate-token`, `/api/catalog/{engines,versions/{engine}}`.
  - Servers: `/api/servers[/{id}]`, `/{id}/{install,start,stop,sleep,restart,command,metrics,players,properties,optimize-lag,update-packages}`.
  - Addons/Packs/Skins: `/api/{modrinth,addons}/search`, `/api/servers/{id}/{addons,packs,skins}/*`, `/packs/{id}/{filename}` (unauthenticated pack download for MC clients), `/api/skins/{gallery,preview,download}`.
  - Worlds/Worldlines/Portable: `/api/servers/{id}/{worlds,backups,worldlines}/*`, `/api/archive/{info,open}`, `/api/servers/{id}/packages/export`, `/api/packages/import`, `/api/packages/jobs/{jobId}[/download]`.
  - Network: `/api/network/{diagnostics,upnp/{map,unmap},tunnel/auto-start}`, plus per-provider `status`/`start|host|join`/`stop` (and `install`/`login`/`setup` where applicable) for `p2p`, `iroh`, `byovps`, `playit`, `portwarp`, `e4mc`, `pinggy`, `bore`.
- **WebSocket Console (`GET /api/ws/console/{id}`)**: On connect sends `WSMessage{type:"history", data:ConsoleLine[]}`. Streams `{type:"console"|"status"|"install_progress"|"error"}` from `engine.Manager.Subscribe`, pushes `{type:"metrics", data:ServerMetrics}` every `2s`, accepts client `{type:"command", command:string}`.
- **Live Polling (`frontend/src/App.tsx`)**: Polls `GET /api/overview/live` every `3500ms` (paused when `document.hidden`; immediate poll on focus) returning `{servers, playit, portwarp, bore, e4mc, pinggy, p2p, iroh, byovps}`. `ServerForegroundService.kt` also polls `/api/overview/live` + `/api/servers/{id}/metrics` for Android notification status & `LIVE_BACKUP`/`STOP_MC`/`STOP` actions.

## 5. Current P2P / Tunnel / Networking Layer (High Detail)
- **Server Wiring (`api/server.go`)**: `Server` owns 8 independent tunnel managers (`playit`, `portwarp`, `bore`, `e4mc`, `pinggy`, `p2p`, `iroh`, `byovps`); `Server.Shutdown` stops all 7 non-playit managers concurrently (`playit.Stop()` runs in `main.go`/`app.go` shutdown).
  - **Port & Edition Handling**:
    - `ServerInstance` defines `Engine` (`paper|purpur|fabric|neoforge|vanilla` = Java; `bds|powernukkitx` = pure Bedrock), `JavaPort` (default `25565`), `BedrockPort` (default `19132`), and `CrossPlay{Enabled, BedrockPort, Floodgate, ViaVersion}`.
    - Frontend (`NetworkPage.tsx:158-167`): `isPureBedrock = bds|powernukkitx`, `isCrossPlay = crossPlay.enabled`, `wantJava = !isPureBedrock`, `wantBedrock = isPureBedrock || isCrossPlay`, `localBedrockPort = crossPlay.enabled ? crossPlay.bedrockPort : bedrockPort`.
    - Backend (`handleBYOVPSStart`, `handleIrohHost`): resolves `JavaPort` if `!isPureBedrock`, `BedrockPort` from `inst.CrossPlay.BedrockPort` (when Cross-Play) or `inst.BedrockPort` if `isPureBedrock || inst.CrossPlay.Enabled`.
- **1. Iroh / `mkkurisu/D-Pipe` (`internal/network/iroh.go`) — Dual-Protocol TCP + UDP + NDJSON**:
  - Binary: Custom fork `mkkurisu/D-Pipe` (GitHub API `releases/latest` with `/releases?per_page=10` pre-release fallback). Resolution order: `$SEKAILAB_NATIVE_LIB_DIR/libdpipe.so` (fallback `libdumbpipe.so`) -> `<DataDir>/bin/d-pipe[.exe]` -> `PATH` (`d-pipe`). Auto-downloads (`d-pipe-x86_64-pc-windows-msvc.zip`, `d-pipe-x86_64-unknown-linux-gnu.tar.gz`, `d-pipe-aarch64-linux-android.tar.gz`) via Go stdlib on `Install()` or first `StartHost`/`StartJoin` if missing.
  - Host (`StartHostWithOptions`): Generates 8-char `XXXX-XXXX` `RoomCode`, spawns `d-pipe listen-dual [--tcp 127.0.0.1:<javaPort>] [--udp 127.0.0.1:<bedrockPort>] --json` with Android-hardened env (`RUST_BACKTRACE=1`, `HOME`, `TMPDIR`, `SSL_CERT_FILE`, `SSL_CERT_DIR`), parses stdout NDJSON + stderr diagnostics (`ioWG.Wait()` before `cmd.Wait()`, panic/error stderr summary into `LastError`). Starts `serveIrohSignalingLoop` over `multiSignalBus` (`SHA256("sekailab-iroh-topic-v1:"+code)` topic, AES-256-GCM key `SHA256("sekailab-iroh-aes-v1:"+code)`) replying to `iroh_join_req` with `iroh_offer{ticket, serverName, wantJava, wantBedrock, javaPort, bedrockPort}`.
  - Join (`StartJoinWithOptions`): Accepts raw ticket or `XXXX-XXXX` code (resolved via `exchangeIrohOfferViaBus`, 12s timeout; legacy offers without protocol flags default to `wantJava: true`). Allocates free local TCP port (`pickFreeLocalTCPPort`) and/or UDP port (`pickFreeLocalUDPPort`, preferring `19132`), spawns `d-pipe connect-dual <ticket> [--tcp ...] [--udp ...] --json`, and runs `engine.RunJavaLANBroadcaster` only when `wantJava` is true.
  - State (`models.IrohState`): `{installed, running, mode("host"|"join"), ticket, roomCode, wantJava, wantBedrock, localPort, localAddr, localBedrockPort, localBedrockAddr, connectionMode("idle"|"direct"|"relay"|"mixed"|"connecting"), peers, rttMs, reconnecting, reconnectReason, binaryPath, logs[], lastError}` — returned by `/api/network/iroh/{install,host,join,stop}` and synced every 3.5s via `/api/overview/live` to `NetworkPage.tsx`.
- **2. Direct P2P + RFC 5766 TURN (`p2p.go`, `p2p_signaling.go`, `turn_relay.go`)**:
  - Pure-Go QUIC (`quic-go`, ALPN `sekailab-p2p-v1`, 5s keepalive / 30s idle timeout) + UDP STUN (`stun.l.google.com:19302`, `stun.cloudflare.com:3478`, `stun1.l.google.com:19302`) hole punching.
  - Multiplexes **both Java TCP (`0x01`, `SetNoDelay(true)`) and Bedrock UDP (`0x02`, bounded non-blocking fallback queue)** over QUIC streams/datagrams (`WantJava`/`WantBedrock`).
  - Signaling (`multiSignalBus`): redundant `https://ntfy.sh` + WSS MQTT (`broker.hivemq.com:8884`, `test.mosquitto.org:8081`), AES-256-GCM encrypted using keys derived from `XXXX-XXXX` room code (`sekailab-p2p-{topic,aes,punch}-v1`).
  - Symmetric NAT fallback (`turn_relay.go`): pure-Go RFC 5766 UDP TURN (`PacketConn`), priority: Cloudflare Calls API (`CloudflareTurnTokenID`/`APIToken`) -> custom `P2PTurnURL` (`turn:` UDP only, no `turns:`/`transport=tcp`) -> free `openrelay.metered.ca:80/443`.
- **3. BYO VPS Reverse Tunnel (`byovps.go`, `cmd/sekailab-daemon --relay`)**:
  - Pure-Go QUIC (ALPN `sekailab-vps-v1`, datagrams enabled, 5s keepalive / 30s idle timeout, default UDP control port `25590`, HMAC-SHA256 challenge auth via `sekailab-vps-auth-v1`). Forwards **both Java TCP (`0x01`, `SetNoDelay(true)`) and Bedrock UDP (`0x02`)**; persists `BYOVPSHost`/`Port`/`Secret` into `AppConfig`.
- **4. Zero-Account Java TCP Tunnels (`e4mc.go`, `pinggy.go`, `bore.go`)**:
  - Pure-Go, zero sidecars, **Java TCP only**: `e4mc` (QUIClime, probes `broker.e4mc.link` regional relays), `pinggy` (`golang.org/x/crypto/ssh` reverse TCP, regional `eu`/`us`/`ap`), `bore` (JSON protocol to `bore.pub:7835`). `POST /api/network/tunnel/auto-start` cascades `e4mc -> pinggy -> bore` and rejects pure Bedrock.
- **5. Account Sidecar Tunnels (`playit.go`, `portwarp.go`)**:
  - **playit.gg**: Windows `playit.exe`; Linux `playitd` + `playit-cli`; Android `libplayit_agent.so` + `libplayit_cli.so` (`nativeLibraryDir`). Secret at `%LOCALAPPDATA%\playit_gg\playit.toml` (Win) or `<DataDir>/playit.toml` (Unix). Supports Java TCP + Bedrock UDP; regex-parses ANSI-stripped stdout into `TunnelState`.
  - **PortWarp**: `pwrp[.exe]` or Android `libpwrp_cli.so`. Device-code login (`portwarp.com/device`) + tunnel list parsing into `PortwarpState`. Supports Java TCP + Bedrock UDP.
- **6. Diagnostics & Port Forwarding (`cgnat.go`, `upnp.go`)**: Concurrent probe of LAN IP, public IP, IPv6, UPnP IGDv1/v2 + NAT-PMP (5351) + PCP gateway IP, CGNAT classification, and RTT pings to e4mc/pinggy/playit/portwarp/bore.
- **7. Android Network Shims (`android_tls.go`, `android_dns.go`)**: Static `CGO_ENABLED=0` Go lacks Bionic DNS/CA lookup. `InitDNSResolver` overrides `net.DefaultResolver` (`PreferGo: true`) using `SEKAILAB_DNS_SERVERS` + `1.1.1.1`/`8.8.8.8` when `/etc/resolv.conf` is absent. `InitTLSRootCAs` embeds Mozilla roots (`x509roots/fallback`) and sets `SSL_CERT_DIR` from Android cert paths if `SSL_CERT_FILE` unset.

## 6. Storage, Configs & WorldLine/Backup System
- **App Data Root (`DataDir`)**: `SEKAILAB_DATA_DIR` > `os.UserConfigDir()/SekaiLab-MC` (Win: `%AppData%\SekaiLab-MC`, Linux: `~/.config/SekaiLab-MC`, Android: `filesDir/sekailab`) > `~/.sekailab-mc`.
  - Layout: `config.json` (`AppConfig`), `instances.json` (`[]ServerInstance`), `bin/` (downloaded sidecars & managed JREs), `servers/<serverId>/`, `playit.toml` (Unix). All JSON writes use `.tmp` + rename (`writeJSONAtomic`).
- **OS Archive Root (`ArchiveDir`)**: `SEKAILAB_ARCHIVE_DIR` > Win `SHGetFolderPathW(CSIDL_PERSONAL)\SekaiLab_MC` (`Documents\SekaiLab_MC`) / Linux `~/SekaiLab_MC` / Android `<obbDir|externalFilesDir>/SekaiLab MC`.
  - Permanent subdirs locked to initial `AppConfig.SystemLanguage` (unaffected by UI language toggles): TR `Modlar`, `Skinler`, `Sunucular`, `Dünya Yedekleri`, `Şablonlar`; EN `Mods`, `Skins`, `Servers`, `World Backups`, `Templates`.
- **Per-Server Directory (`servers/<id>/`)**:
  - Engine jar/binary (`server.jar`/`bedrock_server`), `server.properties`, `eula.txt`, `ops.json`, `plugins/` or `mods/`, `plugins/SekaiLabChatHints.jar` + `allowed.txt` (Paper/Purpur), `packs/` (served at `/packs/{id}/{file}`), `backups/<world>[_auto]_YYYYMMDD_HHMMSS.zip`, world dir (`<level-name>` + optional `<world>_nether`, `<world>_the_end` on Paper/Purpur; `worlds/<level-name>` on BDS/PNX).
- **WorldLine DAG (`servers/<id>/worldlines/`)**:
  - `graph.json` (`WorldlineGraph`: `serverId`, `activeNodeId`, `nodes[]` with `id`, `parentId`, `divergence`, `snapshotFile`, `sizeBytes`, `playSeconds`, `thumbnailFile`, `x`, `y`). Root node ID: `wl-root`.
  - `snapshots/<nodeId>.zip`: Full ZIP snapshot per branch (nether/end stored under `__sekailab_nether/` & `__sekailab_the_end/` for split-dim Java engines).
  - `thumbs/<nodeId>.png`: Captured from `world_icon`/`icon.png`/`server-icon.png`, pasted image, or pure-Go `.mca`/NBT renderer (`world_map.go`).
- **Portable Containers (`internal/portable/`)**: Streaming 64 KB buffered ZIP archives with root `sekailab.manifest.json` (`FormatVersion: 1`), Zip-Slip/symlink guards, secret/cache/engine-binary exclusion:
  - `.slsf`: Full server (settings, worlds, full `worldlines/` graph+snapshots, mods/plugins, skins; omits secrets/caches/engine binaries). Rewrites `graph.ServerID`, resolves port collisions, auto-adapts `BDS -> PowerNukkitX` on Android.
  - `.slwp`: Dual-compatible Worldline pack: full `worldlines/` metadata + human-readable top-level branch folders (`BuildBranchFolderName`, e.g. `Alpha-Prime/`) with `DIM-1/` & `DIM1/` inline (Aternos/Vanilla/Bedrock drag-and-drop compatible; Paper extra meta under `worldlines/dim_meta/<nodeId>/`). Merges with Y-offset if target already has nodes.
  - `.sltp`: Reusable mod/plugin/config/datapack/pack/skin template (omits worlds, `server.properties`, `eula.txt`, `ops.json`, `SekaiLabChatHints.jar`).

## 7. Build, Test & CI/CD
- **Prerequisite (All Go Builds)**: Build SPA first so `web/dist/` exists for `//go:embed`:
  - `cd frontend && npm ci && npm run build` (Win PowerShell: `npm.cmd run build`).
- **Tests & Static Analysis**:
  - `go vet ./...`
  - `go test -count=1 -timeout 120s ./...` (all 8 tested packages: `addons`, `api`, `config`, `engine`, `network`, `portable`, `storage`, `worlds`).
- **Local Builds**:
  - Windows Desktop + Daemon: `wails build -s -skipbindings -o SekaiLab-MC.exe` ; `go build -ldflags="-s -w" -o build/bin/sekailab-daemon.exe ./cmd/sekailab-daemon`
  - Linux Desktop + Daemons (requires `libgtk-3-dev libwebkit2gtk-4.1-dev pkg-config`): `wails build -s -skipbindings -tags webkit2_41 -o SekaiLab-MC` ; `CGO_ENABLED=0 GOOS=linux GOARCH={amd64,arm64} go build -ldflags="-s -w" -o build/bin/sekailab-daemon-linux-{amd64,arm64} ./cmd/sekailab-daemon`
  - Android Core + APK: `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="-s -w" -o android/app/src/main/jniLibs/arm64-v8a/libsekailab_core.so ./cmd/sekailab-daemon` ; `cd android && gradle :app:assembleRelease --no-daemon`
  - NixOS: `nix run github:mkkurisu/SekaiLab_MC` (`#sekailab-daemon`, `nix develop`). Update `vendorHash`/`npmDepsHash` in `flake.nix` if `go.sum`/`package-lock.json` change.
- **Sidecar Bundling / Download**:
  - Desktop/Linux: downloaded on demand to `<DataDir>/bin/` (`playit`, `pwrp`, `d-pipe`, Temurin JRE).
  - Android CI (`release-and-build.yml:build-android`): fetches latest ARM64 binaries (with pre-release fallback for `mkkurisu/D-Pipe`) and packs into `android/app/src/main/jniLibs/arm64-v8a/` as `libsekailab_core.so`, `libplayit_agent.so`, `libplayit_cli.so`, `libpwrp_cli.so`, `libdpipe.so` (unpacked executable to `nativeLibraryDir` via `useLegacyPackaging = true`).
- **GitHub Actions**:
  - `release-and-build.yml` (push `main`/`v*`, PR, dispatch): `build-frontend` -> parallel `build-windows` (`go test`, Wails, daemon, optional Authenticode via `WINDOWS_CERT_PFX_BASE64`), `build-linux` (Ubuntu 24.04, Wails, amd64/arm64 daemons, `nfpm v2.41.1` `.deb`/`.rpm`/`.tar.gz`), `build-android` (Go `.so` + sidecars + JDK 17 Gradle APK, uses `ANDROID_KEYSTORE_*` secrets or ephemeral fallback keystore) -> `release` job on `v*` tag (downloads only `sekailab-mc-{windows,linux,android}` into `release-files/`, generates `SHA256SUMS.txt` over regular files only, publishes via `softprops/action-gh-release@v2` with `prerelease: ${{ contains(github.ref_name, '-') }}`).
  - `update-nix-flake.yml` (release published / daily `06:00 UTC`): skips cleanly (`exit 0`) if no stable non-prerelease `_amd64.deb` release exists yet; otherwise fetches latest `_amd64.deb`, computes SRI SHA-256, flips `nix/release.json` `useDeb: true`, runs `nix flake update`, opens/updates PR from `auto/nix-flake-update`.

## 8. Known Constraints & Fragile Areas
- **Android `targetSdk = 28` & `useLegacyPackaging = true`**: MUST NOT be raised/disabled; Android 10+ W^X SELinux blocks executing `files/jre/bin/java` and sidecars otherwise.
- **Android Static Go Runtime**: Keep `CGO_ENABLED=0`, `InitTLSRootCAs()`, `InitDNSResolver()`, `ServerForegroundService.kt` CA PEM export (`SSL_CERT_FILE`), and `SEKAILAB_NATIVE_LIB_DIR`. Bionic warnings (`oshi/jna libc.so.6`, `spark libdl.so.2`, `NetherNet`) in MC logs are benign.
- **Windows Process & Exit Handling**: `engine/proc_windows.go` hides console windows (`CREATE_NO_WINDOW`) and uses `taskkill /T /F /PID` for child tree cleanup. `app.go` arms a 12s `os.Exit(0)` watchdog on close to prevent zombie WebView2/MC locks. Keep `SHGetFolderPathW` in `archive_windows.go` (avoids `go vet` `unsafe.Pointer` warnings).
- **Windows Live Data Collision**: Default Windows OS archive is `Documents\SekaiLab_MC`; never place/rename the repo to `Documents\SekaiLab_MC` and never write to `%AppData%\SekaiLab-MC` or `Documents\SekaiLab_MC` in tests (use `t.TempDir()`, `SEKAILAB_DATA_DIR`, `SEKAILAB_ARCHIVE_DIR`).
- **Windows PowerShell 5.1**: No `&&`/`||`; quote paths containing spaces/parentheses (`Minecraft_Server_(Project MSKurisu)`).
- **Licensing & Zero-Bloat Policy**: `GPL-3.0-only` (no GPLv3-incompatible deps; preserve headers/LICENSE). Avoid adding new dependencies to `go.mod`/`package.json` unless requested (updating them also requires updating `flake.nix` hashes).
- **Active Gaps / TODOs**:
  - `SettingsPage.tsx` Update Manager is currently a `"Coming Soon"` (`v0.1.0-dev`) stub; no published GitHub Release or persistent CI Android keystore secrets yet.
  - 4 online skin gallery sources (`SkinMC`, `NeedCoolerShoes`, `MCSkins.top`, `MSkins.net`) rely on regex HTML scraping in `internal/addons/skin_gallery.go` and break if upstream markup changes.
  - `plugins/sekailab-chat-hints/` and `internal/engine/chathints_src/` duplicate chat-hint Java sources; edits require rebuilding `internal/engine/assets/SekaiLabChatHints.jar`.
