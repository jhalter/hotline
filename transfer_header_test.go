package hotline

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTransferHeader(t *testing.T) {
	tests := []struct {
		name    string
		header  TransferHeader
		encoded []byte
	}{
		{
			name:    "file upload",
			header:  TransferHeader{RefNum: [4]byte{1, 2, 3, 4}, DataSize: 0x01020304},
			encoded: []byte{'H', 'T', 'X', 'F', 1, 2, 3, 4, 1, 2, 3, 4, 0, 0, 0, 0},
		},
		{
			name:    "folder",
			header:  TransferHeader{RefNum: [4]byte{1, 2, 3, 4}, Type: TransferTypeFolder},
			encoded: []byte{'H', 'T', 'X', 'F', 1, 2, 3, 4, 0, 0, 0, 0, 0, 1, 0, 0},
		},
		{
			name:    "banner",
			header:  TransferHeader{RefNum: [4]byte{1, 2, 3, 4}, Type: TransferTypeBanner},
			encoded: []byte{'H', 'T', 'X', 'F', 1, 2, 3, 4, 0, 0, 0, 0, 0, 2, 0, 0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := tt.header.MarshalBinary()
			require.NoError(t, err)
			assert.Equal(t, tt.encoded, b)
			assert.Len(t, b, TransferHeaderSize)

			got := TransferHeader{RefNum: [4]byte{9, 9, 9, 9}, DataSize: 9, Type: 9}
			require.NoError(t, got.UnmarshalBinary(append(b, "trailing"...)))
			assert.Equal(t, tt.header, got)
		})
	}
}

func TestTransferHeader_UnmarshalBinaryChecksOnlyTheProtocol(t *testing.T) {
	h := TransferHeader{DataSize: 7}
	require.Error(t, h.UnmarshalBinary([]byte("HTRK\x01\x02\x03\x04\x00\x00\x00\x00\x00\x00\x00\x00")))
	assert.Equal(t, TransferHeader{DataSize: 7}, h, "a refused header changes nothing")

	require.NoError(t, h.UnmarshalBinary([]byte("HTXF\x01\x02\x03\x04\x00\x00\x00\x00\x00\x09\xff\xff")))
	assert.Equal(t, TransferHeader{RefNum: [4]byte{1, 2, 3, 4}, Type: 9}, h, "an unknown type and reserved bytes are accepted")
}

// FuzzTransferHeaderUnmarshal feeds raw untrusted bytes to the decoder of the first thing a server
// reads on a transfer connection.
func FuzzTransferHeaderUnmarshal(f *testing.F) {
	f.Add([]byte("HTXF\x01\x02\x03\x04\x00\x00\x00\x05\x00\x01\x00\x00"))
	f.Add([]byte("HTXF\x01\x02\x03\x04\x00\x00\x00\x05\x00\x01\xff\xff")) // reserved bytes that are not zero
	f.Add([]byte("HTXF"))
	f.Add([]byte("GET / HTTP/1.0\r\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		var h TransferHeader
		if err := h.UnmarshalBinary(data); err != nil {
			assert.Equal(t, TransferHeader{}, h)
			return
		}
		b, err := h.MarshalBinary()
		require.NoError(t, err)
		assert.Equal(t, data[:14], b[:14], "all but the reserved bytes are reproduced")
		assert.Equal(t, []byte{0, 0}, b[14:])
	})
}
