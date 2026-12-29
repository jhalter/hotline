package hotline

import (
	"encoding/binary"
	"fmt"
	"math"
)

// Fields from the community Large File extension (fogWraith/Hotline).
const (
	FieldCapabilities      FieldType = 0x01f0
	FieldPartialDigest     FieldType = 0x01fa
	FieldFileSize64        FieldType = 0x01f1
	FieldOffset64          FieldType = 0x01f2
	FieldTransferSize64    FieldType = 0x01f3
	FieldFolderItemCount64 FieldType = 0x01f4
)

// Capabilities is the unsigned integer exchanged at login. Bit 0 is the low bit.
type Capabilities uint64

const LargeFiles Capabilities = 1 << 0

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

// NewSizeField encodes a 64-bit size, count or offset companion field.
func NewSizeField(id FieldType, n uint64) Field {
	return Field{Type: id, Data: binary.BigEndian.AppendUint64(nil, n)}
}

// Transfer flags occupy the low bits of the last word of the HTXF header.
// Classic clients put the transfer type in the high half of that word.
const (
	TransferLargeFile uint32 = 1
	TransferSize64    uint32 = 2
	TransferResume    uint32 = 4
	TransferFFO       uint32 = 8
)

// LargeDownloadHeader builds the HTXF handshake for a negotiated file or folder
// download. An extended length follows a zero legacy length only when needed.
func LargeDownloadHeader(ref [4]byte, size uint64) []byte {
	return largeHeader(ref, size, TransferLargeFile)
}

func largeHeader(ref [4]byte, size uint64, flags uint32) []byte {
	b := append([]byte(HTXF), ref[:]...)
	if size <= math.MaxUint32 {
		b = binary.BigEndian.AppendUint32(b, uint32(size))
		return binary.BigEndian.AppendUint32(b, flags)
	}
	b = binary.BigEndian.AppendUint32(b, 0)
	b = binary.BigEndian.AppendUint32(b, flags|TransferSize64)
	return binary.BigEndian.AppendUint64(b, size)
}

// SetLargeSize splits a negotiated fork length across the unused compression
// word and the ordinary length. Classic transfers retain their original layout.
func (h *ForkHeader) SetLargeSize(size uint64) {
	h.CompressionType = uint32(size >> 32)
	h.DataSize = uint32(size)
}

// LargeSize reads a fork length only when the Large File extension is active.
func (h ForkHeader) LargeSize() uint64 {
	return uint64(h.CompressionType)<<32 | uint64(h.DataSize)
}

// LargeTransferSize counts all headers and the remaining bytes of both forks.
// io.CopyN and filesystem offsets require lengths representable as int64.
func (ffo *FlattenedFileObject) LargeTransferSize() (uint64, error) {
	size := uint64(flatFileHeaderLen + forkHeaderLen + ffo.Info.encodedLen() + forkHeaderLen)
	if ffo.ForkCount == 3 {
		size += forkHeaderLen
		if ffo.ResourceHeader.LargeSize() > math.MaxInt64-size {
			return 0, fmt.Errorf("resource fork exceeds transfer limit")
		}
		size += ffo.ResourceHeader.LargeSize()
	}
	if ffo.DataHeader.LargeSize() > math.MaxInt64-size {
		return 0, fmt.Errorf("data fork exceeds transfer limit")
	}
	return size + ffo.DataHeader.LargeSize(), nil
}
