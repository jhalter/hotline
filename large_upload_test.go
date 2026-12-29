package hotline

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLargeUploadHeaderAndDigest(t *testing.T) {
	b := bytes.Repeat([]byte("a"), 70000)
	d, err := UploadDigest(bytes.NewReader(b), 70000, 65536)
	require.NoError(t, err)
	sum := sha256.Sum256(append(binary.BigEndian.AppendUint64(nil, 70000), b[4464:]...))
	require.Equal(t, sum[:], d[8:])
	require.Equal(t, uint64(65536), d.Window())
	_, err = UploadDigest(bytes.NewReader(b), 70000, 3)
	require.Error(t, err)
	for _, tc := range []struct {
		size   uint64
		ffo    bool
		digest *PartialDigest
		flags  uint32
		n      int
	}{
		{12, false, nil, 1, 16}, {1 << 32, true, nil, 11, 24}, {12, true, &d, 13, 56}, {1 << 32, false, &d, 7, 64},
	} {
		h := LargeUploadHeader([4]byte{}, tc.size, tc.ffo, tc.digest)
		require.Len(t, h, tc.n)
		require.Equal(t, tc.flags, binary.BigEndian.Uint32(h[12:]))
		if tc.flags&TransferSize64 != 0 {
			require.Zero(t, binary.BigEndian.Uint32(h[8:]))
			require.Equal(t, tc.size, binary.BigEndian.Uint64(h[16:]))
		}
		if tc.digest != nil {
			require.Equal(t, d[:], h[len(h)-len(d):])
		}
	}
}

func TestReceiveLargeFile(t *testing.T) {
	wire := upload(t, "foo", []byte("hello"))
	n := int64(len(wire))
	for _, declared := range []int64{-1, 0, n - 1, n, n + 1} {
		err := ReceiveLargeFile(bytes.NewReader(wire), ForkWriters{}, declared)
		require.Equal(t, declared == -1 || declared == n, err == nil)
	}
	for _, off := range []int{0, 24, 28, len(wire) - 21, len(wire) - 17} {
		bad := bytes.Clone(wire)
		bad[off] ^= 1
		require.Error(t, ReceiveLargeFile(bytes.NewReader(bad), ForkWriters{}, n))
	}
}
