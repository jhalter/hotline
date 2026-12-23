package hotline

import (
	"encoding"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUnmarshalBinary_Truncated checks that decoders reject every prefix of a valid encoding
// that ends inside a fixed field or a length-prefixed value, instead of panicking.
func TestUnmarshalBinary_Truncated(t *testing.T) {
	user := User{ID: 1, Icon: 2, Flags: 0, Name: "alice"}
	file := FileNameWithInfo{Name: []byte("readme.txt")}
	articles := NewsArtListData{ID: 1, Name: "n", Description: "d", Articles: []NewsArtList{{ID: 2, Title: "t", Poster: "p", ArticleSize: 3}}}
	article := NewsArtList{ID: 2, Title: "t", Poster: "p", ArticleSize: 3}
	path := NewFilePath("a", "bc")
	header := FileHeader{Path: NewFilePath("a", "bc")}
	resume := FileResumeData{Forks: []ForkInfo{{Fork: ForkTypeDATA, Offset: 1}}}
	forkHeader := FlatFileForkHeader{ForkType: ForkTypeDATA, DataSize: 1}
	category := NewsCategoryListData15{Type: NewsCategory, Name: "General"}
	transfer := TransferHeader{RefNum: [4]byte{1, 2, 3, 4}, DataSize: 5}

	tests := []struct {
		name    string
		encoded encoding.BinaryMarshaler
		decoder func() encoding.BinaryUnmarshaler
	}{
		{"User", user, func() encoding.BinaryUnmarshaler { return &User{} }},
		{"FileNameWithInfo", file, func() encoding.BinaryUnmarshaler { return &FileNameWithInfo{} }},
		{"NewsArtListData", articles, func() encoding.BinaryUnmarshaler { return &NewsArtListData{} }},
		{"NewsCategoryListData15", category, func() encoding.BinaryUnmarshaler { return &NewsCategoryListData15{} }},
		{"NewsArtList", article, func() encoding.BinaryUnmarshaler { return &NewsArtList{} }},
		{"FilePath", path, func() encoding.BinaryUnmarshaler { return &FilePath{} }},
		{"FileHeader", header, func() encoding.BinaryUnmarshaler { return &FileHeader{} }},
		{"FileResumeData", resume, func() encoding.BinaryUnmarshaler { return &FileResumeData{} }},
		{"FlatFileForkHeader", forkHeader, func() encoding.BinaryUnmarshaler { return &FlatFileForkHeader{} }},
		{"TransferHeader", transfer, func() encoding.BinaryUnmarshaler { return &TransferHeader{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := tt.encoded.MarshalBinary()
			require.NoError(t, err)
			require.NoError(t, tt.decoder().UnmarshalBinary(b), "the full encoding decodes")
			for cut := range len(b) {
				if cut == 0 && tt.name == "FilePath" {
					continue // no bytes at all is the root folder
				}
				assert.NotPanics(t, func() {
					assert.Error(t, tt.decoder().UnmarshalBinary(b[:cut]), "prefix of %d of %d bytes", cut, len(b))
				})
			}
		})
	}
}

func TestServerRecord_UnmarshalBinary(t *testing.T) {
	b := []byte{
		10, 0, 0, 1, // IP
		0x15, 0x7c, // port 5500
		0, 3, // users
		0x15, 0x7d, // TLS port 5501
		4, 'n', 'a', 'm', 'e',
		4, 'd', 'e', 's', 'c',
	}
	var s ServerRecord
	require.NoError(t, s.UnmarshalBinary(b))
	assert.Equal(t, "10.0.0.1:5500", s.Addr())
	assert.Equal(t, uint16(0x157d), s.TLSPort)
	assert.Equal(t, "name", s.Name)
	assert.Equal(t, "desc", s.Description)

	for cut := range len(b) {
		assert.NotPanics(t, func() {
			assert.Error(t, (&ServerRecord{}).UnmarshalBinary(b[:cut]), "prefix of %d bytes", cut)
		})
	}
}

// UnmarshalBinary must copy what it keeps, so reusing the input buffer cannot change a decoded value.
func TestUnmarshalBinary_DoesNotAliasInput(t *testing.T) {
	scribble := func(b []byte) {
		for i := range b {
			b[i] = 0xEE
		}
	}

	t.Run("User", func(t *testing.T) {
		b, err := User{ID: 1, Icon: 2, Flags: 3, Name: "alice"}.MarshalBinary()
		require.NoError(t, err)
		var u User
		require.NoError(t, u.UnmarshalBinary(b))
		scribble(b)
		assert.Equal(t, uint16(2), u.Icon)
		assert.Equal(t, UserFlags(3), u.Flags)
		assert.Equal(t, "alice", u.Name)
	})

	t.Run("FileNameWithInfo", func(t *testing.T) {
		in := FileNameWithInfo{Name: []byte("file.txt")}
		b, err := in.MarshalBinary()
		require.NoError(t, err)
		var f FileNameWithInfo
		require.NoError(t, f.UnmarshalBinary(b))
		scribble(b)
		assert.Equal(t, []byte("file.txt"), f.Name)
	})

	t.Run("FilePath", func(t *testing.T) {
		b := []byte{0, 1, 0, 0, 3, 'd', 'i', 'r'}
		var fp FilePath
		require.NoError(t, fp.UnmarshalBinary(b))
		scribble(b)
		assert.Equal(t, []byte("dir"), fp.Items[0].Name)
	})

	t.Run("ServerRecord", func(t *testing.T) {
		b := []byte{127, 0, 0, 1, 0x15, 0x7c, 0, 3, 0, 0, 2, 'h', 'i', 2, 'y', 'o'}
		var s ServerRecord
		require.NoError(t, s.UnmarshalBinary(b))
		scribble(b)
		assert.Equal(t, "hi", s.Name)
		assert.Equal(t, "yo", s.Description)
	})
}

func TestFilePath_UnmarshalBinaryReplacesItems(t *testing.T) {
	var fp FilePath
	require.NoError(t, fp.UnmarshalBinary([]byte{0, 2, 0, 0, 1, 'a', 0, 0, 1, 'b'}))
	require.NoError(t, fp.UnmarshalBinary([]byte{0, 1, 0, 0, 1, 'c'}))
	require.Len(t, fp.Items, 1)
	assert.Equal(t, []byte("c"), fp.Items[0].Name)
}
