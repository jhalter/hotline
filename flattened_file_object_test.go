package hotline

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFlatFileInformationFork_UnmarshalBinary(t *testing.T) {
	type args struct {
		b []byte
	}
	tests := []struct {
		name    string
		args    args
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "when zero length comment size is omitted (Nostalgia client behavior)",
			args: args{
				b: []byte{
					0x41, 0x4d, 0x41, 0x43, 0x3f, 0x3f, 0x3f, 0x3f, 0x3f, 0x3f, 0x3f, 0x3f, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x09, 0x62, 0x65, 0x61, 0x72, 0x2e, 0x74, 0x69, 0x66, 0x66,
				},
			},
			wantErr: assert.NoError,
		},
		{
			name: "when zero length comment size is included",
			args: args{
				b: []byte{
					0x41, 0x4d, 0x41, 0x43, 0x3f, 0x3f, 0x3f, 0x3f, 0x3f, 0x3f, 0x3f, 0x3f, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x09, 0x62, 0x65, 0x61, 0x72, 0x2e, 0x74, 0x69, 0x66, 0x66, 0x00, 0x00,
				},
			},
			wantErr: assert.NoError,
		},
		{
			name:    "when the buffer is shorter than the fixed header returns an error instead of panicking",
			args:    args{b: make([]byte, 10)},
			wantErr: assert.Error,
		},
		{
			name: "when the declared name size overruns the buffer returns an error",
			args: args{b: func() []byte {
				b := make([]byte, 72)
				binary.BigEndian.PutUint16(b[70:72], 50) // claims a 50-byte name that isn't present
				return b
			}()},
			wantErr: assert.Error,
		},
		{
			name: "when the declared comment size overruns the buffer returns an error",
			args: args{b: func() []byte {
				b := make([]byte, 74)                    // 72 header + 2 comment-size bytes, no name
				binary.BigEndian.PutUint16(b[72:74], 50) // claims a 50-byte comment that isn't present
				return b
			}()},
			wantErr: assert.Error,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ffif := &FlatFileInformationFork{}
			tt.wantErr(t, ffif.UnmarshalBinary(tt.args.b), fmt.Sprintf("Write(%v)", tt.args.b))
		})
	}
}

func TestFlatFileInformationFork_FriendlyType(t *testing.T) {
	tests := []struct {
		name          string
		typeSignature FourCC
		want          string
	}{
		{
			name:          "known type TEXT",
			typeSignature: "TEXT",
			want:          "Text File",
		},
		{
			name:          "known type APPL",
			typeSignature: "APPL",
			want:          "Application Program",
		},
		{
			name:          "known type SIT!",
			typeSignature: "SIT!",
			want:          "StuffIt Archive",
		},
		{
			name:          "unknown type returns raw signature",
			typeSignature: "JPEG",
			want:          "JPEG",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ffif := &FlatFileInformationFork{
				TypeSignature: tt.typeSignature,
			}
			assert.Equal(t, tt.want, ffif.FriendlyType())
		})
	}
}

func TestFlatFileInformationFork_FriendlyCreator(t *testing.T) {
	tests := []struct {
		name             string
		creatorSignature FourCC
		want             string
	}{
		{
			name:             "known creator HTLC",
			creatorSignature: "HTLC",
			want:             "Hotline",
		},
		{
			name:             "unknown creator returns raw signature",
			creatorSignature: "ogle",
			want:             "ogle",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ffif := &FlatFileInformationFork{
				CreatorSignature: tt.creatorSignature,
			}
			assert.Equal(t, tt.want, ffif.FriendlyCreator())
		})
	}
}

func TestFlatFileInformationFork_SetComment(t *testing.T) {
	tests := []struct {
		name            string
		comment         []byte
		wantComment     []byte
		wantCommentSize [2]byte
	}{
		{
			name:            "sets a short comment",
			comment:         []byte("hello"),
			wantComment:     []byte("hello"),
			wantCommentSize: [2]byte{0x00, 0x05},
		},
		{
			name:            "sets an empty comment",
			comment:         []byte{},
			wantComment:     []byte{},
			wantCommentSize: [2]byte{0x00, 0x00},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ffif := &FlatFileInformationFork{}
			err := ffif.SetComment(tt.comment)
			assert.NoError(t, err)
			assert.Equal(t, tt.wantComment, ffif.Comment)
			encoded, err := ffif.MarshalBinary()
			require.NoError(t, err)
			assert.Equal(t, tt.wantCommentSize[:], encoded[72:74], "the encoded comment size follows the empty name")
		})
	}
}

