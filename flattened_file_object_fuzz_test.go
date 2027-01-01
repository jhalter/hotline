package hotline

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

// sampleFFOBytes encodes a small flattened file object (FILP header, INFO fork header,
// information fork, DATA fork header) — the layout that ReadFrom parses off the wire.
func sampleFFOBytes(t interface{ Fatal(...any) }) []byte {
	ffo := FlattenedFileObject{
		ForkCount: 2,
		Info:      NewInfoFork("testfile.txt", FileTime{}, FileType{TypeCode: "TEXT", CreatorCode: "TTXT"}),
		DataHeader: ForkHeader{
			ForkType: "DATA",
			DataSize: 5,
		},
	}
	b, err := ffo.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// FuzzInfoForkUnmarshal feeds raw untrusted bytes to the information fork
// decoder, which parses the metadata section of client file uploads.
func FuzzInfoForkUnmarshal(f *testing.F) {
	fork := NewInfoFork("testfile.txt", FileTime{}, FileType{TypeCode: "TEXT", CreatorCode: "TTXT"})
	forkBytes, err := fork.MarshalBinary()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(forkBytes)
	f.Add(forkBytes[:infoForkMinLen]) // fixed-size section only
	f.Add([]byte{})                   // empty

	f.Fuzz(func(t *testing.T, data []byte) {
		var f InfoFork
		if err := f.UnmarshalBinary(data); err != nil {
			return
		}
		// A successfully decoded fork must re-encode without panicking.
		_, err := f.MarshalBinary()
		require.NoError(t, err)
	})
}

// FuzzFlattenedFileObjectReadFrom feeds raw untrusted bytes to the flattened file object
// parser — the entry point for decoding client file uploads on the transfer port.
func FuzzFlattenedFileObjectReadFrom(f *testing.F) {
	sample := sampleFFOBytes(f)
	f.Add(sample)
	f.Add(sample[:24]) // FILP header only
	// Information fork header declaring an absurd size (previously triggered an unbounded allocation).
	huge := bytes.Clone(sample)
	copy(huge[36:40], []byte{0xff, 0xff, 0xff, 0xff})
	f.Add(huge)

	f.Fuzz(func(_ *testing.T, data []byte) {
		var ffo FlattenedFileObject
		_, _ = ffo.ReadFrom(bytes.NewReader(data)) // must not panic or over-allocate
	})
}

// TestFlattenedFileObject_ReadFrom_RoundTrip pins that ReadFrom can parse what MarshalBinary encodes.
func TestFlattenedFileObject_ReadFrom_RoundTrip(t *testing.T) {
	sample := sampleFFOBytes(t)

	var ffo FlattenedFileObject
	_, err := ffo.ReadFrom(bytes.NewReader(sample))
	require.NoError(t, err)

	require.Equal(t, []byte("FILP"), sample[0:4])
	require.Equal(t, uint16(2), ffo.ForkCount)
	require.Equal(t, []byte("testfile.txt"), ffo.Info.Name)
	require.Equal(t, ForkTypeDATA, ffo.DataHeader.ForkType)
	require.Equal(t, int64(5), ffo.dataSize())
}

// TestFlattenedFileObject_ReadFrom_RejectsOversizedInfoFork pins the untrusted-size guard.
func TestFlattenedFileObject_ReadFrom_RejectsOversizedInfoFork(t *testing.T) {
	sample := sampleFFOBytes(t)
	copy(sample[36:40], []byte{0xff, 0xff, 0xff, 0xff})

	var ffo FlattenedFileObject
	_, err := ffo.ReadFrom(bytes.NewReader(sample))
	require.ErrorContains(t, err, "exceeds maximum")
}
