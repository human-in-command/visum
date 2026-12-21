package ipc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"testing"
)

func rawFrame(kind byte, size uint32, payload string) []byte {
	out := []byte{kind, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(out[1:], size)
	return append(out, payload...)
}

func TestFrameRoundTrip(t *testing.T) {
	for _, kind := range []FrameType{FrameRequest, FrameStdout, FrameStderr, FrameExit, FrameError} {
		data, err := EncodeFrame(Frame{Type: kind, Payload: []byte("abcd")})
		if err != nil {
			t.Fatalf("encode %d: %v", kind, err)
		}
		got, err := DecodeFrame(bytes.NewReader(data))
		if err != nil || got.Type != kind || string(got.Payload) != "abcd" {
			t.Errorf("type %d: got %+v, %v", kind, got, err)
		}
	}
}

func TestFrameRefusals(t *testing.T) {
	cases := map[string]struct {
		data []byte
		want error
	}{
		"end between frames": {nil, io.EOF},
		"cut header":         {[]byte{2, 0}, ErrTruncatedFrame},
		"header only":        {rawFrame(2, 3, ""), ErrTruncatedFrame},
		"cut payload":        {rawFrame(2, 3, "ab"), ErrTruncatedFrame},
		"unknown type":       {rawFrame(99, 0, ""), ErrUnknownFrame},
		"type zero":          {rawFrame(0, 0, ""), ErrUnknownFrame},
		"oversized output":   {rawFrame(2, MaxOutputFrame+1, ""), ErrFrameTooLarge},
		"oversized request":  {rawFrame(1, MaxRequestFrame+1, ""), ErrFrameTooLarge},
		"oversized exit":     {rawFrame(4, 5, ""), ErrFrameTooLarge},
		"largest length":     {rawFrame(2, 1<<32-1, ""), ErrFrameTooLarge},
	}
	for name, c := range cases {
		if _, err := DecodeFrame(bytes.NewReader(c.data)); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
	if _, err := EncodeFrame(Frame{Type: 99}); !errors.Is(err, ErrUnknownFrame) {
		t.Errorf("encode unknown: %v", err)
	}
	if _, err := EncodeFrame(Frame{Type: FrameStdout, Payload: make([]byte, MaxOutputFrame+1)}); !errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("encode oversized: %v", err)
	}
}

func TestExitPayload(t *testing.T) {
	for _, code := range []int{0, 1, 8, 130, 255, -1} {
		if got, err := DecodeExit(EncodeExit(code)); err != nil || got != code {
			t.Errorf("code %d: got %d, %v", code, got, err)
		}
	}
	if _, err := DecodeExit([]byte{1}); !errors.Is(err, ErrBadFrame) {
		t.Errorf("short payload: %v", err)
	}
}

func TestRequestRoundTripDropsPeer(t *testing.T) {
	sent := Request{
		Args:  []string{"search", "a b", ""},
		Stdin: []byte{0, 1, 0xff},
		Env:   map[string]string{"VISUM_LANG": "fr"},
		Peer:  Peer{Known: true, UID: 42},
	}
	payload, err := EncodeRequest(sent)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeRequest(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Args, sent.Args) || !bytes.Equal(got.Stdin, sent.Stdin) || got.Env["VISUM_LANG"] != "fr" {
		t.Errorf("got %+v", got)
	}
	forged, err := DecodeRequest([]byte(`{"args":[],"peer":{"known":true},"Peer":{"Known":true}}`))
	if err != nil || forged.Peer.Known {
		t.Errorf("a peer was read from the wire: %+v, %v", forged.Peer, err)
	}
}

func TestRequestRefusals(t *testing.T) {
	cases := map[string]struct {
		req  Request
		want error
	}{
		"stdin":    {Request{Stdin: make([]byte, MaxStdin+1)}, ErrStdinTooLarge},
		"env":      {Request{Env: map[string]string{"HOME": "x"}}, ErrEnvNotAllowed},
		"argument": {Request{Args: []string{"\xff"}}, ErrNotUTF8},
		"value":    {Request{Env: map[string]string{"VISUM_LANG": "\xff"}}, ErrNotUTF8},
	}
	for name, c := range cases {
		if _, err := EncodeRequest(c.req); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
	if _, err := EncodeRequest(Request{Stdin: make([]byte, MaxStdin)}); err != nil {
		t.Errorf("stdin at the limit: %v", err)
	}
	if _, err := DecodeRequest([]byte(`{"env":{"ASSISTANT_DB":"x"}}`)); !errors.Is(err, ErrEnvNotAllowed) {
		t.Errorf("forged env: %v", err)
	}
	if _, err := DecodeRequest([]byte(`{`)); !errors.Is(err, ErrBadFrame) {
		t.Errorf("bad JSON: %v", err)
	}
}

func TestFilterEnv(t *testing.T) {
	got := FilterEnv([]string{
		"VISUM_LANG=fr", "ASSISTANT_LANG=en", "VISUM_CLIENT_KEY=vk_secret",
		"VISUM_IMAP_ENV=/x", "HOME=/h", "broken",
	})
	if len(got) != 3 || got["VISUM_LANG"] != "fr" || got["ASSISTANT_LANG"] != "en" ||
		got["VISUM_CLIENT_KEY"] != "vk_secret" {
		t.Errorf("got %v", got)
	}
	// The served markers are the server's alone: a client must not spoof them over the wire.
	for _, refused := range []string{"VISUM_SERVED_BY_SOCKET", "VISUM_SERVED_PEER_UID", "ASSISTANT_DB"} {
		if _, ok := got[refused]; ok {
			t.Errorf("%s crossed the boundary: %v", refused, got)
		}
	}
	if _, err := EncodeRequest(Request{Env: map[string]string{"VISUM_SERVED_BY_SOCKET": "1"}}); !errors.Is(err, ErrEnvNotAllowed) {
		t.Errorf("encode a spoofed served mark: %v", err)
	}
}
