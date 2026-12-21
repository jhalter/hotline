package hotline

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
)

type FileNameWithInfo struct {
	FileNameWithInfoHeader
	Name []byte // File Name

}

// FileNameWithInfoHeader contains the fixed length fields of FileNameWithInfo
type FileNameWithInfoHeader struct {
	Type       [4]byte // File type code
	Creator    [4]byte // File creator code
	FileSize   [4]byte // File Size in bytes
	RSVD       [4]byte
	NameScript [2]byte // ??
	NameSize   [2]byte // Length of Name field
}

func (f *FileNameWithInfoHeader) nameLen() int {
	return int(binary.BigEndian.Uint16(f.NameSize[:]))
}

// MarshalBinary encodes the file list entry.
func (f FileNameWithInfo) MarshalBinary() ([]byte, error) {
	buf := slices.Concat(
		f.Type[:],
		f.Creator[:],
		f.FileSize[:],
		f.RSVD[:],
		f.NameScript[:],
		f.NameSize[:],
		f.Name,
	)

	return buf, nil
}

// UnmarshalBinary decodes a file list entry.
func (f *FileNameWithInfo) UnmarshalBinary(p []byte) error {
	err := binary.Read(bytes.NewReader(p), binary.BigEndian, &f.FileNameWithInfoHeader)
	if err != nil {
		return err
	}
	headerLen := binary.Size(f.FileNameWithInfoHeader)
	if len(p) < headerLen+f.nameLen() {
		return fmt.Errorf("file name overruns entry: need %d bytes, have %d", headerLen+f.nameLen(), len(p))
	}
	f.Name = bytes.Clone(p[headerLen : headerLen+f.nameLen()])

	return nil
}
