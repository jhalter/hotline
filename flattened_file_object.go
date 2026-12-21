package hotline

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// flatFileInfoForkMinLen is the fixed-size portion of a FlatFileInformationFork
// that precedes the variable-length name (and optional comment).
const flatFileInfoForkMinLen = 72

// flatFileInfoForkMaxLen bounds the information fork size declared in an untrusted fork header:
// the fixed-size fields plus the maximum name and comment (both uint16-length-prefixed).
const flatFileInfoForkMaxLen = flatFileInfoForkMinLen + 65535 + 2 + 65535

// flatFileHeaderLen is the length of the header that starts a flattened file object: the format
// "FILP", version 1, 16 reserved bytes and the fork count.
const flatFileHeaderLen = 24

// flatFileFormat identifies a flattened file object: "FILP".
const flatFileFormat = "FILP"

// FlattenedFileObject is the start of a file in transit: its information fork, then the header of
// the data fork that follows. When ForkCount is 3, a resource fork header and the resource fork
// follow the data.
type FlattenedFileObject struct {
	ForkCount               uint16 // 2, or 3 when a resource fork follows the data fork
	FlatFileInformationFork FlatFileInformationFork
	FlatFileDataForkHeader  FlatFileForkHeader
	FlatFileResForkHeader   FlatFileForkHeader // Sent after the data fork, not by MarshalBinary
}

// FlatFileInformationFork describes a file: its type, creator, dates, name and comment.
//
// For PlatformAMAC, PlatformFlags holds the file's Finder flags (FInfo.fdFlags) in its low 16
// bits. Hotline Server 1.9 sends a file's own Finder flags there, and on upload applies the
// client's to the new file after clearing kHasBeenInited (0x0100) and kIsAlias (0x8000).
type FlatFileInformationFork struct {
	Platform         FourCC // Operating system: PlatformAMAC or PlatformMWIN
	TypeSignature    FourCC // File type code
	CreatorSignature FourCC // File creator code
	Flags            uint32 // Unused: Hotline Server 1.9 sends zero
	PlatformFlags    uint32 // Finder flags, for PlatformAMAC
	CreateDate       FileTime
	ModifyDate       FileTime
	NameScript       uint16 // Script of the name: 0 for Roman
	Name             []byte // File name, at most 65535 bytes
	Comment          []byte // File comment, at most 65535 bytes
}

// finderFlagHasBeenInited is the Finder flag kHasBeenInited: the Finder has placed the file's
// icon in its folder. Every file the Finder has seen carries it.
const finderFlagHasBeenInited = 0x0100

// NewFlatFileInformationFork returns the information fork of a Mac file named fileName, of
// type ft, using modifyTime as both its creation and modification date.
func NewFlatFileInformationFork(fileName string, modifyTime FileTime, ft FileType) FlatFileInformationFork {
	return FlatFileInformationFork{
		Platform:         PlatformAMAC,
		TypeSignature:    ft.TypeCode,
		CreatorSignature: ft.CreatorCode,
		PlatformFlags:    finderFlagHasBeenInited,
		CreateDate:       modifyTime, // some filesystems don't support createTime
		ModifyDate:       modifyTime,
		Name:             []byte(fileName),
		Comment:          []byte{},
	}
}

// FriendlyType returns a readable name for the file's type, or the type code itself.
func (ffif *FlatFileInformationFork) FriendlyType() string {
	if name, ok := friendlyCreatorNames[ffif.TypeSignature]; ok {
		return name
	}
	return string(ffif.TypeSignature)
}

// FriendlyCreator returns a readable name for the file's creator, or the creator code itself.
func (ffif *FlatFileInformationFork) FriendlyCreator() string {
	if name, ok := friendlyCreatorNames[ffif.CreatorSignature]; ok {
		return name
	}
	return string(ffif.CreatorSignature)
}

// SetComment sets the file comment, returning an error if it is longer than 65535 bytes.
func (ffif *FlatFileInformationFork) SetComment(comment []byte) error {
	if len(comment) > math.MaxUint16 {
		return fmt.Errorf("file comment too long: %d bytes, maximum is %d", len(comment), math.MaxUint16)
	}
	ffif.Comment = comment
	return nil
}

// encodedLen returns the length of the encoded information fork.
func (ffif *FlatFileInformationFork) encodedLen() int {
	return flatFileInfoForkMinLen + len(ffif.Name) + 2 + len(ffif.Comment)
}

