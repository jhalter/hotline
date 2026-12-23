// Package hotlinetest provides reference implementations of the server side of Hotline
// exchanges, for testing Hotline clients without a full server.
//
// Like net/http/httptest, it favors simplicity over completeness. Files are served from and
// written to a local directory as plain data forks: resource and information forks are not
// stored, and hidden entries (names starting with ".") are skipped.
package hotlinetest

import (
	"encoding"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/jhalter/hotline"
)

// IncompleteSuffix marks a partially uploaded file. ReceiveFolderUpload asks the client to
// resume a file when root holds a copy with this suffix.
const IncompleteSuffix = ".incomplete"

// FolderItemCount returns the number of items ServeFolderDownload sends for root: every file
// and folder below it, not counting hidden entries or root itself.
func FolderItemCount(root string) (int, error) {
	count := 0
	err := walkFolder(root, func(string, string, fs.DirEntry) error {
		count++
		return nil
	})
	return count, err
}

// walkFolder calls fn for each non-hidden entry below root, parents before children, with the
// entry's full path and its slash-separated path relative to root.
func walkFolder(root string, fn func(fullPath, relPath string, d fs.DirEntry) error) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		return fn(p, filepath.ToSlash(rel), d)
	})
}

// ServeFolderDownload sends the folder at root to a client over rw, as a server does once it
// has read the hotline.TransferHeader for a folder download. It honors the client's request to
// skip or resume each file.
func ServeFolderDownload(rw io.ReadWriter, root string) error {
	action := make([]byte, 2)
	if _, err := io.ReadFull(rw, action); err != nil {
		return fmt.Errorf("read opening action: %w", err)
	}

	return walkFolder(root, func(fullPath, relPath string, d fs.DirEntry) error {
		header := hotline.FileHeader{Path: hotline.NewFilePath(strings.Split(relPath, "/")...), IsFolder: d.IsDir()}
		if err := writeBinary(rw, header); err != nil {
			return fmt.Errorf("send item header %q: %w", relPath, err)
		}
		if _, err := io.ReadFull(rw, action); err != nil {
			return fmt.Errorf("read action for %q: %w", relPath, err)
		}

		var offset int64
		switch hotline.FolderAction(binary.BigEndian.Uint16(action)) {
		case hotline.FolderActionNextFile:
			return nil
		case hotline.FolderActionResumeFile:
			var resume hotline.FileResumeData
			if err := readSized(rw, resume.UnmarshalBinary); err != nil {
				return fmt.Errorf("read resume data for %q: %w", relPath, err)
			}
			if len(resume.Forks) > 0 {
				offset = int64(resume.Forks[0].Offset)
			}
		case hotline.FolderActionSendFile:
		default:
			return fmt.Errorf("unexpected action %v for %q", action, relPath)
		}
		if d.IsDir() {
			return nil
		}

		if err := sendFile(rw, fullPath, d.Name(), offset); err != nil {
			return fmt.Errorf("send %q: %w", relPath, err)
		}

		// The client asks for the next item once it has the file.
		if _, err := io.ReadFull(rw, action); err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("read action after %q: %w", relPath, err)
		}
		return nil
	})
}

// sendFile writes the transfer size, flattened file object and data fork of the file at
// fullPath, starting offset bytes into the data.
func sendFile(w io.Writer, fullPath, name string, offset int64) error {
	f, err := os.Open(fullPath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // read-only: a close error loses nothing
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if offset < 0 || offset > info.Size() {
		return fmt.Errorf("resume offset %d is outside the file", offset)
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}

	ffo, err := FileObject(name, info, info.Size()-offset)
	if err != nil {
		return err
	}
	size, err := ffo.TransferSize()
	if err != nil {
		return err
	}
	if _, err := w.Write(binary.BigEndian.AppendUint32(nil, size)); err != nil {
		return err
	}
	if err := writeBinary(w, ffo); err != nil {
		return err
	}
	_, err = io.CopyN(w, f, int64(ffo.FlatFileDataForkHeader.DataSize)) // as announced, even if the file grew
	return err
}

// FileObject returns the flattened file object for a plain file with dataSize bytes of data
// to send, typed from its name's extension. It returns an error if dataSize is negative or does
// not fit in the 32 bits a fork's size takes.
func FileObject(name string, info fs.FileInfo, dataSize int64) (*hotline.FlattenedFileObject, error) {
	if dataSize < 0 || dataSize > math.MaxUint32 {
		return nil, fmt.Errorf("data fork of %d bytes cannot be sent: a fork's size is 32 bits", dataSize)
	}
	ft := hotline.FileTypeFromFilename(name)
	return &hotline.FlattenedFileObject{
		ForkCount:               2,
		FlatFileInformationFork: hotline.NewFlatFileInformationFork(name, hotline.NewFileTime(info.ModTime()), ft),
		FlatFileDataForkHeader:  hotline.FlatFileForkHeader{ForkType: hotline.ForkTypeDATA, DataSize: uint32(dataSize)},
	}, nil
}

// ReceiveFolderUpload receives itemCount items from a client into the folder at root, as a
// server does once it has read the hotline.TransferHeader for a folder upload. It creates root
// if needed, skips files already present in full and asks the client to resume files that have a
// partial copy named with IncompleteSuffix.
func ReceiveFolderUpload(rw io.ReadWriter, root string, itemCount int) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	if err := writeAction(rw, hotline.FolderActionNextFile); err != nil {
		return err
	}

	for i := range itemCount {
		header, err := readFileHeader(rw)
		if err != nil {
			return fmt.Errorf("read header of item %d: %w", i+1, err)
		}
		if header.Path.Len() == 0 {
			return fmt.Errorf("item %d has an empty path", i+1)
		}
		itemPath, err := localPath(root, header.Path)
		if err != nil {
			return fmt.Errorf("item %d: %w", i+1, err)
		}

		if header.IsFolder {
			if err := os.MkdirAll(itemPath, 0o755); err != nil {
				return err
			}
			if err := writeAction(rw, hotline.FolderActionNextFile); err != nil {
				return err
			}
			continue
		}

		if err := receiveFile(rw, itemPath); err != nil {
			return fmt.Errorf("item %d: %w", i+1, err)
		}
	}
	return nil
}

