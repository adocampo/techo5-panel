// Command wasmhost runs a TECHO5 add-on compiled to WebAssembly and speaks the add-on API to it
// over the module's stdin and stdout, with the same frames the Unix socket carries on an Echo:
// a 4-byte big-endian length and that many bytes of JSON (docs/addon-api.md, Framing).
//
// It is a prototype for running add-ons on the TECHO5 Panel, where Android does not let the app
// run a program it downloaded (docs/addons-android.md). The same source builds for the desktop
// and for Android (GOOS=android): wazero is pure Go, and where the platform cannot map executable
// memory for its compiler — an Android app cannot — it runs its interpreter instead, chosen at
// runtime. This build has no device behind it: it plays the daemon's half itself, greeting the
// add-on's hello, sending one command, and printing its reply, so the whole seam can be checked
// without a tablet. The real host would hand the same frames to the daemon's own serve.Server.
//
// The add-on's memory is capped at -memory-mb, as its manifest's memory_mb promises on an Echo.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

func main() {
	wasmPath := flag.String("wasm", "build/hello.wasm", "the add-on's .wasm to run")
	id := flag.String("id", "hello", "the add-on's id, as its catalog entry names it")
	memoryMB := flag.Int("memory-mb", 20, "the add-on's memory cap, its manifest's memory_mb")
	flag.Parse()
	if err := run(*wasmPath, *id, *memoryMB); err != nil {
		fmt.Fprintln(os.Stderr, "wasmhost:", err)
		os.Exit(1)
	}
}

func run(wasmPath, id string, memoryMB int) error {
	code, err := os.ReadFile(wasmPath)
	if err != nil {
		return err
	}

	// The engine is wazero's own choice: it compiles to machine code where the platform lets a
	// process map anonymous executable memory, and interprets where it does not. GOOS=android is
	// not a compiler platform (wazero's internal/platform), so on a panel the same binary runs
	// the interpreter — no executable memory, and the same story on arm64 and armeabi-v7a.
	fmt.Printf("wasmhost: %s/%s, memory cap %d MB\n", runtime.GOOS, runtime.GOARCH, memoryMB)

	pages := uint32(memoryMB) * 1024 / 64 // wasm pages are 64 KiB
	if pages < 2 {
		pages = 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().
		WithMemoryLimitPages(pages).
		WithCloseOnContextDone(true))
	defer r.Close(ctx)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r); err != nil {
		return fmt.Errorf("making wasi: %w", err)
	}

	// The add-on's stdin and stdout are the API. Its stderr is its log, as on an Echo.
	inR, inW := io.Pipe()   // host → add-on
	outR, outW := io.Pipe() // add-on → host

	// The daemon's half runs beside the module: _start does not return until the add-on is done,
	// and the add-on is waiting for hello's answer before it is done with anything.
	talkErr := make(chan error, 1)
	go func() {
		talkErr <- talk(inW, outR, id)
		inW.Close()
	}()

	_, err = r.InstantiateWithConfig(ctx, code, wazero.NewModuleConfig().
		WithName(id).
		WithStartFunctions("_start").
		WithStdin(inR).
		WithStdout(outW).
		WithStderr(os.Stderr).
		WithArgs(id).
		WithEnv("TECHO5_ADDON_STDIO", "1"))
	outW.Close()
	if err != nil {
		if exitErr, ok := err.(*sys.ExitError); ok && exitErr.ExitCode() != 0 {
			return fmt.Errorf("the add-on exited with %d", exitErr.ExitCode())
		}
		if _, ok := err.(*sys.ExitError); !ok {
			return fmt.Errorf("running the add-on: %w", err)
		}
	}
	if err := <-talkErr; err != nil {
		return err
	}
	fmt.Println("wasmhost: the add-on exited cleanly")
	return nil
}

// talk is the daemon's half of one connection: hello, one command, its reply. The frames and the
// checks are the serve.Server's, in miniature: the first request must be hello, every message is
// read strictly (a key it does not know refuses the message), and the reply answers the call.
func talk(to io.Writer, from io.Reader, id string) error {
	var req request
	if err := readStrict(from, &req); err != nil {
		return fmt.Errorf("the first message: %w", err)
	}
	if req.Op != "hello" {
		return fmt.Errorf("the first request was %q, not hello", req.Op)
	}
	var hello struct {
		API int `json:"api"`
	}
	if err := json.Unmarshal(req.Args, &hello); err != nil {
		return fmt.Errorf("hello's args: %w", err)
	}
	welcome := map[string]any{
		"api":          1,
		"addon":        id,
		"capabilities": []string{"commands", "speak"},
		"device": map[string]any{
			"family": "panel", "board": "android", "width": 0, "height": 0,
			"language": "en", "version": "prototype",
		},
	}
	result, err := json.Marshal(welcome)
	if err != nil {
		return err
	}
	if err := say(to, response{ID: req.ID, OK: true, Result: result}); err != nil {
		return err
	}
	fmt.Printf("wasmhost: hello from the add-on, api level %d\n", hello.API)

	// Home Assistant called the add-on's greet command; the daemon passes it on and waits.
	data := json.RawMessage(`{"call": 1, "command": "greet", "args": {"name": "world"}, "from": "action"}`)
	if err := say(to, event{Event: "command", Data: data}); err != nil {
		return err
	}
	fmt.Println("wasmhost: sent the command greet {name: world}")

	var reply request
	if err := readStrict(from, &reply); err != nil {
		return fmt.Errorf("the answer to the command: %w", err)
	}
	if reply.Op != "command.reply" {
		return fmt.Errorf("the add-on sent %q, not command.reply", reply.Op)
	}
	var cr struct {
		Call uint64 `json:"call"`
		OK   bool   `json:"ok"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(reply.Args, &cr); err != nil {
		return fmt.Errorf("command.reply's args: %w", err)
	}
	if err := say(to, response{ID: reply.ID, OK: true}); err != nil {
		return err
	}
	fmt.Printf("wasmhost: the add-on answered call %d: %s\n", cr.Call, cr.Text)
	return nil
}

// The add-on API's message shapes, as addonapi defines them.

type request struct {
	ID   uint64          `json:"id"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args,omitempty"`
}

type response struct {
	ID     uint64          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *apiError       `json:"error,omitempty"`
}

type event struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data,omitempty"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// say writes one message as a frame.
func say(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFrame(w, b)
}

// readStrict reads one frame and reads it strictly, as the daemon does: a key it does not know,
// or anything after the value, refuses the message.
func readStrict(r io.Reader, v any) error {
	b, err := readFrame(r)
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return fmt.Errorf("data after the message")
	}
	return nil
}
