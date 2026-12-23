package hotline

import (
	"encoding/binary"
	"fmt"
)

// TransferType identifies what a transfer connection carries.
type TransferType uint16

// Transfer types.
const (
	TransferTypeFile   TransferType = 0 // A single file, in either direction
	TransferTypeFolder TransferType = 1 // A folder, in either direction
	TransferTypeBanner TransferType = 2 // The server's banner
)

// TransferHeaderSize is the length of an encoded TransferHeader, which a server reads before it
// knows which transfer a connection is for.
const TransferHeaderSize = 16

// TransferHeader is the first thing a client sends on a transfer connection, to say which
// transfer the connection is for.
type TransferHeader struct {
	RefNum   [4]byte // The transfer's reference number, from FieldRefNum in the server's reply
	DataSize uint32  // For a file upload, the number of bytes that follow. Otherwise 0.
	Type     TransferType
}

// MarshalBinary encodes the header, starting with HTXF.
func (h TransferHeader) MarshalBinary() ([]byte, error) {
	b := make([]byte, 0, TransferHeaderSize)
	b = append(b, HTXF...)
	b = append(b, h.RefNum[:]...)
	b = binary.BigEndian.AppendUint32(b, h.DataSize)
	b = binary.BigEndian.AppendUint16(b, uint16(h.Type))
	return append(b, 0, 0), nil // reserved
}

// UnmarshalBinary decodes a header from the start of b. It returns an error if the header does
// not start with HTXF, but does not check the type, which some clients leave 0 for every
// transfer: the reference number says what the transfer is.
func (h *TransferHeader) UnmarshalBinary(b []byte) error {
	if len(b) < TransferHeaderSize {
		return fmt.Errorf("transfer header of %d bytes is shorter than %d", len(b), TransferHeaderSize)
	}
	if string(b[:4]) != HTXF {
		return fmt.Errorf("transfer header starts with %q, not %s", b[:4], HTXF)
	}
	*h = TransferHeader{
		RefNum:   [4]byte(b[4:8]),
		DataSize: binary.BigEndian.Uint32(b[8:12]),
		Type:     TransferType(binary.BigEndian.Uint16(b[12:14])),
	}
	return nil
}
