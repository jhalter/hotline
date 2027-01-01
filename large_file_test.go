package hotline_test

import (
	"math"
	"testing"

	"github.com/jhalter/hotline"
	"github.com/stretchr/testify/require"
)

func TestCapabilities(t *testing.T) {
	for _, tc := range []struct {
		bits hotline.Capabilities
		wire []byte
	}{
		{1, []byte{0, 1}}, {65537, []byte{0, 1, 0, 1}}, {1<<40 | 1, []byte{0, 0, 1, 0, 0, 0, 0, 1}},
	} {
		require.Equal(t, tc.wire, tc.bits.Field().Data)
		require.Equal(t, tc.bits, hotline.ParseCapabilities(tc.wire))
	}
	require.Zero(t, hotline.ParseCapabilities(nil))
	require.Equal(t, hotline.CapabilityLargeFiles, hotline.ParseCapabilities([]byte{1}))
	require.Equal(t, hotline.CapabilityLargeFiles, hotline.ParseCapabilities([]byte{255, 0, 0, 0, 0, 0, 0, 0, 1}))
}

func TestLoginNegotiatesOnlyOfferedCapabilities(t *testing.T) {
	for _, test := range []struct{ offer, reply, want hotline.Capabilities }{
		{0, 1, 0}, {1, 0, 0}, {1, 2, 0}, {1, 3, 1},
	} {
		var fields []hotline.Field
		if test.reply != 0 {
			fields = append(fields, test.reply.Field())
		}
		c, _, tx := pipeClient(t, hotline.Config{Capabilities: test.offer}, fields...)
		data := tx.Field(hotline.FieldCapabilities).Data
		require.Equal(t, test.offer == 0, data == nil)
		require.Equal(t, test.offer, hotline.ParseCapabilities(data))
		require.Equal(t, test.want, c.Capabilities())
	}
}

func TestLargeDownloadWire(t *testing.T) {
	ref := [4]byte{0, 0, 0xab, 0xcd}
	require.Equal(t, []byte("HTXF\x00\x00\xab\xcd\xff\xff\xff\xff\x00\x00\x00\x01"), hotline.LargeDownloadHeader(ref, math.MaxUint32))
	// The community proposal's 24-byte HTXF example.
	require.Equal(t, []byte("HTXF\x00\x00\xab\xcd\x00\x00\x00\x00\x00\x00\x00\x03\x00\x00\x00\x01\x40\x00\x00\x66"), hotline.LargeDownloadHeader(ref, 0x140000066))
	f := hotline.FlattenedFileObject{ForkCount: 3}
	f.DataHeader.ForkType = hotline.ForkTypeDATA
	f.DataHeader.SetLargeSize(1<<32 + 5)
	h, err := f.DataHeader.MarshalBinary()
	require.NoError(t, err)
	require.Equal(t, []byte("DATA\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x05"), h)
	f.ResourceHeader.SetLargeSize(2 << 32)
	size, err := f.LargeTransferSize()
	require.NoError(t, err)
	small, err := f.TransferSize()
	require.NoError(t, err)
	require.Equal(t, uint64(small)+3<<32, size)
	f.ResourceHeader.SetLargeSize(math.MaxInt64)
	_, err = f.LargeTransferSize()
	require.Error(t, err)
}
