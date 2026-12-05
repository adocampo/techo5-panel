package main

import (
	"encoding/binary"
	"fmt"
	"io"
)

// maxMessage is the add-on API's message limit (addonapi.MaxMessage): a 4-byte big-endian length and
// that many bytes of JSON. The wasm host and the add-on speak the same frames the Unix socket carries
// on an Echo, so the same add-on code runs on both; only the stream underneath changes.
const maxMessage = 64 << 10

// writeFrame writes one message: its length, then it.
func writeFrame(w io.Writer, b []byte) error {
	if len(b) > maxMessage {
		return fmt.Errorf("a message of %d bytes is past the 64 KB limit", len(b))
	}
	hdr := make([]byte, 4)
	binary.BigEndian.PutUint32(hdr, uint32(len(b)))
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	_, err := w.Write(b)
	return err
}

// readFrame reads one message. One claiming more than maxMessage is refused without reading it, as
// the daemon hangs up on a flood rather than feeding it.
func readFrame(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > maxMessage {
		return nil, fmt.Errorf("a message claiming %d bytes is past the 64 KB limit", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	return b, nil
}
