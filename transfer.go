package hotline

import (
	"fmt"
	"io"
)

// ForkWriters says where ReceiveFile writes each fork of a file. A nil writer discards its fork.
// To count progress, wrap Data and Rsrc in a writer that counts.
type ForkWriters struct {
	Data io.Writer // The data fork: the file's contents
	Rsrc io.Writer // The resource fork, if the file has one
	Info io.Writer // The information fork, encoded as by FlatFileInformationFork.MarshalBinary
}

// ReceiveFile reads a flattened file object from r, as a client sends it when uploading, and
// writes its forks to w.
func ReceiveFile(r io.Reader, w ForkWriters) error {
	data, rsrc, info := orDiscard(w.Data), orDiscard(w.Rsrc), orDiscard(w.Info)

	var ffo FlattenedFileObject
	if _, err := ffo.ReadFrom(r); err != nil {
		return fmt.Errorf("read flattened file object: %w", err)
	}

	// Write the information fork
	infoBytes, err := ffo.FlatFileInformationFork.MarshalBinary()
	if err != nil {
		return fmt.Errorf("encode the information fork: %w", err)
	}
	if _, err := info.Write(infoBytes); err != nil {
		return fmt.Errorf("write the information fork: %w", err)
	}

	if _, err = io.CopyN(data, r, ffo.dataSize()); err != nil {
		return fmt.Errorf("copy file data to partial file: %w", err)
	}

	if ffo.ForkCount == 3 {
		if ffo.FlatFileResForkHeader, err = readForkHeader(r); err != nil {
			return fmt.Errorf("read resource fork header: %w", err)
		}

		if _, err = io.CopyN(rsrc, r, ffo.rsrcSize()); err != nil {
			return fmt.Errorf("read resource fork: %w", err)
		}
	}
	return nil
}

func orDiscard(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}
