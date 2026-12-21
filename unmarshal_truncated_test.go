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
	user := User{ID: [2]byte{0, 1}, Icon: []byte{0, 2}, Flags: []byte{0, 0}, Name: "alice"}
	file := FileNameWithInfo{Name: []byte("readme.txt")}
	file.NameSize = [2]byte{0, 10}
	articles := NewsArtListData{ID: [4]byte{1}, Name: []byte("n"), Description: []byte("d"), NewsArtList: []byte{}}
	category := NewsCategoryListData15{Type: NewsCategory, Name: "General"}

	tests := []struct {
		name    string
		encoded encoding.BinaryMarshaler
		decoder func() encoding.BinaryUnmarshaler
	}{
		{"User", user, func() encoding.BinaryUnmarshaler { return &User{} }},
		{"FileNameWithInfo", file, func() encoding.BinaryUnmarshaler { return &FileNameWithInfo{} }},
		{"NewsArtListData", articles, func() encoding.BinaryUnmarshaler { return &NewsArtListData{} }},
		{"NewsCategoryListData15", category, func() encoding.BinaryUnmarshaler { return &NewsCategoryListData15{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := tt.encoded.MarshalBinary()
			require.NoError(t, err)
			require.NoError(t, tt.decoder().UnmarshalBinary(b), "the full encoding decodes")
			for cut := range len(b) {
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
	assert.Equal(t, [2]byte{0x15, 0x7d}, s.TLSPort)
	assert.Equal(t, []byte("name"), s.Name)
	assert.Equal(t, []byte("desc"), s.Description)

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
		b, err := User{ID: [2]byte{0, 1}, Icon: []byte{0, 2}, Flags: []byte{0, 3}, Name: "alice"}.MarshalBinary()
		require.NoError(t, err)
		var u User
		require.NoError(t, u.UnmarshalBinary(b))
		scribble(b)
		assert.Equal(t, []byte{0, 2}, u.Icon)
		assert.Equal(t, []byte{0, 3}, u.Flags)
		assert.Equal(t, "alice", u.Name)
	})

	t.Run("FileNameWithInfo", func(t *testing.T) {
		in := FileNameWithInfo{Name: []byte("file.txt")}
		in.NameSize = [2]byte{0, 8}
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
		assert.Equal(t, []byte("hi"), s.Name)
		assert.Equal(t, []byte("yo"), s.Description)
	})
}

func TestFilePath_UnmarshalBinaryReplacesItems(t *testing.T) {
	var fp FilePath
	require.NoError(t, fp.UnmarshalBinary([]byte{0, 2, 0, 0, 1, 'a', 0, 0, 1, 'b'}))
	require.NoError(t, fp.UnmarshalBinary([]byte{0, 1, 0, 0, 1, 'c'}))
	require.Len(t, fp.Items, 1)
	assert.Equal(t, []byte("c"), fp.Items[0].Name)
}
