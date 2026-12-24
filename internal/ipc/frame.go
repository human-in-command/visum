// Each type's maximum size is checked before anything is allocated.

package ipc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

type FrameType byte

// A request goes from the client to the server, the four others the opposite way.
const (
	FrameRequest FrameType = iota + 1
	FrameStdout
	FrameStderr
	FrameExit
	FrameError
)

const (
	MaxOutputFrame = 64 << 10
	// Larger than MaxStdin: the stdin travels in base64, plus arguments and environment.
	MaxRequestFrame = 8 << 20

	exitPayloadSize = 4
	frameHeaderSize = 5
)

var (
	ErrUnknownFrame   = errors.New("ipc: unknown frame type")
	ErrFrameTooLarge  = errors.New("ipc: frame too large")
	ErrTruncatedFrame = errors.New("ipc: truncated frame")
	ErrBadFrame       = errors.New("ipc: malformed frame")
)

type Frame struct {
	Type    FrameType
	Payload []byte
}

func maxPayload(t FrameType) (int, bool) {
	switch t {
	case FrameRequest:
		return MaxRequestFrame, true
	case FrameStdout, FrameStderr, FrameError:
		return MaxOutputFrame, true
	case FrameExit:
		return exitPayloadSize, true
	}
	return 0, false
}

func EncodeFrame(f Frame) ([]byte, error) {
	limit, known := maxPayload(f.Type)
	if !known {
		return nil, fmt.Errorf("%w: %d", ErrUnknownFrame, f.Type)
	}
	if len(f.Payload) > limit {
		return nil, fmt.Errorf("%w: %d bytes, limit %d", ErrFrameTooLarge, len(f.Payload), limit)
	}
	out := make([]byte, frameHeaderSize, frameHeaderSize+len(f.Payload))
	out[0] = byte(f.Type)
	binary.BigEndian.PutUint32(out[1:], uint32(len(f.Payload)))
	return append(out, f.Payload...), nil
}

// io.EOF between two frames, ErrTruncatedFrame inside one.
func DecodeFrame(r io.Reader) (Frame, error) {
	var header [frameHeaderSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return Frame{}, ErrTruncatedFrame
		}
		return Frame{}, err
	}
	kind := FrameType(header[0])
	limit, known := maxPayload(kind)
	if !known {
		return Frame{}, fmt.Errorf("%w: %d", ErrUnknownFrame, kind)
	}
	size := binary.BigEndian.Uint32(header[1:])
	if uint64(size) > uint64(limit) {
		return Frame{}, fmt.Errorf("%w: %d bytes, limit %d", ErrFrameTooLarge, size, limit)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return Frame{}, ErrTruncatedFrame
		}
		return Frame{}, err
	}
	return Frame{Type: kind, Payload: payload}, nil
}

func EncodeExit(code int) []byte {
	out := make([]byte, exitPayloadSize)
	binary.BigEndian.PutUint32(out, uint32(int32(code)))
	return out
}

func DecodeExit(payload []byte) (int, error) {
	if len(payload) != exitPayloadSize {
		return 0, fmt.Errorf("%w: exit payload of %d bytes", ErrBadFrame, len(payload))
	}
	return int(int32(binary.BigEndian.Uint32(payload))), nil
}
