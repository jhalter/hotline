package hotline

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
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

// MarshalFields encodes a list of fields: a 2-byte count, then each field. A transaction's body has
// this form, and so does the data of a field that holds fields of its own, such as an account in
// TranUpdateUser and in the reply to TranListUsers. It returns an error if there are more than
// 65535 fields, or a field's data is longer than 65535 bytes.
func MarshalFields(fields []Field) ([]byte, error) {
	return appendFields(nil, fields)
}

// appendFields appends the encoded list of fields to b.
func appendFields(b []byte, fields []Field) ([]byte, error) {
	if len(fields) > math.MaxUint16 {
		return nil, fmt.Errorf("list of %d fields exceeds the %d field limit", len(fields), math.MaxUint16)
	}
	b = binary.BigEndian.AppendUint16(b, uint16(len(fields)))
	for i, field := range fields {
		var err error
		b, err = field.AppendBinary(b)
		if err != nil {
			return nil, fmt.Errorf("field %d: %w", i, err)
		}
	}
	return b, nil
}

// UnmarshalFields decodes the list produced by [MarshalFields]. It copies
// the field data and ignores trailing bytes. A truncated list returns an
// error and no fields.
func UnmarshalFields(b []byte) ([]Field, error) {
	if len(b) < 2 {
		return nil, errors.New("field list shorter than its 2 byte count")
	}
	count := int(binary.BigEndian.Uint16(b[0:2]))
	rest := b[2:]
	var fields []Field // grown as fields are read, since the count is untrusted
	for i := range count {
		var field Field
		if err := field.UnmarshalBinary(rest); err != nil {
			return nil, fmt.Errorf("field %d: %w", i, err)
		}
		rest = rest[minFieldLen+len(field.Data):]
		fields = append(fields, field)
	}
	return fields, nil
}

// DecodeInt converts a protocol integer to a native-width int. Use
// [Field.DecodeUint32] to keep the full unsigned range on 32-bit systems.
func (f *Field) DecodeInt() (int, error) {
	value, err := f.DecodeUint32()
	return int(value), err
}

// DecodeUint32 decodes an unsigned protocol integer without native-int overflow.
// Official Hotline clients send 2 bytes when possible; some third-party clients
// always send 4 bytes.
func (f *Field) DecodeUint32() (uint32, error) {
	value, ok := uintFromBytes(f.Data)
	if !ok {
		return 0, fmt.Errorf("integer field is %d bytes, want 2 or 4", len(f.Data))
	}
	return value, nil
}

// DecodeObfuscatedString returns the field's data with [Obfuscate] undone.
func (f *Field) DecodeObfuscatedString() string {
	return string(Obfuscate(f.Data))
}

// DecodeNewsPath returns the bundle and category names in a [FieldNewsPath].
// An empty field or a zero component count returns a non-nil empty slice.
func (f *Field) DecodeNewsPath() ([]string, error) {
	if len(f.Data) == 0 {
		return []string{}, nil
	}
	path, _, err := cutPath(f.Data)
	if err != nil {
		return nil, fmt.Errorf("news path: %w", err)
	}
	if path == nil {
		return []string{}, nil
	}
	return path, nil
}

// MarshalBinary encodes the field.
func (f Field) MarshalBinary() ([]byte, error) {
	return f.AppendBinary(nil)
}

// AppendBinary appends the field's type, length and data to b.
// It returns an error if the data exceeds 65,535 bytes.
func (f Field) AppendBinary(b []byte) ([]byte, error) {
	if len(f.Data) > math.MaxUint16 {
		return nil, fmt.Errorf("field data of %d bytes exceeds the %d byte limit", len(f.Data), math.MaxUint16)
	}
	b = slices.Grow(b, minFieldLen+len(f.Data))
	b = binary.BigEndian.AppendUint16(b, uint16(f.Type))
	b = binary.BigEndian.AppendUint16(b, uint16(len(f.Data)))
	return append(b, f.Data...), nil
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
