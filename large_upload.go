package hotline

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
)

// PartialDigest contains the window length and the digest echoed in a
// negotiated upload's resume block.
type PartialDigest [8 + sha256.Size]byte

// Window returns the number of bytes hashed immediately before the offset.
func (d PartialDigest) Window() uint64 { return binary.BigEndian.Uint64(d[:8]) }

// UploadDigest hashes the big-endian offset followed by the end of the
// partial data fork. r starts at byte zero and is left at offset.
func UploadDigest(r io.Reader, offset int64, window uint64) (PartialDigest, error) {
	var d PartialDigest
	if offset < 0 || window > uint64(offset) || window < min(uint64(offset), 65536) {
		return d, fmt.Errorf("invalid upload window %d for offset %d", window, offset)
	}
	start := offset - int64(window)
	if s, ok := r.(io.Seeker); ok {
		if _, err := s.Seek(start, io.SeekStart); err != nil {
			return d, err
		}
	} else if _, err := io.CopyN(io.Discard, r, start); err != nil {
		return d, err
	}
	h := sha256.New()
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(offset)))
	if _, err := io.CopyN(h, r, int64(window)); err != nil {
		return d, err
	}
	binary.BigEndian.PutUint64(d[:], window)
	h.Sum(d[8:8])
	return d, nil
}

// LargeUploadHeader encodes a negotiated file or folder upload handshake.
// Only single flattened files set flattened. A verified partial digest
// requests append, in which case size counts only the remaining wire bytes.
func LargeUploadHeader(ref [4]byte, size uint64, flattened bool, digest *PartialDigest) []byte {
	flags := TransferLargeFile
	if flattened {
		flags |= TransferFFO
	}
	if digest != nil {
		flags |= TransferResume
	}
	b := largeHeader(ref, size, flags)
	if digest != nil {
		b = append(b, digest[:]...)
	}
	return b
}
