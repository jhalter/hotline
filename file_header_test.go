package hotline

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileHeader_MarshalBinary(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header FileHeader
		want   []byte
	}{
		{
			name:   "file",
			header: FileHeader{Path: NewFilePath("foo")},
			want: []byte{
				0x00, 0x0a, // size of what follows
				0x00, 0x00, // type: file
				0x00, 0x01, // path item count
				0x00, 0x00, // reserved
				0x03, 'f', 'o', 'o',
			},
		},
		{
			name:   "folder",
			header: FileHeader{Path: NewFilePath("a", "bc"), IsFolder: true},
			want: []byte{
				0x00, 0x0d,
				0x00, 0x01, // type: folder
				0x00, 0x02,
				0x00, 0x00, 0x01, 'a',
				0x00, 0x00, 0x02, 'b', 'c',
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.header.MarshalBinary()
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)

			var back FileHeader
			require.NoError(t, back.UnmarshalBinary(got))
			assert.Equal(t, tc.header, back)
		})
	}
}

func TestFileHeader_MarshalBinary_nameLimit(t *testing.T) {
	_, err := FileHeader{Path: NewFilePath(string(make([]byte, 256)))}.MarshalBinary()
	require.Error(t, err)
}

// The size must cover the rest of the header exactly.
func TestFileHeader_UnmarshalBinary_sizeMismatch(t *testing.T) {
	var h FileHeader
	require.Error(t, h.UnmarshalBinary([]byte{0x00, 0x0b, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x03, 'f', 'o', 'o'}))
}
