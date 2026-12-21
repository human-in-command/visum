// The wire format: a frame is a 1-byte type, a 4-byte big-endian payload length and the payload. Each type has
// its own maximum size, checked before anything is allocated; unknown types and truncated frames are refused.

package ipc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// FrameType says what the payload of a frame holds.
type FrameType byte

// The frame types. A request goes from the client to the server, the four others the opposite way.
const (
	FrameRequest FrameType = iota + 1
	FrameStdout
	FrameStderr
	FrameExit
	FrameError
)

// Size limits of a payload, by frame type.
const (
	// MaxOutputFrame bounds a stdout, stderr or error frame; longer output is split across frames.
	MaxOutputFrame = 64 << 10
	// MaxRequestFrame bounds an encoded request: MaxStdin in base64, plus arguments and environment.
	MaxRequestFrame = 8 << 20

	exitPayloadSize = 4
	frameHeaderSize = 5
)

// Refusals of the frame codec.
var (
	ErrUnknownFrame   = errors.New("ipc: unknown frame type")
	ErrFrameTooLarge  = errors.New("ipc: frame too large")
	ErrTruncatedFrame = errors.New("ipc: truncated frame")
	ErrBadFrame       = errors.New("ipc: malformed frame")
)

// Frame is one decoded frame.
type Frame struct {
	Type    FrameType
	Payload []byte
}

// maxPayload is the size limit of a frame type, ok=false when the type is unknown.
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

// EncodeFrame renders a frame as its wire bytes.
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

// DecodeFrame reads the next frame of r. It answers io.EOF when r ends between two frames and
// ErrTruncatedFrame when it ends inside one.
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

// EncodeExit is the payload of an exit frame.
func EncodeExit(code int) []byte {
	out := make([]byte, exitPayloadSize)
	binary.BigEndian.PutUint32(out, uint32(int32(code)))
	return out
}

// DecodeExit reads the exit code of an exit frame's payload.
func DecodeExit(payload []byte) (int, error) {
	if len(payload) != exitPayloadSize {
		return 0, fmt.Errorf("%w: exit payload of %d bytes", ErrBadFrame, len(payload))
	}
	return int(int32(binary.BigEndian.Uint32(payload))), nil
}
