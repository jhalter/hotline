package hotline

import (
	"encoding"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UnmarshalBinary is covered in decode_test.go. This file covers the constructors, the marshal
// path, encode↔decode symmetry.

// resumeBytes builds resume data by hand, as the protocol lays it out, for the given forks and
// offsets.
func resumeBytes(forks ...ForkOffset) []byte {
	b := []byte("RFLT")
	b = append(b, 0, 1)                // version
	b = append(b, make([]byte, 34)...) // reserved
	b = binary.BigEndian.AppendUint16(b, uint16(len(forks)))
	for _, f := range forks {
		b = append(b, f.Fork[:]...)
		b = binary.BigEndian.AppendUint32(b, f.Offset)
		b = append(b, make([]byte, 8)...) // reserved
	}
	return b
}

func TestFileResumeData_MarshalBinary(t *testing.T) {
	forks := []ForkOffset{{Fork: ForkTypeDATA, Offset: 5}, {Fork: ForkTypeMACR, Offset: 0x01020304}}
	b, err := FileResumeData{Forks: forks}.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, resumeBytes(forks...), b)
	assert.Len(t, b, resumeDataHeaderLen+2*forkOffsetLen)
}

// FileResumeData implements the standard interfaces, so generic encoders can use it.
var (
	_ encoding.BinaryMarshaler   = FileResumeData{}
	_ encoding.BinaryUnmarshaler = (*FileResumeData)(nil)
)

func TestFileResumeData_RoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		forks []ForkOffset
	}{
		{
			name:  "two forks",
			forks: []ForkOffset{{Fork: ForkTypeDATA, Offset: 5}, {Fork: ForkTypeINFO, Offset: 0x100}},
		},
		{
			name: "three forks",
			forks: []ForkOffset{
				{Fork: ForkTypeDATA, Offset: 5},
				{Fork: ForkTypeINFO, Offset: 0x100},
				{Fork: ForkTypeMACR, Offset: 1},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := FileResumeData{Forks: tt.forks}.MarshalBinary()
			require.NoError(t, err)

			var decoded FileResumeData
			require.NoError(t, decoded.UnmarshalBinary(b))
			assert.Equal(t, tt.forks, decoded.Forks)
		})
	}
}

// Decoding replaces the forks held, rather than adding to them.
func TestFileResumeData_UnmarshalBinary_replaces(t *testing.T) {
	b := resumeBytes(ForkOffset{Fork: ForkTypeDATA, Offset: 7})
	var frd FileResumeData
	require.NoError(t, frd.UnmarshalBinary(b))
	require.NoError(t, frd.UnmarshalBinary(b))
	assert.Equal(t, []ForkOffset{{Fork: ForkTypeDATA, Offset: 7}}, frd.Forks)
}

// The fork count is two bytes: a count of 256 or more is read in full, not by its low byte.
func TestFileResumeData_UnmarshalBinary_fullForkCount(t *testing.T) {
	forks := make([]ForkOffset, 257)
	for i := range forks {
		forks[i] = ForkOffset{Fork: ForkTypeDATA, Offset: uint32(i)}
	}
	var frd FileResumeData
	require.NoError(t, frd.UnmarshalBinary(resumeBytes(forks...)))
	assert.Len(t, frd.Forks, 257)
}
