package hotline

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// FieldType identifies what a field holds.
type FieldType uint16

// Field types from the Hotline 1.9 protocol.
const (
	FieldError               FieldType = 100
	FieldData                FieldType = 101
	FieldUserName            FieldType = 102
	FieldUserID              FieldType = 103
	FieldUserIconID          FieldType = 104
	FieldUserLogin           FieldType = 105
	FieldUserPassword        FieldType = 106
	FieldRefNum              FieldType = 107
	FieldTransferSize        FieldType = 108
	FieldChatOptions         FieldType = 109
	FieldUserAccess          FieldType = 110
	FieldUserAlias           FieldType = 111 // An account's alias, up to 64 bytes, on account create and modify
	FieldUserFlags           FieldType = 112
	FieldOptions             FieldType = 113
	FieldChatID              FieldType = 114
	FieldChatSubject         FieldType = 115
	FieldWaitingCount        FieldType = 116
	FieldBannerType          FieldType = 152
	FieldBannerURL           FieldType = 153 // A URL banner's address, or the link an image banner opens
	FieldNoServerAgreement   FieldType = 154
	FieldVersion             FieldType = 160
	FieldCommunityBannerID   FieldType = 161
	FieldServerName          FieldType = 162
	FieldFileNameWithInfo    FieldType = 200
	FieldFileName            FieldType = 201
	FieldFilePath            FieldType = 202
	FieldFileResumeData      FieldType = 203
	FieldFileTransferOptions FieldType = 204
	FieldFileTypeString      FieldType = 205
	FieldFileCreatorString   FieldType = 206
	FieldFileSize            FieldType = 207
	FieldFileCreateDate      FieldType = 208
	FieldFileModifyDate      FieldType = 209
	FieldFileComment         FieldType = 210
	FieldFileNewName         FieldType = 211
	FieldFileNewPath         FieldType = 212
	FieldFileType            FieldType = 213
	FieldQuotingMsg          FieldType = 214
	FieldAutomaticResponse   FieldType = 215
	FieldFolderItemCount     FieldType = 220
	FieldUsernameWithInfo    FieldType = 300
	FieldNewsCatListData     FieldType = 320 // Sent to clients older than 1.5 in place of FieldNewsCatListData15
	FieldNewsArtListData     FieldType = 321
	FieldNewsCatName         FieldType = 322
	FieldNewsCatListData15   FieldType = 323
	FieldNewsPath            FieldType = 325
	FieldNewsArtID           FieldType = 326
	FieldNewsArtDataFlav     FieldType = 327
	FieldNewsArtTitle        FieldType = 328
	FieldNewsArtPoster       FieldType = 329
	FieldNewsArtDate         FieldType = 330
	FieldNewsArtPrevArt      FieldType = 331
	FieldNewsArtNextArt      FieldType = 332
	FieldNewsArtData         FieldType = 333
	FieldNewsArtFlags        FieldType = 334
	FieldNewsArtParentArt    FieldType = 335
	FieldNewsArt1stChildArt  FieldType = 336
	FieldNewsArtRecurseDel   FieldType = 337
)

// Field is one typed value in a transaction. Its data is at most 65535 bytes.
type Field struct {
	Type FieldType
	Data []byte
}

// NewField returns a field of type fieldType holding a copy of data. The field's data is never
// nil, even when data is.
func NewField(fieldType FieldType, data []byte) Field {
	return Field{Type: fieldType, Data: append([]byte{}, data...)}
}

// FieldScanner is a bufio.SplitFunc that splits a run of encoded fields, such as the nested
// fields in the data of TranUpdateUser, into whole fields for Field.UnmarshalBinary. A field cut
// short by the end of the input is an error wrapping io.ErrUnexpectedEOF.
func FieldScanner(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if len(data) < minFieldLen {
		if atEOF && len(data) != 0 {
			return 0, nil, fmt.Errorf("field of %d bytes is shorter than its header: %w", len(data), io.ErrUnexpectedEOF)
		}
		return 0, nil, nil
	}

	// neededSize represents the length of bytes that are part of the field token.
	neededSize := minFieldLen + int(binary.BigEndian.Uint16(data[2:4]))
	if neededSize > len(data) {
		if atEOF {
			return 0, nil, fmt.Errorf("field needs %d bytes, only %d remain: %w", neededSize, len(data), io.ErrUnexpectedEOF)
		}
		return 0, nil, nil
	}

	return neededSize, data[0:neededSize], nil
}

