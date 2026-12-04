// Package wire is the minimal protobuf codec needed to speak the Photos RPCs.
//
// The service schema behind photosdata is not public, so requests are assembled
// from field numbers and responses are parsed by field number. This mirrors how
// the Android client's own messages are laid out on the wire; it must never
// "discover" fields by guessing, because a wrong number that happens to parse
// would silently corrupt an upload.
package wire

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/encoding/protowire"
)

// ErrMalformed is returned by every decoder when the bytes are not the shape
// the caller asserted.
var ErrMalformed = errors.New("photos: malformed protobuf")

// Field is one decoded top-level field.
type Field struct {
	Num   protowire.Number
	Type  protowire.Type
	Bytes []byte
	Value uint64
}

// Bytes builds a length-delimited field.
func Bytes(n protowire.Number, b []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), b)
}

// String builds a length-delimited field carrying UTF-8 text.
func String(n protowire.Number, s string) []byte { return Bytes(n, []byte(s)) }

// Varint builds a varint field.
func Varint(n protowire.Number, v uint64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(nil, n, protowire.VarintType), v)
}

// Join concatenates encoded fields into one message.
func Join(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// Fields decodes every top-level field, preserving order.
func Fields(b []byte) ([]Field, error) {
	out := make([]Field, 0, 8)
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 || num < 1 {
			return nil, ErrMalformed
		}
		b = b[n:]
		f := Field{Num: num, Type: typ}
		size := 0
		switch typ {
		case protowire.BytesType:
			f.Bytes, size = protowire.ConsumeBytes(b)
		case protowire.VarintType:
			f.Value, size = protowire.ConsumeVarint(b)
		case protowire.Fixed32Type:
			_, size = protowire.ConsumeFixed32(b)
		case protowire.Fixed64Type:
			_, size = protowire.ConsumeFixed64(b)
		default:
			return nil, ErrMalformed
		}
		if size < 0 {
			return nil, ErrMalformed
		}
		b = b[size:]
		out = append(out, f)
		if len(out) > 10000 {
			return nil, ErrMalformed
		}
	}
	return out, nil
}

// At walks a nested path of length-delimited fields. A missing field yields
// (nil, nil) so callers can distinguish absence from corruption; a field that
// exists with the wrong wire type, or with duplicate numbers, is corruption.
func At(b []byte, path ...protowire.Number) ([]byte, error) {
	for _, num := range path {
		fs, err := Fields(b)
		if err != nil {
			return nil, err
		}
		var next []byte
		seen := 0
		for _, f := range fs {
			if f.Num != num {
				continue
			}
			if f.Type != protowire.BytesType {
				return nil, ErrMalformed
			}
			next = f.Bytes
			seen++
		}
		if seen > 1 {
			return nil, ErrMalformed
		}
		if seen == 0 {
			return nil, nil
		}
		b = next
	}
	return b, nil
}

// TextAt is At restricted to printable UTF-8, used for media keys and URLs.
func TextAt(b []byte, path ...protowire.Number) (string, error) {
	raw, err := At(b, path...)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 {
		return "", nil
	}
	if len(raw) > 8192 {
		return "", ErrMalformed
	}
	for _, c := range raw {
		if c < 32 || c == 127 {
			return "", ErrMalformed
		}
	}
	return string(raw), nil
}

// RequireText is TextAt with an empty-or-missing result treated as an error.
func RequireText(what string, b []byte, path ...protowire.Number) (string, error) {
	s, err := TextAt(b, path...)
	if err != nil {
		return "", err
	}
	if s == "" {
		return "", fmt.Errorf("photos: %s missing from response: %w", what, ErrMalformed)
	}
	return s, nil
}
