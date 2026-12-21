package hotline

import (
	"encoding/binary"
	"fmt"
	"io"
)

var HTXF = [4]byte{0x48, 0x54, 0x58, 0x46} // (HTXF) is the only supported transfer protocol

func ReceiveFile(r io.Reader, targetFile, resForkFile, infoFork, counterWriter io.Writer) error {
	var ffo FlattenedFileObject
	if _, err := ffo.ReadFrom(r); err != nil {
		return fmt.Errorf("read flatted file object: %v", err)
	}

	// Write the information fork
	info, err := ffo.FlatFileInformationFork.MarshalBinary()
	if err != nil {
		return fmt.Errorf("encode the information fork: %v", err)
	}
	if _, err := infoFork.Write(info); err != nil {
		return fmt.Errorf("write the information fork: %v", err)
	}

	if _, err = io.CopyN(targetFile, io.TeeReader(r, counterWriter), ffo.dataSize()); err != nil {
		return fmt.Errorf("copy file data to partial file: %v", err)
	}

	if ffo.FlatFileHeader.ForkCount == [2]byte{0, 3} {
		if err := binary.Read(r, binary.BigEndian, &ffo.FlatFileResForkHeader); err != nil {
			return fmt.Errorf("read resource fork header: %v", err)
		}

		if _, err = io.CopyN(resForkFile, io.TeeReader(r, counterWriter), ffo.rsrcSize()); err != nil {
			return fmt.Errorf("read resource fork: %v", err)
		}
	}
	return nil
}
