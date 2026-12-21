package hotline

import (
	"bytes"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilePathComponentLengths(t *testing.T) {
	for _, size := range []int{0, 1, 252, 253, 254, 255} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			name := bytes.Repeat([]byte{'x'}, size)
			component := append([]byte{0, 0, byte(size)}, name...)
			var fp FilePath
			err := fp.UnmarshalBinary(append([]byte{0, 1}, component...))
			require.NoError(t, err)
			require.Len(t, fp.Items, 1)
			assert.Equal(t, name, fp.Items[0].Name)
		})
	}
}

func TestFilePathRejectsTruncatedComponents(t *testing.T) {
	for _, size := range []int{1, 252, 253, 254, 255} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			component := append([]byte{0, 0, byte(size)}, bytes.Repeat([]byte{'x'}, size-1)...)
			var fp FilePath
			err := fp.UnmarshalBinary(append([]byte{0, 1}, component...))
			require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		})
	}
	for _, data := range [][]byte{{0, 1}, {0, 1, 0}, {0, 1, 0, 0}, {0, 2, 0, 0, 1, 'x'}} {
		var fp FilePath
		err := fp.UnmarshalBinary(data)
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	}
	var fp FilePath
	require.Error(t, fp.UnmarshalBinary([]byte{0}), "a lone byte is not an item count")
}

func FuzzFilePathUnmarshal(f *testing.F) {
	f.Add([]byte{0, 1, 0, 0, 1, 'x'})
	f.Add([]byte{0, 1, 0, 0, 255})
	f.Add(append([]byte{0, 1, 0, 0, 255}, bytes.Repeat([]byte{'x'}, 255)...))
	f.Fuzz(func(t *testing.T, data []byte) {
		var fp FilePath
		err := fp.UnmarshalBinary(data)
		if err != nil {
			return
		}
		require.Equal(t, fp.Len(), len(fp.Items))
		if len(data) == 0 {
			return // the root path, which has no encoded form of its own
		}
		// Whatever decodes re-encodes to the bytes it came from, less any trailing data.
		b, err := fp.MarshalBinary()
		require.NoError(t, err)
		require.Equal(t, data[:len(b)], b)
	})
}
