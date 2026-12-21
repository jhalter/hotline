package hotline

import "encoding/binary"

// ChatID identifies a private chat on a server.
type ChatID uint32

// Bytes returns the ID in its 4-byte wire form.
func (id ChatID) Bytes() []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(id))
}

// ClientID identifies a connected user on a server.
type ClientID uint16

// Bytes returns the ID in its 2-byte wire form.
func (id ClientID) Bytes() []byte {
	return binary.BigEndian.AppendUint16(nil, uint16(id))
}
