package hotline

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
)

// FileNameWithInfo is an entry in a file list.
type FileNameWithInfo struct {
	Type       FourCC // File type code: "fldr" for a folder
	Creator    FourCC // File creator code
	Size       uint32 // File size in bytes. For a folder, the number of items in it.
	NameScript uint16 // Script of the name: 0 for Roman
	Name       []byte
}

// fileNameWithInfoHeaderLen is the length of the fixed fields before the name: type, creator,
// size, 4 reserved bytes, name script and name length.
const fileNameWithInfoHeaderLen = 20

// MarshalBinary encodes the file list entry. It returns an error if the name is longer than 65535
// bytes, or a code is not four bytes.
func (f FileNameWithInfo) MarshalBinary() ([]byte, error) {
	if len(f.Name) > math.MaxUint16 {
		return nil, fmt.Errorf("file name of %d bytes exceeds the %d byte limit", len(f.Name), math.MaxUint16)
	}
	buf, err := appendFourCC(make([]byte, 0, fileNameWithInfoHeaderLen+len(f.Name)), "file type", f.Type)
	if err != nil {
		return nil, err
	}
	if buf, err = appendFourCC(buf, "file creator", f.Creator); err != nil {
		return nil, err
	}
	buf = binary.BigEndian.AppendUint32(buf, f.Size)
	buf = append(buf, 0, 0, 0, 0) // reserved
	buf = binary.BigEndian.AppendUint16(buf, f.NameScript)
	buf = binary.BigEndian.AppendUint16(buf, uint16(len(f.Name)))
	return append(buf, f.Name...), nil
}

// UnmarshalBinary decodes a file list entry.
func (f *FileNameWithInfo) UnmarshalBinary(p []byte) error {
	if len(p) < fileNameWithInfoHeaderLen {
		return fmt.Errorf("file list entry too short: %d bytes", len(p))
	}
	nameLen := int(binary.BigEndian.Uint16(p[18:20]))
	if len(p) < fileNameWithInfoHeaderLen+nameLen {
		return fmt.Errorf("file name overruns entry: need %d bytes, have %d", fileNameWithInfoHeaderLen+nameLen, len(p))
	}
	f.Type = fourCC(p[0:4])
	f.Creator = fourCC(p[4:8])
	f.Size = binary.BigEndian.Uint32(p[8:12])
	f.NameScript = binary.BigEndian.Uint16(p[16:18])
	f.Name = bytes.Clone(p[fileNameWithInfoHeaderLen : fileNameWithInfoHeaderLen+nameLen])

	return nil
}
