// Command hello is a hello-world TECHO5 add-on for the wasm host prototype. It is built with
// GOOS=wasip1 GOARCH=wasm and speaks the add-on API over its stdin and stdout: the same frames,
// the same hello, the same command.reply an add-on sends over the Unix socket on an Echo. Its log
// goes to stderr, as an add-on's does there.
//
// It uses only the standard library, as pkg/addonapi does: what an add-on runs is what was looked
// over, and nothing else comes along.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

const maxMessage = 64 << 10

func main() {
	// hello, the first request on every connection.
	if err := send(map[string]any{"id": 1, "op": "hello", "args": map[string]any{"api": 1}}); err != nil {
		fail("sending hello", err)
	}
	var resp struct {
		ID     uint64 `json:"id"`
		OK     bool   `json:"ok"`
		Result struct {
			API          int      `json:"api"`
			Addon        string   `json:"addon"`
			Capabilities []string `json:"capabilities"`
			Device       struct {
				Family   string `json:"family"`
				Board    string `json:"board"`
				Width    int    `json:"width"`
				Height   int    `json:"height"`
				Language string `json:"language"`
				Version  string `json:"version"`
			} `json:"device"`
		} `json:"result"`
	}
	if err := recv(&resp); err != nil {
		fail("reading hello's answer", err)
	}
	if !resp.OK {
		fail("hello was refused", fmt.Errorf("the device refused hello"))
	}
	fmt.Fprintf(os.Stderr, "hello add-on: greeted the device (family %s, %v)\n",
		resp.Result.Device.Family, resp.Result.Capabilities)

	// The device sends a command when Home Assistant calls it; answer it with command.reply.
	var evt struct {
		Event string `json:"event"`
		Data  struct {
			Call    uint64         `json:"call"`
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
			From    string         `json:"from"`
		} `json:"data"`
	}
	if err := recv(&evt); err != nil {
		fail("reading the event", err)
	}
	if evt.Event != "command" || evt.Data.Command != "greet" {
		fail("the event", fmt.Errorf("wanted a command greet, got %s", evt.Event))
	}
	name, _ := evt.Data.Args["name"].(string)
	fmt.Fprintf(os.Stderr, "hello add-on: greet asked for %q\n", name)

	text := "Hello, " + name + "!"
	if err := send(map[string]any{"id": 2, "op": "command.reply", "args": map[string]any{
		"call": evt.Data.Call, "ok": true, "text": text,
	}}); err != nil {
		fail("sending command.reply", err)
	}
	var ack struct {
		ID uint64 `json:"id"`
		OK bool   `json:"ok"`
	}
	if err := recv(&ack); err != nil {
		fail("reading command.reply's answer", err)
	}
	if !ack.OK {
		fail("command.reply was refused", fmt.Errorf("the device refused the reply"))
	}
	fmt.Fprintf(os.Stderr, "hello add-on: answered the command and is done\n")
}

// send writes one message: a 4-byte big-endian length and the JSON, as addonapi frames a socket.
func send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > maxMessage {
		return fmt.Errorf("a message of %d bytes is past the 64 KB limit", len(b))
	}
	hdr := make([]byte, 4)
	binary.BigEndian.PutUint32(hdr, uint32(len(b)))
	if _, err := os.Stdout.Write(hdr); err != nil {
		return err
	}
	_, err = os.Stdout.Write(b)
	return err
}

// recv reads one message and reads it strictly: a key the reader does not know refuses it, as
// the daemon reads an add-on's messages.
func recv(v any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(os.Stdin, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > maxMessage {
		return fmt.Errorf("a message claiming %d bytes is past the 64 KB limit", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(os.Stdin, b); err != nil {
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

func fail(what string, err error) {
	fmt.Fprintf(os.Stderr, "hello add-on: %s: %v\n", what, err)
	os.Exit(1)
}
