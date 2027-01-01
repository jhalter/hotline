package hotline

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// FilePath is a path to a file or folder as a client sends it: the names of the folders from the
// file root down. The empty path is the file root.
//
// Names are raw bytes in the client's text encoding. They are not checked: a name may be empty,
// "..", or contain a slash, so a server must validate each one before using it on a filesystem.
type FilePath []string

// filePathItemHeaderLen is the length of the fields before an item's name: two reserved bytes
// and the name length.
const filePathItemHeaderLen = 3

// MarshalBinary encodes the path. It returns an error if a name is longer than 255 bytes or the
// path has more than 65535 names.
func (fp FilePath) MarshalBinary() ([]byte, error) {
	if len(fp) > math.MaxUint16 {
		return nil, fmt.Errorf("file path of %d items exceeds the %d item limit", len(fp), math.MaxUint16)
	}
	b := binary.BigEndian.AppendUint16(nil, uint16(len(fp)))
	for _, name := range fp {
		b = append(b, 0, 0) // reserved
		var err error
		if b, err = appendPString(b, "file path item", []byte(name)); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// UnmarshalBinary decodes a file path. An empty b decodes as the root path.
func (fp *FilePath) UnmarshalBinary(b []byte) error {
	if len(b) == 0 {
		*fp = nil
		return nil
	}
	path, _, err := cutPath(b)
	if err != nil {
		return fmt.Errorf("file path: %w", err)
	}
	*fp = path
	return nil
}

// cutPath decodes the counted components shared by file and news paths.
// Search requires an exact match, while other callers allow trailing bytes.
func cutPath(b []byte) ([]string, []byte, error) {
	if len(b) < 2 {
		return nil, nil, errors.New("missing 2-byte item count")
	}
	count := int(binary.BigEndian.Uint16(b))
	rest := b[2:]
	var path []string // Grow with the data, since the count comes from the peer.
	for i := range count {
		if len(rest) < filePathItemHeaderLen {
			return nil, nil, fmt.Errorf("item %d: %w", i+1, io.ErrUnexpectedEOF)
		}
		end := filePathItemHeaderLen + int(rest[2])
		if len(rest) < end {
			return nil, nil, fmt.Errorf("item %d name: %w", i+1, io.ErrUnexpectedEOF)
		}
		path = append(path, string(rest[filePathItemHeaderLen:end]))
		rest = rest[end:]
	}
	return path, rest, nil
}