// MarshalBinary encodes the information fork. It returns an error if the name or comment is
// longer than 65535 bytes, or a code is not four bytes.
func (ffif FlatFileInformationFork) MarshalBinary() ([]byte, error) {
	if len(ffif.Name) > math.MaxUint16 {
		return nil, fmt.Errorf("file name of %d bytes exceeds the %d byte limit", len(ffif.Name), math.MaxUint16)
	}
	if len(ffif.Comment) > math.MaxUint16 {
		return nil, fmt.Errorf("file comment of %d bytes exceeds the %d byte limit", len(ffif.Comment), math.MaxUint16)
	}
	b := make([]byte, 0, ffif.encodedLen())
	var err error
	if b, err = appendFourCC(b, "platform", ffif.Platform); err != nil {
		return nil, err
	}
	if b, err = appendFourCC(b, "file type", ffif.TypeSignature); err != nil {
		return nil, err
	}
	if b, err = appendFourCC(b, "file creator", ffif.CreatorSignature); err != nil {
		return nil, err
	}
	b = binary.BigEndian.AppendUint32(b, ffif.Flags)
	b = binary.BigEndian.AppendUint32(b, ffif.PlatformFlags)
	b = append(b, make([]byte, 32)...) // reserved
	b = append(b, ffif.CreateDate[:]...)
	b = append(b, ffif.ModifyDate[:]...)
	b = binary.BigEndian.AppendUint16(b, ffif.NameScript)
	b = binary.BigEndian.AppendUint16(b, uint16(len(ffif.Name)))
	b = append(b, ffif.Name...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(ffif.Comment)))
	return append(b, ffif.Comment...), nil
}

// UnmarshalBinary decodes an information fork. The comment and its size are optional.
func (ffif *FlatFileInformationFork) UnmarshalBinary(b []byte) error {
	if len(b) < flatFileInfoForkMinLen {
		return fmt.Errorf("flat file information fork too short: %d bytes, need at least %d", len(b), flatFileInfoForkMinLen)
	}

	nameEnd := flatFileInfoForkMinLen + int(binary.BigEndian.Uint16(b[70:72]))
	if len(b) < nameEnd {
		return fmt.Errorf("flat file information fork name overruns buffer: need %d bytes, have %d", nameEnd, len(b))
	}

	var comment []byte
	if len(b) > nameEnd {
		if len(b) < nameEnd+2 {
			return errors.New("flat file information fork comment size overruns buffer")
		}
		commentEnd := nameEnd + 2 + int(binary.BigEndian.Uint16(b[nameEnd:nameEnd+2]))
		if len(b) < commentEnd {
			return fmt.Errorf("flat file information fork comment overruns buffer: need %d bytes, have %d", commentEnd, len(b))
		}
		comment = bytes.Clone(b[nameEnd+2 : commentEnd])
	}

	*ffif = FlatFileInformationFork{
		Platform:         fourCC(b[0:4]),
		TypeSignature:    fourCC(b[4:8]),
		CreatorSignature: fourCC(b[8:12]),
		Flags:            binary.BigEndian.Uint32(b[12:16]),
		PlatformFlags:    binary.BigEndian.Uint32(b[16:20]),
		CreateDate:       FileTime(b[52:60]),
		ModifyDate:       FileTime(b[60:68]),
		NameScript:       binary.BigEndian.Uint16(b[68:70]),
		Name:             bytes.Clone(b[72:nameEnd]),
		Comment:          comment,
	}
	return nil
}

// FlatFileForkHeader precedes each fork of a flattened file object.
type FlatFileForkHeader struct {
	ForkType        FourCC // ForkTypeINFO, ForkTypeDATA or ForkTypeMACR
	CompressionType uint32 // 0: uncompressed
	DataSize        uint32 // Length of the fork that follows
}

// flatFileForkHeaderLen is the length of an encoded fork header: its type, compression type, 4
// reserved bytes and data size.
const flatFileForkHeaderLen = 16

// MarshalBinary encodes the fork header. It returns an error if the fork type is not four bytes.
func (h FlatFileForkHeader) MarshalBinary() ([]byte, error) {
	b, err := appendFourCC(make([]byte, 0, flatFileForkHeaderLen), "fork type", h.ForkType)
	if err != nil {
		return nil, err
	}
	b = binary.BigEndian.AppendUint32(b, h.CompressionType)
	b = append(b, 0, 0, 0, 0) // reserved
	return binary.BigEndian.AppendUint32(b, h.DataSize), nil
}

