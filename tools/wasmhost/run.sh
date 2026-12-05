#!/bin/sh
# Builds and runs the wasm add-on prototype: the hello-world add-on for wasm, the host for the
# desktop, and the host for Android too — the same source, to show the Android build needs
# nothing beyond what the panel build already does. See docs/addons-android.md.
set -e
cd "$(dirname "$0")"

if ! go version >/dev/null 2>&1; then
	echo "run.sh: go is not on the PATH (or GOROOT is wrong)" >&2
	exit 1
fi

mkdir -p build

echo "==> the add-ons, GOOS=wasip1 GOARCH=wasm"
GOOS=wasip1 GOARCH=wasm go build -o build/hello.wasm ./hello
GOOS=wasip1 GOARCH=wasm go build -o build/memhog.wasm ./memhog

echo "==> the host, for this machine"
go build -o build/wasmhost .

echo "==> the host, for Android arm64 (pure Go, no cgo)"
GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -o build/wasmhost-android-arm64 .

# GOOS=android GOARCH=arm needs external linking, as echod itself does: the panel build already
# builds echod for armeabi-v7a with the NDK's clang (tools/build-apk.sh), and the wasm host would
# ride inside that same build. Nothing new to set up; nothing to build here without the NDK.

echo "==> running the add-on under the host"
out=$(./build/wasmhost -wasm build/hello.wasm -memory-mb 20 -id hello)
echo "$out"
case "$out" in
*"the add-on answered call 1: Hello, world!"*"the add-on exited cleanly"*)
	echo "==> ok: the wasm add-on greeted the daemon, answered a command, and exited" ;;
*)
	echo "run.sh: the run did not end as expected" >&2
	exit 1 ;;
esac

echo "==> the sandbox: an add-on that grows past its memory cap must die on its own"
if ./build/wasmhost -wasm build/memhog.wasm -memory-mb 20 2>build/memhog.log; then
	echo "run.sh: memhog ran cleanly — the cap did not hold" >&2
	cat build/memhog.log >&2
	exit 1
fi
grep -q "exited with" build/memhog.log || {
	echo "run.sh: memhog did not die the way the host reports" >&2
	cat build/memhog.log >&2
	exit 1
}
grep -v "^goroutine\|^runtime\.\|^created by\|^	" build/memhog.log | sed 's/^/    /'
echo "==> ok: the cap held; the host noticed, and nothing else was hurt"