// DecodeInt decodes the field bytes to a native-width int.
func (f *Field) DecodeInt() (int, error) {
	value, err := f.DecodeUint32()
	return int(value), err
}

// DecodeUint32 decodes an unsigned protocol integer without native-int overflow.
// Official Hotline clients send 2 bytes when possible; some third-party clients
// always send 4 bytes.
func (f *Field) DecodeUint32() (uint32, error) {
	switch len(f.Data) {
	case 2:
		return uint32(binary.BigEndian.Uint16(f.Data)), nil
	case 4:
		return binary.BigEndian.Uint32(f.Data), nil
	}

	return 0, fmt.Errorf("integer field is %d bytes, want 2 or 4", len(f.Data))
}

// DecodeObfuscatedString returns the field's data with Obfuscate undone.
func (f *Field) DecodeObfuscatedString() string {
	return string(Obfuscate(f.Data))
}

// DecodeNewsPath decodes the field data to a news path.
// Example News Path data for a Category nested under two Bundles:
// 00000000  00 03 00 00 10 54 6f 70  20 4c 65 76 65 6c 20 42  |.....Top Level B|
// 00000010  75 6e 64 6c 65 00 00 13  53 65 63 6f 6e 64 20 4c  |undle...Second L|
// 00000020  65 76 65 6c 20 42 75 6e  64 6c 65 00 00 0f 4e 65  |evel Bundle...Ne|
// 00000030  73 74 65 64 20 43 61 74  65 67 6f 72 79           |sted Category|
func (f *Field) DecodeNewsPath() ([]string, error) {
	if len(f.Data) == 0 {
		return []string{}, nil
	}
	if len(f.Data) < 2 {
		return nil, fmt.Errorf("news path too short: %d bytes", len(f.Data))
	}

	pathCount := binary.BigEndian.Uint16(f.Data[0:2])

	scanner := bufio.NewScanner(bytes.NewReader(f.Data[2:]))
	scanner.Split(newsPathScanner)

	// Each item takes at least 3 bytes, so no more fit than that allows: a count beyond them is
	// reported truncated below, without first allocating for it.
	paths := make([]string, 0, min(int(pathCount), len(f.Data[2:])/3))

	for i := uint16(0); i < pathCount; i++ {
		if !scanner.Scan() {
			return nil, fmt.Errorf("news path truncated: declared %d items, found %d", pathCount, i)
		}
		paths = append(paths, scanner.Text())
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan news path: %w", err)
	}

	return paths, nil
}

// MarshalBinary encodes the field.
func (f Field) MarshalBinary() ([]byte, error) {
	if len(f.Data) > math.MaxUint16 {
		return nil, fmt.Errorf("field data of %d bytes exceeds the %d byte limit", len(f.Data), math.MaxUint16)
	}
	buf := make([]byte, 0, minFieldLen+len(f.Data))
	buf = binary.BigEndian.AppendUint16(buf, uint16(f.Type))
	buf = binary.BigEndian.AppendUint16(buf, uint16(len(f.Data)))
	return append(buf, f.Data...), nil
}

// UnmarshalBinary decodes a field from the start of p.
func (f *Field) UnmarshalBinary(p []byte) error {
	if len(p) < minFieldLen {
		return errors.New("field shorter than its 4 byte header")
	}

	dataSize := int(binary.BigEndian.Uint16(p[2:4]))
	if len(p) < minFieldLen+dataSize {
		return fmt.Errorf("field declares %d bytes of data but has %d", dataSize, len(p)-minFieldLen)
	}

	f.Type = FieldType(binary.BigEndian.Uint16(p[0:2]))
	f.Data = bytes.Clone(p[minFieldLen : minFieldLen+dataSize])

	return nil
}