// receiveFile tells the client whether to send, resume or skip the file at itemPath, then
// receives it.
func receiveFile(rw io.ReadWriter, itemPath string) error {
	if _, err := os.Stat(itemPath); err == nil {
		return writeAction(rw, hotline.FolderActionNextFile)
	}

	incomplete := itemPath + IncompleteSuffix
	partial, err := os.Stat(incomplete)
	switch {
	case err == nil:
		if partial.Size() > math.MaxUint32 {
			return fmt.Errorf("partial file %s of %d bytes is too large to resume", incomplete, partial.Size())
		}
		if err := writeAction(rw, hotline.FolderActionResumeFile); err != nil {
			return err
		}
		resume, err := hotline.FileResumeData{
			Forks: []hotline.ForkInfo{{Fork: hotline.ForkTypeDATA, Offset: uint32(partial.Size())}},
		}.MarshalBinary()
		if err != nil {
			return err
		}
		if _, err := rw.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(resume))), resume...)); err != nil {
			return err
		}
	case errors.Is(err, fs.ErrNotExist):
		if err := writeAction(rw, hotline.FolderActionSendFile); err != nil {
			return err
		}
	default:
		return err
	}

	var transferSize [4]byte
	if _, err := io.ReadFull(rw, transferSize[:]); err != nil {
		return fmt.Errorf("read transfer size: %w", err)
	}
	f, err := os.OpenFile(incomplete, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	receiveErr := hotline.ReceiveFile(rw, hotline.ForkWriters{Data: f})
	if err := errors.Join(receiveErr, f.Close()); err != nil {
		return err
	}
	if err := os.Rename(incomplete, itemPath); err != nil {
		return err
	}
	return writeAction(rw, hotline.FolderActionNextFile)
}

// readFileHeader reads a folder item header: its 2-byte size, then the rest of it.
func readFileHeader(r io.Reader) (hotline.FileHeader, error) {
	var size [2]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return hotline.FileHeader{}, err
	}
	b := make([]byte, 2+int(binary.BigEndian.Uint16(size[:])))
	copy(b, size[:])
	if _, err := io.ReadFull(r, b[2:]); err != nil {
		return hotline.FileHeader{}, err
	}
	var h hotline.FileHeader
	err := h.UnmarshalBinary(b)
	return h, err
}

// errInvalidPath reports a path item that does not name a single entry inside its parent.
var errInvalidPath = errors.New("invalid path item")

// localPath returns where the item at p goes under root. Each name in p must name a single entry
// inside its parent: it may not be empty, "." or "..", or contain a path separator or NUL.
func localPath(root string, p hotline.FilePath) (string, error) {
	elems := []string{root}
	for _, item := range p.Items {
		name := string(item.Name)
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
			return "", fmt.Errorf("%w: %q", errInvalidPath, name)
		}
		elems = append(elems, name)
	}
	return filepath.Join(elems...), nil
}

// writeBinary encodes m and writes it to w.
func writeBinary(w io.Writer, m encoding.BinaryMarshaler) error {
	b, err := m.MarshalBinary()
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func writeAction(w io.Writer, action hotline.FolderAction) error {
	_, err := w.Write(action.Bytes())
	return err
}

// readSized reads a 2-byte length followed by that many bytes, and passes the bytes to decode.
func readSized(r io.Reader, decode func([]byte) error) error {
	var size [2]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return err
	}
	b := make([]byte, binary.BigEndian.Uint16(size[:]))
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return decode(b)
}
