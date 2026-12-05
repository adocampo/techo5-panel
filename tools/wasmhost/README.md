# wasmhost — running a wasm add-on under a wasm host (prototype)

A prototype for the route argued in [../../docs/addons-android.md](../../docs/addons-android.md):
the Panel runs add-ons compiled to WebAssembly inside `echod`, with [wazero](https://wazero.io) —
a pure-Go runtime, so nothing here needs the NDK, Gradle, or a line of C.

`run.sh` builds everything and checks two things:

```
sh run.sh
```

- **hello** (`hello/`) — a hello-world add-on built with `GOOS=wasip1 GOARCH=wasm`. It speaks the
  add-on API over its stdin and stdout: the same 4-byte-length-plus-JSON frames the Unix socket
  carries on an Echo (`docs/addon-api.md`, Framing). It says `hello`, gets the device's welcome,
  answers a `greet` command with `command.reply`, and exits. The host plays the daemon's half.
- **memhog** (`memhog/`) — shows the sandbox holds: a file the host never preopened cannot be
  opened, and growing past the module's memory cap (its manifest's `memory_mb`) kills the module
  alone. The host reports it; the daemon and the other add-ons are untouched.

The host builds for Android from the same source:

```
GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build .
```

wazero picks its engine at runtime: it compiles wasm to machine code where the platform may map
anonymous executable memory, and runs its interpreter where it may not — which is every Android
app, and every GOOS=android build. The same source is the JIT on a desktop and the interpreter on
a panel; `armeabi-v7a` rides inside echod's own NDK build (GOOS=android/arm needs cgo, as echod
does already).

This is a prototype, not the feature: the real host would live in techo5 (`feature/addons`), feed
the same frames into the daemon's own `pkg/addonapi/serve` server, and get its grants from the
signed catalog. What is missing in techo5 is listed in `COORDINATION-android-addons.md` at the
repo root.
