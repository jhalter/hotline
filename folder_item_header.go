package hotline

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// FolderAction is what one side of a folder transfer asks the other to do with the next item,
// sent as a 2-byte value.
type FolderAction uint16

// Folder transfer actions.
const (
	FolderActionSendFile   FolderAction = 1 // Send the item
	FolderActionResumeFile FolderAction = 2 // Resume the item; FileResumeData follows
	FolderActionNextFile   FolderAction = 3 // Skip to the next item
)

// Bytes returns the action in its 2-byte wire form.
func (a FolderAction) Bytes() []byte {
	return binary.BigEndian.AppendUint16(nil, uint16(a))
}

// FolderItemHeader precedes each item of a folder transfer: the item's path inside the folder, and
// whether it is a folder.
type FolderItemHeader struct {
	Path     FilePath
	IsFolder bool
}

// MarshalBinary encodes the header, preceded by its 2-byte size.
func (fh FolderItemHeader) MarshalBinary() ([]byte, error) {
	path, err := fh.Path.MarshalBinary()
	if err != nil {
		return nil, err
	}
	size := 2 + len(path) // the folder flag, then the path
	if size > math.MaxUint16 {
		return nil, fmt.Errorf("file header of %d bytes exceeds the %d byte limit", size, math.MaxUint16)
	}
	b := binary.BigEndian.AppendUint16(nil, uint16(size))
	var folder uint16
	if fh.IsFolder {
		folder = 1
	}
	b = binary.BigEndian.AppendUint16(b, folder)
	return append(b, path...), nil
}

// UnmarshalBinary decodes a header as MarshalBinary encodes it, including its 2-byte size.
func (fh *FolderItemHeader) UnmarshalBinary(b []byte) error {
	if len(b) < 4 {
		return errors.New("file header shorter than its 4 byte minimum")
	}
	size := int(binary.BigEndian.Uint16(b[0:2]))
	if size < 2 || len(b) < 2+size {
		return fmt.Errorf("file header size %d does not fit its %d bytes", size, len(b))
	}
	var path FilePath
	if err := path.UnmarshalBinary(b[4 : 2+size]); err != nil {
		return err
	}
	*fh = FolderItemHeader{Path: path, IsFolder: binary.BigEndian.Uint16(b[2:4]) == 1}
	return nil
}
