package hotline

import (
	"errors"
	"fmt"
	"io"
	"math"
)

// ForkWriters directs the output of [ReceiveFile] and [ReceiveLargeFile].
// A nil writer discards its fork.
// To count progress, wrap Data and Rsrc in a writer that counts.
type ForkWriters struct {
	Data io.Writer // The data fork: the file's contents
	Rsrc io.Writer // The resource fork, if the file has one
	Info io.Writer // The information fork, encoded as by InfoFork.MarshalBinary
}

// ReceiveFile reads a flattened file object from r, as a client sends it when uploading, and
// writes its forks to w.
func ReceiveFile(r io.Reader, w ForkWriters) error {
	return receiveFile(r, w, false, -1)
}

// ReceiveLargeFile streams one flattened object after both peers have
// negotiated [CapabilityLargeFiles]. wireSize is its
// exact handshake length, or -1 for an item inside a folder, where the four
// byte size is advisory and the fork headers alone delimit the object.
func ReceiveLargeFile(r io.Reader, w ForkWriters, wireSize int64) error {
	if wireSize < -1 {
		return fmt.Errorf("invalid wire size %d", wireSize)
	}
	if wireSize >= 0 {
		r = io.LimitReader(r, wireSize)
	}
	return receiveFile(r, w, true, wireSize)
}

func receiveFile(r io.Reader, w ForkWriters, large bool, wireSize int64) error {
	data, rsrc, info := orDiscard(w.Data), orDiscard(w.Rsrc), orDiscard(w.Info)

	var ffo FlattenedFileObject
	n, err := ffo.readFrom(r, large)
	if err != nil {
		return fmt.Errorf("read flattened file object: %w", err)
	}

	dataSize := ffo.dataSize()
	if large {
		if ffo.ForkCount == 3 {
			n += forkHeaderLen
		}
		if ffo.DataHeader.LargeSize() > uint64(math.MaxInt64-n) {
			return errors.New("data fork too large")
		}
		dataSize = int64(ffo.DataHeader.LargeSize())
		n += dataSize
		if wireSize >= 0 && (n > wireSize || (ffo.ForkCount == 2 && n != wireSize)) {
			return fmt.Errorf("data fork inconsistent with transfer length %d", wireSize)
		}
	}
	infoBytes, err := ffo.Info.MarshalBinary()
	if err != nil {
		return fmt.Errorf("encode the information fork: %w", err)
	}
	if _, err := info.Write(infoBytes); err != nil {
		return fmt.Errorf("write the information fork: %w", err)
	}

	if _, err = io.CopyN(data, r, dataSize); err != nil {
		return fmt.Errorf("copy file data to partial file: %w", err)
	}

	if ffo.ForkCount == 3 {
		if ffo.ResourceHeader, err = readForkHeader(r); err != nil {
			return fmt.Errorf("read resource fork header: %w", err)
		}

		resourceSize := ffo.rsrcSize()
		if large {
			if ffo.ResourceHeader.ForkType != ForkTypeMACR || ffo.ResourceHeader.LargeSize() > uint64(math.MaxInt64-n) {
				return errors.New("invalid large resource fork header")
			}
			resourceSize = int64(ffo.ResourceHeader.LargeSize())
			if wireSize >= 0 && n+resourceSize != wireSize {
				return fmt.Errorf("resource fork inconsistent with transfer length %d", wireSize)
			}
		}
		if _, err = io.CopyN(rsrc, r, resourceSize); err != nil {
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