func TestFlatFileInformationFork_SetCommentLengthLimits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		comment []byte
		wantErr bool
	}{
		{name: "below maximum", comment: bytes.Repeat([]byte("x"), 65534)},
		{name: "maximum", comment: bytes.Repeat([]byte("x"), 65535)},
		{name: "above maximum", comment: bytes.Repeat([]byte("x"), 65536), wantErr: true},
		{name: "multibyte length is measured in bytes", comment: bytes.Repeat([]byte("é"), 32768), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ffif := NewFlatFileInformationFork("file.txt", FileTime{}, FileType{TypeCode: "TEXT", CreatorCode: "TEXT"})
			require.NoError(t, ffif.SetComment([]byte("original comment")))
			original := ffif

			err := ffif.SetComment(tc.comment)

			if tc.wantErr {
				require.Error(t, err)
				assert.Equal(t, original, ffif, "reject oversized comments before changing the information fork")
				return
			}
			require.NoError(t, err)
			encoded, err := ffif.MarshalBinary()
			require.NoError(t, err)
			nameEnd := 72 + len(ffif.Name)
			assert.Equal(t, len(tc.comment), int(binary.BigEndian.Uint16(encoded[nameEnd:nameEnd+2])))
			require.NoError(t, err)
			var decoded FlatFileInformationFork
			require.NoError(t, decoded.UnmarshalBinary(encoded))
			assert.Equal(t, tc.comment, decoded.Comment, "the full comment must survive serialization")
		})
	}
}

func TestFlattenedFileObject_TransferSize(t *testing.T) {
	ffo := func(forks uint16, data, rsrc uint32) *FlattenedFileObject {
		return &FlattenedFileObject{
			ForkCount:               forks,
			FlatFileInformationFork: FlatFileInformationFork{Name: []byte("abc"), Comment: []byte("hi")},
			FlatFileDataForkHeader:  FlatFileForkHeader{ForkType: ForkTypeDATA, DataSize: data},
			FlatFileResForkHeader:   FlatFileForkHeader{ForkType: ForkTypeMACR, DataSize: rsrc},
		}
	}
	// The file header (24), the information fork header (16), the information fork (72 + the
	// name's 3 + the comment length's 2 + the comment's 2) and the data fork header (16).
	const object = 24 + 16 + 72 + 3 + 2 + 2 + 16
	encoded, err := ffo(2, 0, 0).MarshalBinary()
	require.NoError(t, err)
	require.Equal(t, object, len(encoded))

	tests := []struct {
		name string
		ffo  *FlattenedFileObject
		want uint32
	}{
		{"two forks: the object and the data", ffo(2, 100, 50), object + 100},
		{"three forks add the resource fork header and fork", ffo(3, 100, 50), object + 100 + 16 + 50},
		{"a resume's data fork header gives the bytes left", ffo(2, 60, 50), object + 60},
		{"no data", ffo(2, 0, 0), object},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.ffo.TransferSize()
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			b, err := tt.ffo.MarshalBinary()
			require.NoError(t, err)
			sent := len(b) + int(tt.ffo.FlatFileDataForkHeader.DataSize)
			if tt.ffo.ForkCount == 3 {
				sent += 16 + int(tt.ffo.FlatFileResForkHeader.DataSize)
			}
			assert.Equal(t, uint32(sent), got, "the size counts what the headers say follows")
		})
	}

	t.Run("rejects a size over 32 bits", func(t *testing.T) {
		_, err := ffo(3, math.MaxUint32-object, 1).TransferSize()
		assert.Error(t, err)
		_, err = ffo(2, math.MaxUint32-object, 1).TransferSize()
		assert.NoError(t, err, "the resource fork of a two-fork file is not sent")
	})
}

// ReadFrom reads a loosely labelled flattened file object, as servers do: it reads the headers by
// position and checks none of their labels.
func TestFlattenedFileObject_ReadFromAcceptsLooseLabels(t *testing.T) {
	valid := FlattenedFileObject{
		ForkCount:               2,
		FlatFileInformationFork: NewFlatFileInformationFork("a.txt", FileTime{}, FileType{TypeCode: "TEXT", CreatorCode: "ttxt"}),
		FlatFileDataForkHeader:  FlatFileForkHeader{ForkType: ForkTypeDATA, DataSize: 4},
	}
	good, err := valid.MarshalBinary()
	require.NoError(t, err)
	infoHeader := flatFileHeaderLen
	dataHeader := len(good) - flatFileForkHeaderLen

	tests := []struct {
		name   string
		change func(b []byte)
	}{
		{"no format", func(b []byte) { copy(b[0:4], []byte{0, 0, 0, 0}) }},
		{"one fork", func(b []byte) { binary.BigEndian.PutUint16(b[22:24], 1) }},
		{"no forks", func(b []byte) { binary.BigEndian.PutUint16(b[22:24], 0) }},
		{"no information fork type", func(b []byte) { copy(b[infoHeader:], []byte{0, 0, 0, 0}) }},
		{"a compressed information fork", func(b []byte) { binary.BigEndian.PutUint32(b[infoHeader+4:], 1) }},
		{"no data fork type", func(b []byte) { copy(b[dataHeader:], []byte{0, 0, 0, 0}) }},
		{"a compressed data fork", func(b []byte) { binary.BigEndian.PutUint32(b[dataHeader+4:], 1) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := bytes.Clone(good)
			tt.change(b)
			var ffo FlattenedFileObject
			_, err := ffo.ReadFrom(bytes.NewReader(b))
			require.NoError(t, err)
			assert.Equal(t, valid.FlatFileInformationFork.Name, ffo.FlatFileInformationFork.Name)
			assert.Equal(t, uint32(4), ffo.FlatFileDataForkHeader.DataSize)
		})
	}
}