// UnmarshalBinary decodes a fork header.
func (h *FlatFileForkHeader) UnmarshalBinary(b []byte) error {
	if len(b) < flatFileForkHeaderLen {
		return fmt.Errorf("fork header too short: %d bytes, need %d", len(b), flatFileForkHeaderLen)
	}
	*h = FlatFileForkHeader{
		ForkType:        fourCC(b[0:4]),
		CompressionType: binary.BigEndian.Uint32(b[4:8]),
		DataSize:        binary.BigEndian.Uint32(b[12:16]),
	}
	return nil
}

// readForkHeader reads a fork header from r.
func readForkHeader(r io.Reader) (FlatFileForkHeader, error) {
	var b [flatFileForkHeaderLen]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return FlatFileForkHeader{}, err
	}
	var h FlatFileForkHeader
	err := h.UnmarshalBinary(b[:])
	return h, err
}

// TransferSize returns the number of bytes a download of the file sends: this object, the data
// fork and, when ForkCount is 3, the resource fork header and the resource fork. For a resumed
// download, the data fork header gives the bytes left to send, so set its DataSize to those. It
// returns an error if the size does not fit in the 32 bits a transfer size takes.
func (ffo *FlattenedFileObject) TransferSize() (uint32, error) {
	size := int64(flatFileHeaderLen+flatFileForkHeaderLen+ffo.FlatFileInformationFork.encodedLen()+flatFileForkHeaderLen) +
		ffo.dataSize()
	if ffo.ForkCount == 3 {
		size += flatFileForkHeaderLen + ffo.rsrcSize()
	}
	if size > math.MaxUint32 {
		return 0, fmt.Errorf("transfer size %d exceeds the maximum of %d", size, uint32(math.MaxUint32))
	}
	return uint32(size), nil
}

// MarshalBinary encodes the flattened file object up to and including the data fork header. The
// fork data, and the resource fork that may follow it, are sent separately.
func (ffo FlattenedFileObject) MarshalBinary() ([]byte, error) {
	info, err := ffo.FlatFileInformationFork.MarshalBinary()
	if err != nil {
		return nil, err
	}
	b := make([]byte, 0, flatFileHeaderLen+flatFileForkHeaderLen+len(info)+flatFileForkHeaderLen)
	b = append(b, flatFileFormat...)
	b = binary.BigEndian.AppendUint16(b, 1) // version
	b = append(b, make([]byte, 16)...)      // reserved
	b = binary.BigEndian.AppendUint16(b, ffo.ForkCount)

	infoHeader, _ := FlatFileForkHeader{ForkType: ForkTypeINFO, DataSize: uint32(len(info))}.MarshalBinary()
	b = append(b, infoHeader...)
	b = append(b, info...)

	dataHeader, err := ffo.FlatFileDataForkHeader.MarshalBinary()
	if err != nil {
		return nil, err
	}
	return append(b, dataHeader...), nil
}

// ReadFrom decodes a flattened file object from r, reading up to and including the data fork
// header. It leaves the fork data in r for the caller to copy.
//
// Like the servers clients were written against, ReadFrom reads the headers by position and does
// not check their labels (the format, the fork types and the compression types), which some
// clients fill loosely. A fork count of 3 means a resource fork follows the data fork; any other,
// that none does. Only the information fork's size is bounded.
func (ffo *FlattenedFileObject) ReadFrom(r io.Reader) (int64, error) {
	cr := &countingReader{r: r}

	var header [flatFileHeaderLen]byte
	if _, err := io.ReadFull(cr, header[:]); err != nil {
		return cr.n, err
	}
	ffo.ForkCount = binary.BigEndian.Uint16(header[22:24])

	infoHeader, err := readForkHeader(cr)
	if err != nil {
		return cr.n, err
	}
	if infoHeader.DataSize > flatFileInfoForkMaxLen {
		return cr.n, fmt.Errorf("flat file information fork size %d exceeds maximum %d", infoHeader.DataSize, flatFileInfoForkMaxLen)
	}
	info := make([]byte, infoHeader.DataSize)
	if _, err := io.ReadFull(cr, info); err != nil {
		return cr.n, err
	}
	if err := ffo.FlatFileInformationFork.UnmarshalBinary(info); err != nil {
		return cr.n, err
	}

	if ffo.FlatFileDataForkHeader, err = readForkHeader(cr); err != nil {
		return cr.n, err
	}
	return cr.n, nil
}

// countingReader counts the bytes read through it.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (ffo *FlattenedFileObject) dataSize() int64 {
	return int64(ffo.FlatFileDataForkHeader.DataSize)
}

func (ffo *FlattenedFileObject) rsrcSize() int64 {
	return int64(ffo.FlatFileResForkHeader.DataSize)
}
