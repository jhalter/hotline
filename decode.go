package hotline

import (
	"encoding/binary"
	"math"
)

// uintFromBytes decodes an integer field of 2 or 4 bytes, the widths the protocol gives integers.
func uintFromBytes(b []byte) (uint32, bool) {
	switch len(b) {
	case 2:
		return uint32(binary.BigEndian.Uint16(b)), true
	case 4:
		return binary.BigEndian.Uint32(b), true
	}
	return 0, false
}

// ClientIDFromBytes decodes a client ID from field data of 2 or 4 bytes, as clients send it. It
// returns ok=false for any other length, or for a 4-byte value too large for a client ID.
func ClientIDFromBytes(b []byte) (id ClientID, ok bool) {
	v, ok := uintFromBytes(b)
	if !ok || v > math.MaxUint16 {
		return 0, false
	}
	return ClientID(v), true
}

// ChatIDFromBytes decodes a chat ID from field data of 2 or 4 bytes, returning ok=false for any
// other length.
func ChatIDFromBytes(b []byte) (id ChatID, ok bool) {
	v, ok := uintFromBytes(b)
	return ChatID(v), ok
}
