# Add-ons on the TECHO5 Panel

**Status: research.** How the Panel — an Android app with no root — could run TECHO5 add-ons, which
today run only on the Echo builds. The conclusion, argued below and prototyped in
[`tools/wasmhost/`](../tools/wasmhost/): **run add-ons compiled to WebAssembly inside `echod`, under
[wazero](https://wazero.io), talking the existing add-on API over stdio pipes.** The catalog's
signature and sha256 model carries over untouched; what has to change lives in techo5 and is
proposed in `COORDINATION-android-addons.md` at this repo's root.

## Why add-ons do not run on the Panel today

On an Echo, `echod` runs as root and the add-on system leans on that hard
([techo5 `docs/setup.md`, Add-ons](https://github.com/HuskerMinion/techo5/blob/main/docs/setup.md#add-ons)):
each add-on is a downloaded static binary, started as a user of its own, kept out of TECHO5's files
by the kernel (per-add-on UIDs, `no_new_privs`, bounded address space), firewalled to its declared
ports, watched for memory and writes, and granted the API socket it may talk to — whose identity
check is the kernel's `SO_PEERCRED`, the user at the other end of the socket.

On the Panel none of that exists. The app targets Android 34 and runs as one ordinary app UID, and
Android 10 and later take the two abilities the Echo model rests on:

- **No exec of downloaded files.** For an app targeting API 29 or later, SELinux denies
  `execute_no_trans` on `app_data_file`: `execve()` of anything the app downloaded fails
  (`untrusted_app` vs `untrusted_app_27`, the domain apps targeting ≤ 28 still get). This is why
  `feature/addons` is `Here = false` on the panel build and the setup page shows a line instead of
  the card. Note what the app *does* keep: it may exec and `dlopen()` files extracted from its own
  APK — that is how `PanelService` starts `echod` itself, from `nativeLibraryDir/libechod.so`.
- **No root, so no isolation even if it could exec.** There are no per-add-on users, no iptables,
  no cgroups, no `/run`. Anything an add-on could run as — the app's own UID — could read the
  app's whole data folder: Home Assistant's token, the ESPHome static key, every add-on's saved
  settings including secrets. The consent warning ("access to its microphones, speaker, network
  and your Home Assistant connection") would be an understatement.

So the Panel cannot copy the Echo's containment; it has to get containment from somewhere else.
**That somewhere else is the runtime that executes the add-on.** Whatever runs an add-on must
isolate it by construction, because the OS will not.

## What the add-on API asks of a runtime

From techo5's `docs/addon-api.md` and `pkg/addonapi`:

- **Transport**: a byte stream with length-prefixed JSON frames (4-byte big-endian length, ≤ 64 KB,
  read strictly). The framing is independent of the socket; `addonapi.WriteFrame/ReadFrame` take
  any `io.Writer`/`io.Reader`.
- **Identity**: on an Echo the daemon learns *which* add-on is talking from the peer's UID. On the
  Panel every process shares one UID, so identity must come from who started the stream: the
  daemon itself, launching the add-on, knows its id directly. A runtime that runs the add-on
  in-process and gives it exactly one stream makes the identity question stronger than the UID
  check, not weaker — there is nothing else the add-on can connect to.
- **Capabilities, settings, limits**: all daemon-side (`serve.Server`), unchanged by any option
  here. Settings live in the daemon's folder; rate limits, consent lines, catalog pinning — same.
- **What add-ons actually do**: answer commands, keep entities fresh, speak, set timers, hold the
  screen, show scenes (the daemon draws them), read/call a fixed list of Home Assistant things.
  This is event-driven glue code, not compute. A few add-ons (plex, netbird) also *listen* on
  network ports — see the fit table; that is the one shape wasm cannot express today.

## The options

### a) WASM in-process: `echod` embeds wazero; add-ons ship as `.wasm`

[wazero](https://wazero.io) is a WebAssembly runtime in pure Go — no cgo, no C library, no NDK
flag to set. Add-ons compile to `wasm32` with wasi (`GOOS=wasip1 GOARCH=wasm` for Go add-ons,
wasi-sdk for C/Rust/Zig). The host runs each add-on as a wasm module inside `echod`, wired to the
API by pipes: the module's stdin/stdout carry the very frames the Unix socket carries on an Echo,
and the daemon-side bridge feeds them to the same `serve.Server` machinery that answers them
there. `TECHO5_ADDON_API` has no socket to name on Android; a `TECHO5_ADDON_STDIO=1` tells the
client its stream is stdin/stdout instead.

Fit with the protocol is the best of the four: the API was already transport-shaped, and the
identity model becomes "the module the daemon started", which a sandboxed module cannot spoof
(it has no filesystem and no sockets unless the host hands them over). The signature story is
unchanged: the catalog pins each artifact's sha256 and signs the catalog with the release key; a
`.wasm` is pinned exactly as an `arm` binary is. One wasm build even serves every device — it is
not ABI-specific — though keeping the Echo's native builds beside it is fine.

Isolation is where it wins, because it is the only option that has any:

- **Memory**: wasm linear memory is capped at instantiation (`MemoryLimitPages`), so the
  manifest's `memory_mb` becomes a hard cap the add-on cannot exceed — closer to the Echo's
  address-space limit than anything else the Panel can do. The prototype shows a module that
  tries to grow past its cap dying alone while the host reports it.
- **No host access**: no files, no sockets, no clocks beyond what wasi gives, and the host chooses
  what wasi preopens (nothing, by default). The module cannot read the app's data folder, other
  add-ons' settings, or the Home Assistant token — the failure mode every other option has.
- **Crash containment**: a wasm trap or OOM kills the module, not `echod`. The supervisor restarts
  it with the same backoff the Echo's uses.
- **CPU**: each module runs on its own goroutine; a spinning add-on costs one core, not the daemon.
  Context deadlines close a wedged module (`WithCloseOnContextDone`); wazero also has fuel
  metering (experimental) if a hard instruction budget is ever wanted.

The Android catch, and why it is fine: wazero's JIT needs anonymous executable memory, which no
Android app may map (W^X; ART and V8 get an exception through a memfd trick wazero does not use).
But wazero does not treat GOOS=android as a compiler platform at all — it falls back to its
**interpreter** automatically (`internal/platform`: the compiler list is linux/darwin/freebsd/
netbsd/windows/dragonfly/solaris/illumos, not android). Same source, same code path: JIT on a
desktop, interpreter on every panel, arm64 and armeabi-v7a alike. Interpreter speed is a fraction
of native — for event-driven add-on glue (answer a command, tick an entity) it is invisible; a
compute-heavy add-on was never the use case, and on an Echo it would still be native.

Effort: the host is a few hundred lines of Go in techo5 (`feature/addons`), riding the existing
panel build untouched — no Gradle, no NDK change, no new toolchain. `go get` adds ~4–5 MB to
`libechod.so`. The catalog gains a wasm artifact kind (a `requires` feature, say `wasm1`, and a
`wasm` key beside `arm`/`arm64` in `binaries`), `mkcatalog` learns it, and the Panel's setup page
gets its Add-ons card back, fed by the same install/update machinery with the exec step replaced
by "instantiate". Authors: a Go add-on is a rebuild (`GOOS=wasip1`) plus the stdio transport;
nothing else in its code changes.

### b) Signed native libraries: download `.so`, `dlopen` it, call through a shim

The one fact that makes this option worth arguing against carefully: **Android's ban is on `exec`,
not on `dlopen`.** `untrusted_app` keeps `execute` on `app_data_file` and only loses
`execute_no_trans` — so a Panel app *can* `System.load()` / `dlopen()` a downloaded, sha256-pinned
`.so` and call into it. (The AOSP commit message is explicit: "dlopen() on files in an app's home
directory continues to work".)

And that is where the good news ends.

- **Zero isolation.** The `.so` runs inside `echod`'s process with full read/write to its memory:
  the Home Assistant token, the ESPHome key, every other add-on's secrets, the daemon's own
  state. A malicious or buggy plugin is the daemon. There is no memory cap, and a segfault in the
  add-on takes the whole device down — wake word, Home Assistant, alarms and all. The Echo model
  (per-add-on user, bounded address space) has no analogue here; this option is strictly weaker
  than the Echo's, and the consent screen would have to say so.
- **It does not save the catalog either.** Today's add-ons are standalone executables; a `.so`
  plugin needs a defined C ABI (entry point, callback vtable, threading rules) that no existing
  add-on implements. So the ecosystem pays a porting cost *and* gets worse isolation than wasm.
  Per-ABI builds (arm + arm64) where wasm needs one.
- **Plumbing**: a cgo shim (`dlopen`/`dlsym`) in echod — the NDK clang is already in the build —
  plus linker-namespace care (the `.so` must be self-contained or carry its deps beside it via
  `$ORIGIN` runpaths).

Verdict: technically possible, strategically wrong. It buys nothing over wasm (both need new
artifacts) and forfeits every isolation property the project promises.

### c) Embedded interpreter: add-ons as scripts (Lua, JavaScript)

Embed a pure-Go interpreter — gopher-lua, or goja for JavaScript — and let add-ons be scripts
that call API functions the host binds. This is the same in-process shape as wasm, minus the
sandbox quality and the language freedom:

- **Language capture**: every add-on must be rewritten in that one language. Existing Go add-ons
  (the picker, plex's companions, most of the catalog's style) port only by rewrite. WASM keeps
  "compile what you wrote" — Go, C, Rust, Zig, and yes, Lua too if someone wants it *as* a wasm
  module.
- **Memory**: goja has a soft memory limit (`SetMemoryLimit`); gopher-lua has none. Neither is
  wasm's hard linear-memory cap.
- **CPU**: both are single-threaded per VM and interruptible from the host (goja's
  `Interrupt`, gopher-lua's hooks) — comparable to wasm's deadlines.
- **Effort**: similar host plumbing to wasm (pipes → serve bridge), plus a binding layer per
  capability instead of one transport. Slightly less than wasm if the catalog were greenfield in
  that language; it is not.

Verdict: a reasonable fallback if wasm ever proves awkward on a device, not a first choice.

### d) The other ways people get around Android's ban

- **`/system/bin/linker64 <downloaded-elf>`**: the system linker will exec a downloaded ELF for
  the app (`untrusted_app_all` has `execute_no_trans` on `system_linker_exec` since Android 10),
  so today's catalog binaries *could* run as child processes, unmodified. It is a known W^X
  loophole (Termux circles use it), it is exactly the kind of thing Google closes without notice,
  and it inherits the same-UID problem in its worst form: the add-on is a plain process as the app,
  reading the app's whole data folder, with no user separation, no firewall, no memory watch. The
  signed catalog would be signing promises the runtime cannot keep. Not shippable.
- **targetSdk 28**: apps targeting ≤ 28 keep exec and dlopen (the `untrusted_app_27` domain —
  Termux's standing exception). It would restore exec, but the Panel targets 34 for its whole
  modern behavior, and the isolation gap (one UID, no root) is untouched. Trading the app's
  future for a loophole's present.
- **Add-ons as plugin APKs**: files from an APK's `nativeLibraryDir` are executable, so each
  add-on could ship as a small APK the owner installs beside the Panel (the only Play-compliant
  binary route). The UX is a package-manager install per add-on, outside the setup page's consent
  flow. Mentioned for completeness.
- **Dex/JAR plugins via `DexClassLoader`**: loading dex from the data dir is allowed, but echod
  is Go — every call would round-trip JNI into the app's JVM, add-ons would be Java/Kotlin, and
  the loaded code has the app's whole world through reflection. Same-UID exposure again, plus
  the worst protocol fit.

## The table

| | a) wasm/wazero | b) `.so` dlopen | c) Lua/JS | d) linker-exec |
|---|---|---|---|---|
| Runs on Android 10+, targetSdk 34 | yes (interpreter) | yes (dlopen allowed) | yes | yes (today; loophole) |
| Protocol fit (frames, identity) | **best**: stdio frames, identity = the module the daemon started | by convention only | by convention only | socket works, identity meaningless (one UID) |
| Catalog / sha256 / signing | unchanged (new artifact kind) | unchanged (new artifact kind) | unchanged (new artifact kind) | unchanged (runs today's files) |
| Memory cap (`memory_mb`) | **hard** (linear memory) | none | soft / none | none |
| Can read daemon memory / app data | **no** (sandbox) | yes — all of it | no FS unless bound; heap shared | yes — all of it (same UID) |
| Add-on crash takes down echod? | no | **yes** | no | no (child process) |
| Add-on languages | anything that builds wasm (Go: rebuild) | C ABI, per-ABI | one script language | unchanged (ELF) |
| Listening-port add-ons (plex, netbird) | no (no sockets in wasip1) — stay Show-only | yes | no | yes |
| CPU control | deadlines + fuel (experimental) | none | VM hooks | none |
| Build effort (no Gradle, NDK as-is) | **pure Go, zero build change** | cgo shim + ABI spec | pure Go + bindings | small, but fragile |
| Binary size | +4–5 MB | ~0 | +2–6 MB | ~0 |

## Recommendation

**Option (a): wazero in `echod`, add-ons as wasip1 wasm, API over stdio.**

It is the only option that gives the Panel anything like the Echo's containment story, and it is
the cheapest to build: pure Go riding the existing panel build, the existing `serve.Server`
answering the existing frames, the existing signed catalog pinning the new artifact kind. The
honest costs: add-on authors publish a wasm build beside their ELF ones (for Go add-ons, a
rebuild plus one line for the stdio transport); interpreter speed means wasm is for glue, not
compute; and port-listening add-ons (plex, netbird) stay Show-only, because wasip1 has no
listeners — the Panel's card should gray them out the way it grays out root add-ons.

What has to happen, and where:

- **techo5 (core)** — the wasm host as a panel feature (`feature/addons`, replacing the
  `Here = false` dead end with a wasm-backed `Supported()`), the `addonapi` stdio constructor,
  the catalog's `wasm1` feature and `wasm` artifact key, `mkcatalog` checks, and the Panel's
  Add-ons card. Proposed as one line in techo5's `INBOX-orchestrator.md`; details in
  `COORDINATION-android-addons.md` here.
- **techo5-addons (catalog)** — a `wasm` build per listed add-on that can have one; the picker
  (techo5-vass) is the natural first candidate: it is Go, it is API-only, it already runs against
  the fake daemon.
- **This repo** — the prototype below; when core lands, nothing in the APK build changes.

## The prototype

[`tools/wasmhost/`](../tools/wasmhost/) — run `sh run.sh`. It builds a hello-world add-on
(`GOOS=wasip1 GOARCH=wasm`), builds the host for the desktop and for `GOOS=android GOARCH=arm64`
from the same source (no cgo), and shows:

```
wasmhost: linux/amd64, memory cap 20 MB
wasmhost: hello from the add-on, api level 1
hello add-on: greeted the device (family panel, [commands speak])
wasmhost: sent the command greet {name: world}
hello add-on: greet asked for "world"
wasmhost: the add-on answered call 1: Hello, world!
hello add-on: answered the command and is done
wasmhost: the add-on exited cleanly
```

— the real framing (strict JSON, unknown keys refused: the first build of the add-on was caught
by exactly that check), the real `hello`/`command`/`command.reply` shapes, and a second module
(`memhog`) that fails to open a file it was not given and then dies trying to grow past its
20 MB cap, alone:

```
memhog: /etc/passwd is refused (open /etc/passwd: Bad file number), as it should be
memhog: trying to grow past the cap now
runtime: out of memory: cannot allocate 104857600-byte block (393216 in use)
wasmhost: the add-on exited with 2
```

What the prototype deliberately does not have: the real `serve.Server` behind the bridge (the
mini-daemon stands in for it), the catalog and install flow, and the setup-page card. Those are
core work, and they are the same work whether the runtime is wasm or anything else.

## Open questions

- **Interpreter performance on the oldest panels** (Fire HD 8, Portal 2): measure a scene-patching
  add-on end to end before promising the screen capability on every device; gray it out per device
  if needed, the way Dots are grayed out for `screen`.
- **Fuel vs deadlines**: deadlines close a wedged module but only at call boundaries; if a
  long-running wasm loop ever starves its goroutine's core in practice, turn on wazero's fuel
  metering per request.
- **`screen.hold` and volume-button release on tablets**: the daemon side is unchanged, but the
  Panel's buttons are the tablet's; check the hold-release gesture on each supported tablet before
  offering the capability there.
- **One process or two**: the host could live in a second process (a child exec'd from
  nativeLibraryDir, like echod itself) so an interpreter bug cannot corrupt the daemon's heap.
  The wasm sandbox already contains add-ons; this is belt-and-braces for wazero itself. Cheap to
  do later; not needed to start.

## Re-verified 2026-12-15, and a real add-on compiles

Nothing in techo5 has moved since the first pass: `feature/addons` is still `Here = false` on the
panel build and the setup page still shows the `web_addons_not_on_panel` line. Against the core as
of `c8676d15`, on go1.27.5 and wazero v1.12.0:

- The prototype (`tools/wasmhost`, `sh run.sh`) passes again end to end: the hello add-on completes
  hello → command → command.reply with the real strict framing, `memhog` is refused its file open
  and dies alone at its 20 MB cap while the host survives, and the host builds for
  `GOOS=android GOARCH=arm64` in pure Go, no cgo.
- The interpreter claim checked against wazero's source: `internal/platform.CompilerSupports`'s
  platform list is linux/darwin/freebsd/netbsd/windows/dragonfly/solaris/illumos — android is not
  in it, so panels get the interpreter with no configuration.
- **A real published add-on compiles unchanged**: techo5-vass 0.1.5 (the Video Assistant Picker)
  builds with `GOOS=wasip1 GOARCH=wasm` as it stands — 13.7 MB against 10.5 MB for its arm64
  native build — and its `addon.json` asks for no root and no ports (`root: false`, `ports: []`,
  capabilities commands/settings/screen/screen.full/keepawake, `memory_mb: 25`). It is the natural
  first wasm artifact: API-only glue, already tested against the fake daemon. What it cannot do
  until core grows the stdio constructor is reach the API: `addonapi.Dial` hardcodes the unix
  socket, which is exactly the one line the proposal adds.
- **Home faces (`face1`) ride the same path**: `screen.face` add-ons are API-only — the daemon
  draws the looks the add-on sends — and the Panel has a screen, so a face add-on is as wasm-fit
  as the picker. The open question for faces is interpreter speed on the oldest panels, which is
  the scene-patching measurement already listed above.
