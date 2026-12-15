# COORDINATION — add-ons on the Panel (android addons)

From: the Panel lane (worktree `panel-addons`, branch `panel-addons`, 2026-12-05).
For: techo5 core (the wasm host, catalog, setup page) and techo5-addons (artifacts).
Analysis and evidence: `docs/addons-android.md`; prototype: `tools/wasmhost/` (`sh run.sh`).

**Recommendation in one line:** run add-ons compiled to wasip1 wasm inside echod under wazero
(pure Go — no NDK, no Gradle change), speaking the existing addonapi frames over stdin/stdout;
the catalog gains a `wasm` artifact kind under a new `requires` feature (`wasm1`).

## What techo5 (core) needs — nothing here is touched by this repo

1. **`pkg/addonapi`: a stdio constructor.** `Client` already rides any `net.Conn`; add
   `New(ctx, conn)` (or `NewRW(ctx, io.ReadWriter)` wrapped) and have `Dial` fall back to it when
   `TECHO5_ADDON_STDIO=1` and `TECHO5_ADDON_API` is unset. Frames are unchanged.
2. **`feature/addons`: a wasm host for the panel build.** Replace the `Here = false` dead end
   (here_panel.go) with a wasm-backed path: same catalog fetch, sha256 checks, install/update
   dance, settings, log file, restart backoff; the exec step becomes "instantiate the module with
   wazero" — memory cap from `memory_mb` (`MemoryLimitPages`), no filesystem preopens, env
   `TECHO5_ADDON_STDIO=1`, stdin/stdout bridged into `pkg/addonapi/serve`.
   - `serve.Server` needs its UID check adapted for the panel: the peer is the host itself
     (one app UID), so identity comes from which module the supervisor started. A grant flag or
     a `ServePipe(grant, io.ReadWriter)` entry point is enough; the Linux path keeps SO_PEERCRED.
   - wazero picks interpreter on GOOS=android automatically (no executable memory in apps);
     nothing to configure. `GOOS=android GOARCH=arm` rides echod's existing NDK build (cgo, as
     echod already is).
   - `Supported()` on the panel: true for API-only add-ons; versions whose catalog entry needs
     root, listening ports (`ports` non-empty), or `panel1` stay grayed out with the reason.
3. **Catalog format:** a `wasm` key beside `arm`/`arm64` in a version's `binaries` (pinned by
   sha256 + size like any artifact), gated by `"requires": ["wasm1"]` so older devices skip the
   version. `mkcatalog -manifest` learns to check it (a wasm build may be listed alone or beside
   the ELFs). Signing is untouched: same key, same text, same expiry.
4. **Setup page:** the Panel's Add-ons card returns (the `web_addons_not_on_panel` line goes),
   fed by the wasm-backed manager. Consent lines unchanged — capabilities mean the same thing.

## What techo5-addons needs

- A `wasm` build per add-on that fits: Go add-ons are `GOOS=wasip1 GOARCH=wasm` rebuilds plus the
  stdio transport (one line once addonapi grows the constructor). First candidate: **techo5-vass**
  (Go, API-only, already tested against the fake daemon). Add-ons that listen on ports (plex,
  netbird) stay Show-only; the Panel grays them out with the reason, as it does root add-ons.
- **Verified 2026-12-15**: techo5-vass 0.1.5 compiles with `GOOS=wasip1 GOARCH=wasm` unchanged
  (13.7 MB vs 10.5 MB arm64), and home faces (`face1`) are API-only too — the daemon draws their
  looks — so they ride the same path. Details in `docs/addons-android.md`, "Re-verified 2026-12-15".

## What this repo (techo5-panel) needs

- Nothing in the APK build: wazero is pure Go and rides echod's existing `go build`. When core
  lands, the app changes at most a string (the setup-page line becomes the card — daemon-side).
- The prototype in `tools/wasmhost/` is the reference for the bridge (frames, stdio, memory cap);
  it retires when the real host ships.

## Evidence the recommendation rests on (verified 2026-12-05)

- Android 10+ blocks `execve` of downloaded files for targetSdk ≥ 29 (SELinux `execute_no_trans`
  on `app_data_file`) but keeps `dlopen` (`execute`) — so `.so` plugins are *possible* and were
  evaluated and rejected: same address space as echod, no memory cap, crash kills the daemon
  (docs/addons-android.md, option b).
- wazero's compiler is not enabled for GOOS=android (`internal/platform`), so the interpreter is
  automatic on panels — no anonymous executable memory, which Android apps cannot map anyway.
- Prototype on desktop: hello-world wasm add-on completes hello → command → command.reply with
  the real strict framing; a second module cannot open files and is OOM-killed at its 20 MB cap
  while the host survives. `GOOS=android GOARCH=arm64 CGO_ENABLED=0` builds the host unchanged.
