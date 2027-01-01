package hotline

import (
	"encoding/binary"
	"math"
)

// FieldCapabilities carries the extensions offered in a login or confirmed in its reply.
const FieldCapabilities FieldType = 0x01f0

// Capabilities is a set of optional protocol extensions. Offer them in [Config]
// and check [Client.Capabilities] after login.
type Capabilities uint64

const (
	// CapabilityLargeFiles enables 64-bit file sizes and transfer offsets.
	CapabilityLargeFiles Capabilities = 1 << 0

	// CapabilityFileSearch enables [Client.SearchFiles].
	CapabilityFileSearch Capabilities = 1 << 21
)

// LargeFiles is the original name for [CapabilityLargeFiles].
//
// Deprecated: Use [CapabilityLargeFiles].
const LargeFiles = CapabilityLargeFiles

// Has reports whether c includes every capability in bits.
func (c Capabilities) Has(bits Capabilities) bool { return c&bits == bits }

// LoginCapabilities returns the last [FieldCapabilities] in a login or its reply,
// or zero if the field is absent.
func LoginCapabilities(t *Transaction) Capabilities {
	return ParseCapabilities(t.Field(FieldCapabilities).Data)
}

// ParseCapabilities accepts any width, keeping the low 64 bits. A missing field is zero.
func ParseCapabilities(b []byte) Capabilities {
	var c Capabilities
	for _, v := range b[max(0, len(b)-8):] {
		c = c<<8 | Capabilities(v)
	}
	return c
}

// Field uses the narrowest of 2, 4 and 8 bytes that holds the advertised bits.
func (c Capabilities) Field() Field {
	switch {
	case c <= math.MaxUint16:
		return NewField(FieldCapabilities, binary.BigEndian.AppendUint16(nil, uint16(c)))
	case c <= math.MaxUint32:
		return NewField(FieldCapabilities, binary.BigEndian.AppendUint32(nil, uint32(c)))
	default:
		return NewSizeField(FieldCapabilities, uint64(c))
	}
}
