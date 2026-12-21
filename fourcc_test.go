package hotline

import (
	"encoding"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncodersRefuseCodesThatAreNotFourBytes(t *testing.T) {
	for name, m := range map[string]encoding.BinaryMarshaler{
		"file list type":    FileNameWithInfo{Type: "TXT", Creator: "ttxt"},
		"file list creator": FileNameWithInfo{Type: "TEXT", Creator: "ttxt!"},
		"platform":          FlatFileInformationFork{Platform: "MAC", TypeSignature: "TEXT", CreatorSignature: "ttxt"},
		"info fork type":    NewFlatFileInformationFork("a", FileTime{}, FileType{TypeCode: "TEXTS", CreatorCode: "ttxt"}),
		"info fork creator": NewFlatFileInformationFork("a", FileTime{}, FileType{TypeCode: "TEXT", CreatorCode: "tt"}),
		"fork header":       FlatFileForkHeader{ForkType: "DAT"},
		"data fork header":  FlattenedFileObject{FlatFileDataForkHeader: FlatFileForkHeader{ForkType: "DATAS"}},
		"resume fork":       FileResumeData{Forks: []ForkInfo{{Fork: "DAT", Offset: 1}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := m.MarshalBinary()
			assert.ErrorContains(t, err, "not 4")
		})
	}
}

func TestAnEmptyCodeIsFourZeroBytes(t *testing.T) {
	b, err := FileNameWithInfo{Name: []byte("x")}.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, make([]byte, 8), b[:8])

	var got FileNameWithInfo
	require.NoError(t, got.UnmarshalBinary(b))
	assert.Equal(t, FourCC("\x00\x00\x00\x00"), got.Type, "decoders keep the bytes")
	assert.Equal(t, FourCC("\x00\x00\x00\x00"), got.Creator)
}

func TestCodesRoundTrip(t *testing.T) {
	want := NewFlatFileInformationFork("a", NewFileTime(sampleDate), FileType{TypeCode: "SIT!", CreatorCode: "SIT\xa5"})
	b, err := want.MarshalBinary()
	require.NoError(t, err)

	var got FlatFileInformationFork
	require.NoError(t, got.UnmarshalBinary(b))
	assert.Equal(t, PlatformAMAC, got.Platform)
	assert.Equal(t, FourCC("SIT!"), got.TypeSignature)
	assert.Equal(t, FourCC("SIT\xa5"), got.CreatorSignature, "codes may hold any byte")
	assert.Equal(t, want.ModifyDate, got.ModifyDate)
}

func TestFileTypeFromFilenameDefaultsToText(t *testing.T) {
	for _, name := range []string{"", "README", "notes.unknown"} {
		assert.Equal(t, FileType{TypeCode: "TEXT", CreatorCode: "TTXT"}, FileTypeFromFilename(name), name)
	}
	assert.Equal(t, FileType{TypeCode: "SIT!", CreatorCode: "SIT!"}, FileTypeFromFilename("a.SIT"))
}
