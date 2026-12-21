package hotline

import (
	"bytes"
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
type FilePath struct {
	Items []FilePathItem
}

// FilePathItem is one name in a FilePath.
type FilePathItem struct {
	Name []byte
}

// filePathItemHeaderLen is the length of the fields before an item's name: two reserved bytes
// and the name length.
const filePathItemHeaderLen = 3

// NewFilePath returns the path made of names, from the file root down.
func NewFilePath(names ...string) FilePath {
	fp := FilePath{Items: make([]FilePathItem, len(names))}
	for i, name := range names {
		fp.Items[i].Name = []byte(name)
	}
	return fp
}

// Len returns the number of names in the path.
func (fp FilePath) Len() int {
	return len(fp.Items)
}

// MarshalBinary encodes the path. It returns an error if a name is longer than 255 bytes or the
// path has more than 65535 names.
func (fp FilePath) MarshalBinary() ([]byte, error) {
	if len(fp.Items) > math.MaxUint16 {
		return nil, fmt.Errorf("file path of %d items exceeds the %d item limit", len(fp.Items), math.MaxUint16)
	}
	b := binary.BigEndian.AppendUint16(nil, uint16(len(fp.Items)))
	for _, item := range fp.Items {
		b = append(b, 0, 0) // reserved
		var err error
		if b, err = appendPString(b, "file path item", item.Name); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// UnmarshalBinary decodes a file path. An empty b decodes as the root path.
func (fp *FilePath) UnmarshalBinary(b []byte) error {
	*fp = FilePath{}
	if len(b) == 0 {
		return nil
	}
	if len(b) < 2 {
		return errors.New("file path shorter than its 2 byte item count")
	}
	count := int(binary.BigEndian.Uint16(b[0:2]))
	rest := b[2:]
	for i := range count {
		if len(rest) < filePathItemHeaderLen {
			return fmt.Errorf("file path item %d: %w", i+1, io.ErrUnexpectedEOF)
		}
		end := filePathItemHeaderLen + int(rest[2])
		if len(rest) < end {
			return fmt.Errorf("file path item %d name: %w", i+1, io.ErrUnexpectedEOF)
		}
		fp.Items = append(fp.Items, FilePathItem{Name: bytes.Clone(rest[filePathItemHeaderLen:end])})
		rest = rest[end:]
	}
	return nil
}
