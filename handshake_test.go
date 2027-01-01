package hotline

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAcceptHandshake_shortRead(t *testing.T) {
	for n := range len(ClientHandshake) {
		var out bytes.Buffer
		rw := struct {
			io.Reader
			io.Writer
		}{strings.NewReader(ClientHandshake[:n]), &out}
		want := io.ErrUnexpectedEOF
		if n == 0 {
			want = io.EOF
		}
		require.ErrorIs(t, AcceptHandshake(rw), want, "cut at byte %d", n)
		assert.Empty(t, out.Bytes())
	}
}

func TestAcceptHandshakeFragmentedReads(t *testing.T) {
	var output bytes.Buffer
	rw := struct {
		io.Reader
		io.Writer
	}{iotest.OneByteReader(strings.NewReader(ClientHandshake)), &output}
	if err := AcceptHandshake(rw); err != nil {
		t.Fatal(err)
	}
	if output.String() != ServerHandshake {
		t.Fatalf("unexpected handshake response: %x", output.Bytes())
	}
}

// AcceptHandshake answers as Hotline Server 1.9.1 does: nothing to another protocol, error code 1
// to a sub-protocol or version it does not go on with, and 0 to the rest.
func TestAcceptHandshake(t *testing.T) {
	tests := []struct {
		name      string
		handshake string
		answer    string
		ok        bool
	}{
		{"version 1 sub-version 2", "TRTPHOTL\x00\x01\x00\x02", "TRTP\x00\x00\x00\x00", true},
		{"sub-version 3", "TRTPHOTL\x00\x01\x00\x03", "TRTP\x00\x00\x00\x00", true},
		{"sub-version 256", "TRTPHOTL\x00\x01\x01\x00", ServerHandshake, true},
		{"another protocol", "XXXXHOTL\x00\x01\x00\x02", "", false},
		{"another sub-protocol", "TRTPABCD\x00\x01\x00\x02", "TRTP\x00\x00\x00\x01", false},
		{"version 2", "TRTPHOTL\x00\x02\x00\x02", "TRTP\x00\x00\x00\x01", false},
		{"version 0", "TRTPHOTL\x00\x00\x00\x02", "TRTP\x00\x00\x00\x01", false},
		{"sub-version 1", "TRTPHOTL\x00\x01\x00\x01", "TRTP\x00\x00\x00\x01", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			rw := struct {
				io.Reader
				io.Writer
			}{strings.NewReader(tt.handshake), &out}
			err := AcceptHandshake(rw)
			if tt.ok {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrInvalidHandshake)
			}
			assert.Equal(t, tt.answer, out.String())
		})
	}
}

func TestHandshakeConstants(t *testing.T) {
	assert.Equal(t, []byte{'T', 'R', 'T', 'P', 'H', 'O', 'T', 'L', 0, 1, 0, 2}, []byte(ClientHandshake))
	assert.Equal(t, []byte{'T', 'R', 'T', 'P', 0, 0, 0, 0}, []byte(ServerHandshake))
}
