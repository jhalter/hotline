package hotline

import (
	"encoding/binary"
	"fmt"
	"math"
)

// FileResumeData tells the other side of a transfer how much of each fork it already has, so the
// transfer can resume from there.
type FileResumeData struct {
	Forks []ForkOffset
}

// ForkOffset is the point from which to resume one fork.
type ForkOffset struct {
	Fork   FourCC // ForkTypeDATA, ForkTypeINFO or ForkTypeMACR
	Offset uint32 // Number of bytes of the fork already transferred
}

// resumeDataFormat identifies file resume data: "RFLT".
const resumeDataFormat = "RFLT"

// resumeDataHeaderLen is the length of the fields before the fork list: the format, version,
// 34 reserved bytes and the fork count.
const resumeDataHeaderLen = 42

// forkOffsetLen is the length of one fork's entry: its type, offset and 8 reserved bytes.
const forkOffsetLen = 16

// MarshalBinary encodes the resume data. It returns an error if there are more than 65535 forks,
// or a fork type is not four bytes.
func (frd FileResumeData) MarshalBinary() ([]byte, error) {
	if len(frd.Forks) > math.MaxUint16 {
		return nil, fmt.Errorf("file resume data of %d forks exceeds the %d fork limit", len(frd.Forks), math.MaxUint16)
	}
	b := make([]byte, 0, resumeDataHeaderLen+len(frd.Forks)*forkOffsetLen)
	b = append(b, resumeDataFormat...)
	b = binary.BigEndian.AppendUint16(b, 1) // version
	b = append(b, make([]byte, 34)...)      // reserved
	b = binary.BigEndian.AppendUint16(b, uint16(len(frd.Forks)))
	for _, f := range frd.Forks {
		var err error
		if b, err = appendFourCC(b, "fork type", f.Fork); err != nil {
			return nil, err
		}
		b = binary.BigEndian.AppendUint32(b, f.Offset)
		b = append(b, make([]byte, 8)...) // reserved
	}
	return b, nil
}

// UnmarshalBinary decodes resume data, replacing any forks frd held.
func (frd *FileResumeData) UnmarshalBinary(b []byte) error {
	if len(b) < resumeDataHeaderLen {
		return fmt.Errorf("file resume data too short: %d bytes, need at least %d", len(b), resumeDataHeaderLen)
	}

	forkCount := int(binary.BigEndian.Uint16(b[40:42]))
	if need := resumeDataHeaderLen + forkCount*forkOffsetLen; len(b) < need {
		return fmt.Errorf("file resume data truncated: %d bytes, need %d for %d forks", len(b), need, forkCount)
	}

	var forks []ForkOffset
	if forkCount > 0 {
		forks = make([]ForkOffset, forkCount)
	}
	for i := range forks {
		entry := b[resumeDataHeaderLen+i*forkOffsetLen:]
		forks[i] = ForkOffset{
			Fork:   fourCC(entry[0:4]),
			Offset: binary.BigEndian.Uint32(entry[4:8]),
		}
	}
	frd.Forks = forks
	return nil
}