func TestFlattenedFileObject_ReadFromCountsBytes(t *testing.T) {
	ffo := FlattenedFileObject{
		ForkCount:               2,
		FlatFileInformationFork: NewFlatFileInformationFork("a.txt", FileTime{}, FileType{TypeCode: "TEXT", CreatorCode: "ttxt"}),
		FlatFileDataForkHeader:  FlatFileForkHeader{ForkType: ForkTypeDATA},
	}
	b, err := ffo.MarshalBinary()
	require.NoError(t, err)

	var decoded FlattenedFileObject
	n, err := decoded.ReadFrom(bytes.NewReader(append(b, "data"...)))
	require.NoError(t, err)
	assert.Equal(t, int64(len(b)), n, "ReadFrom stops after the data fork header")
	assert.Equal(t, []byte("a.txt"), decoded.FlatFileInformationFork.Name)
}

// The flattened file object as the protocol lays it out, built by hand.
func TestFlattenedFileObject_MarshalBinary_bytes(t *testing.T) {
	date := FileTime{0x07, 0xe8, 0, 0, 0xe0, 0x01, 0x02, 0x03}
	ffo := FlattenedFileObject{
		ForkCount: 3,
		FlatFileInformationFork: FlatFileInformationFork{
			Platform:         PlatformAMAC,
			TypeSignature:    "TEXT",
			CreatorSignature: "ttxt",
			Flags:            0x01020304,
			PlatformFlags:    0x00000100,
			CreateDate:       date,
			ModifyDate:       date,
			NameScript:       0x0102,
			Name:             []byte("a.txt"),
			Comment:          []byte("hi"),
		},
		FlatFileDataForkHeader: FlatFileForkHeader{ForkType: ForkTypeDATA, DataSize: 0x0a0b0c0d},
	}

	info := []byte("AMACTEXTttxt")
	info = append(info, 0x01, 0x02, 0x03, 0x04) // flags
	info = append(info, 0x00, 0x00, 0x01, 0x00) // platform flags
	info = append(info, make([]byte, 32)...)    // reserved
	info = append(info, date[:]...)
	info = append(info, date[:]...)
	info = append(info, 0x01, 0x02) // name script
	info = append(info, 0x00, 0x05) // name size
	info = append(info, "a.txt"...)
	info = append(info, 0x00, 0x02) // comment size
	info = append(info, "hi"...)

	want := []byte("FILP")
	want = append(want, 0x00, 0x01)             // version
	want = append(want, make([]byte, 16)...)    // reserved
	want = append(want, 0x00, 0x03)             // fork count
	want = append(want, "INFO"...)              // information fork header
	want = append(want, 0, 0, 0, 0, 0, 0, 0, 0) // compression, reserved
	want = append(want, 0x00, 0x00, 0x00, byte(len(info)))
	want = append(want, info...)
	want = append(want, "DATA"...) // data fork header
	want = append(want, 0, 0, 0, 0, 0, 0, 0, 0)
	want = append(want, 0x0a, 0x0b, 0x0c, 0x0d)

	got, err := ffo.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, want, got)

	var back FlattenedFileObject
	n, err := back.ReadFrom(bytes.NewReader(got))
	require.NoError(t, err)
	assert.Equal(t, int64(len(got)), n)
	assert.Equal(t, ffo, back)
}

func TestFlatFileForkHeader_bytes(t *testing.T) {
	h := FlatFileForkHeader{ForkType: ForkTypeMACR, CompressionType: 0x01020304, DataSize: 0x0a0b0c0d}
	want := []byte{'M', 'A', 'C', 'R', 1, 2, 3, 4, 0, 0, 0, 0, 0x0a, 0x0b, 0x0c, 0x0d}
	got, err := h.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, want, got)

	var back FlatFileForkHeader
	require.NoError(t, back.UnmarshalBinary(got))
	assert.Equal(t, h, back)
	assert.Error(t, back.UnmarshalBinary(got[:15]))
}

// The decoded fork owns its name and comment: changing the input afterwards changes nothing.
func TestFlatFileInformationFork_UnmarshalBinary_copiesInput(t *testing.T) {
	src := NewFlatFileInformationFork("name", FileTime{}, FileType{TypeCode: "TEXT", CreatorCode: "ttxt"})
	src.Comment = []byte("comment")
	b, err := src.MarshalBinary()
	require.NoError(t, err)

	var got FlatFileInformationFork
	require.NoError(t, got.UnmarshalBinary(b))
	for i := range b {
		b[i] = 'X'
	}
	assert.Equal(t, []byte("name"), got.Name)
	assert.Equal(t, []byte("comment"), got.Comment)
}

func TestFlatFileInformationFork_MarshalBinary_limits(t *testing.T) {
	_, err := FlatFileInformationFork{Name: make([]byte, 65536)}.MarshalBinary()
	require.Error(t, err)
	_, err = FlatFileInformationFork{Comment: make([]byte, 65536)}.MarshalBinary()
	require.Error(t, err)
}
