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
	"os"
	"path/filepath"
	"strings"

	"github.com/jhalter/go-hotline"
	textencoding "golang.org/x/text/encoding"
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
// has read the HTXF handshake for a folder download. It honors the client's request to skip or
// resume each file.
func ServeFolderDownload(rw io.ReadWriter, root string) error {
	action := make([]byte, 2)
	if _, err := io.ReadFull(rw, action); err != nil {
		return fmt.Errorf("read opening action: %w", err)
	}

	return walkFolder(root, func(fullPath, relPath string, d fs.DirEntry) error {
		header := hotline.NewFileHeader(relPath, d.IsDir())
		if err := writeBinary(rw, header); err != nil {
			return fmt.Errorf("send item header %q: %w", relPath, err)
		}
		if _, err := io.ReadFull(rw, action); err != nil {
			return fmt.Errorf("read action for %q: %w", relPath, err)
		}

		var offset int64
		switch binary.BigEndian.Uint16(action) {
		case hotline.DlFldrActionNextFile:
			return nil
		case hotline.DlFldrActionResumeFile:
			var resume hotline.FileResumeData
			if err := readSized(rw, resume.UnmarshalBinary); err != nil {
				return fmt.Errorf("read resume data for %q: %w", relPath, err)
			}
			if len(resume.ForkInfoList) > 0 {
				offset = int64(binary.BigEndian.Uint32(resume.ForkInfoList[0].DataSize[:]))
			}
		case hotline.DlFldrActionSendFile:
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

	ffo := FileObject(name, info, info.Size()-offset)
	if _, err := w.Write(ffo.TransferSize(0)); err != nil {
		return err
	}
	if err := writeBinary(w, ffo); err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}

// FileObject returns the flattened file object for a plain file with dataSize bytes of data
// to send, typed from its name's extension.
func FileObject(name string, info fs.FileInfo, dataSize int64) *hotline.FlattenedFileObject {
	ft := hotline.FileTypeFromFilename(name)
	ffo := &hotline.FlattenedFileObject{
		FlatFileHeader: hotline.FlatFileHeader{
			Format:    hotline.FormatFILP,
			Version:   [2]byte{0, 1},
			ForkCount: [2]byte{0, 2},
		},
		FlatFileInformationFork: hotline.NewFlatFileInformationFork(name, hotline.NewTime(info.ModTime()), ft.TypeCode, ft.CreatorCode),
	}
	ffo.FlatFileInformationForkHeader = hotline.FlatFileForkHeader{
		ForkType: hotline.ForkTypeINFO,
		DataSize: ffo.FlatFileInformationFork.Size(),
	}
	ffo.FlatFileDataForkHeader = hotline.FlatFileForkHeader{ForkType: hotline.ForkTypeDATA}
	binary.BigEndian.PutUint32(ffo.FlatFileDataForkHeader.DataSize[:], uint32(dataSize))
	return ffo
}

// ReceiveFolderUpload receives itemCount items from a client into the folder at root, as a
// server does once it has read the HTXF handshake for a folder upload. It creates root if
// needed, skips files already present in full and asks the client to resume files that have a
// partial copy named with IncompleteSuffix.
func ReceiveFolderUpload(rw io.ReadWriter, root string, itemCount int) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	if err := writeAction(rw, hotline.DlFldrActionNextFile); err != nil {
		return err
	}

	for i := range itemCount {
		var head [6]byte // payload size, folder flag, path item count
		if _, err := io.ReadFull(rw, head[:]); err != nil {
			return fmt.Errorf("read header of item %d: %w", i+1, err)
		}
		size := binary.BigEndian.Uint16(head[0:2])
		if size < 4 {
			return fmt.Errorf("item %d header size %d is too small", i+1, size)
		}
		encodedPath := make([]byte, 2+int(size)-4)
		copy(encodedPath, head[4:6])
		if _, err := io.ReadFull(rw, encodedPath[2:]); err != nil {
			return fmt.Errorf("read path of item %d: %w", i+1, err)
		}
		itemPath, err := hotline.ReadPath(root, encodedPath, nil, textencoding.Nop.NewDecoder())
		if err != nil {
			return fmt.Errorf("item %d: %w", i+1, err)
		}
		if filepath.Clean(itemPath) == filepath.Clean(root) {
			return fmt.Errorf("item %d has an empty path", i+1)
		}

		if head[3] == 1 { // folder
			if err := os.MkdirAll(itemPath, 0o755); err != nil {
				return err
			}
			if err := writeAction(rw, hotline.DlFldrActionNextFile); err != nil {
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
		return writeAction(rw, hotline.DlFldrActionNextFile)
	}

	incomplete := itemPath + IncompleteSuffix
	partial, err := os.Stat(incomplete)
	switch {
	case err == nil:
		if err := writeAction(rw, hotline.DlFldrActionResumeFile); err != nil {
			return err
		}
		offset := binary.BigEndian.AppendUint32(nil, uint32(partial.Size()))
		resume, err := hotline.NewFileResumeData([]hotline.ForkInfoList{*hotline.NewForkInfoList(offset)}).BinaryMarshal()
		if err != nil {
			return err
		}
		if _, err := rw.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(resume))), resume...)); err != nil {
			return err
		}
	case errors.Is(err, fs.ErrNotExist):
		if err := writeAction(rw, hotline.DlFldrActionSendFile); err != nil {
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
	receiveErr := hotline.ReceiveFile(rw, f, io.Discard, io.Discard, io.Discard)
	if err := errors.Join(receiveErr, f.Close()); err != nil {
		return err
	}
	if err := os.Rename(incomplete, itemPath); err != nil {
		return err
	}
	return writeAction(rw, hotline.DlFldrActionNextFile)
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

func writeAction(w io.Writer, action uint16) error {
	_, err := w.Write(binary.BigEndian.AppendUint16(nil, action))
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
