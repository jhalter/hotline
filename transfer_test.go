package hotline

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// upload returns a flattened file object for a file named name holding data, as a client sends it.
func upload(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	ffo := FlattenedFileObject{
		ForkCount:  2,
		Info:       NewInfoFork(name, FileTime{}, FileTypeFromFilename(name)),
		DataHeader: ForkHeader{ForkType: ForkTypeDATA, DataSize: uint32(len(data))},
	}
	b, err := ffo.MarshalBinary()
	require.NoError(t, err)
	return append(b, data...)
}

func TestReceiveFileWritesEachFork(t *testing.T) {
	var data, info bytes.Buffer
	require.NoError(t, ReceiveFile(bytes.NewReader(upload(t, "a.txt", []byte("hello"))), ForkWriters{Data: &data, Info: &info}))
	assert.Equal(t, "hello", data.String())

	var fork InfoFork
	require.NoError(t, fork.UnmarshalBinary(info.Bytes()))
	assert.Equal(t, "a.txt", string(fork.Name))
}

func TestReceiveFileDiscardsForksWithNoWriter(t *testing.T) {
	r := bytes.NewReader(upload(t, "a.txt", []byte("hello")))
	require.NoError(t, ReceiveFile(r, ForkWriters{}))
	assert.Zero(t, r.Len(), "the whole upload is consumed")
}

// The fork after the data fork of a three-fork file is read as the resource fork, whatever its
// header's labels, as servers read it.
func TestReceiveFileReadsTheResourceForkByPosition(t *testing.T) {
	ffo := FlattenedFileObject{
		ForkCount:  3,
		Info:       NewInfoFork("a", FileTime{}, FileTypeFromFilename("a")),
		DataHeader: ForkHeader{ForkType: ForkTypeDATA, DataSize: 2},
	}
	object, err := ffo.MarshalBinary()
	require.NoError(t, err)
	send := func(h ForkHeader) error {
		rsrc, err := h.MarshalBinary()
		require.NoError(t, err)
		b := append(append(bytes.Clone(object), "hi"...), rsrc...)
		var got bytes.Buffer
		err = ReceiveFile(bytes.NewReader(append(b, "rs"...)), ForkWriters{Rsrc: &got})
		if err == nil {
			assert.Equal(t, "rs", got.String())
		}
		return err
	}

	require.NoError(t, send(ForkHeader{ForkType: ForkTypeMACR, DataSize: 2}))
	require.NoError(t, send(ForkHeader{DataSize: 2}), "no type")
	require.NoError(t, send(ForkHeader{ForkType: ForkTypeMACR, CompressionType: 1, DataSize: 2}), "compressed")
}
