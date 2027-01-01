package hotlinetest

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhalter/hotline"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	}
}

func action(a hotline.FolderAction) []byte { return a.Bytes() }

// serve runs fn on one end of a pipe and returns the other end and fn's result.
func serve(t *testing.T, fn func(net.Conn) error) (net.Conn, <-chan error) {
	t.Helper()
	server, client := net.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- fn(server)
		_ = server.Close()
	}()
	t.Cleanup(func() { _ = client.Close() })
	return client, done
}

func wait(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("server did not finish")
		return nil
	}
}

func TestServeFolderDownload(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"a.txt":          "alpha",
		"sub/b.txt":      "bravo",
		"sub/resume.txt": "0123456789",
		".hidden/x.txt":  "hidden",
		".DS_Store":      "junk",
	})
	require.NoError(t, os.Mkdir(filepath.Join(root, "empty"), 0o755))

	count, err := FolderItemCount(root)
	require.NoError(t, err)
	assert.Equal(t, 5, count) // a.txt, empty, sub, sub/b.txt, sub/resume.txt

	conn, done := serve(t, func(c net.Conn) error { return ServeFolderDownload(c, root) })
	_, err = conn.Write(action(hotline.FolderActionNextFile))
	require.NoError(t, err)

	got := map[string]string{}
	for range count {
		header, err := readItemHeader(conn)
		require.NoError(t, err)
		name := strings.Join(header.Path, "/")

		if header.IsFolder {
			got[name+"/"] = ""
			_, err = conn.Write(action(hotline.FolderActionSendFile))
			require.NoError(t, err)
			continue
		}
		if name == "sub/resume.txt" {
			resume, err := hotline.FileResumeData{Forks: []hotline.ForkOffset{{Fork: hotline.ForkTypeDATA, Offset: 4}}}.MarshalBinary()
			require.NoError(t, err)
			msg := append(action(hotline.FolderActionResumeFile), binary.BigEndian.AppendUint16(nil, uint16(len(resume)))...)
			_, err = conn.Write(append(msg, resume...))
			require.NoError(t, err)
		} else {
			_, err = conn.Write(action(hotline.FolderActionSendFile))
			require.NoError(t, err)
		}

		var size [4]byte
		_, err = io.ReadFull(conn, size[:])
		require.NoError(t, err)
		var ffo hotline.FlattenedFileObject
		_, err = ffo.ReadFrom(conn)
		require.NoError(t, err)
		data := make([]byte, ffo.DataHeader.DataSize)
		_, err = io.ReadFull(conn, data)
		require.NoError(t, err)
		got[name] = string(data)
		_, err = conn.Write(action(hotline.FolderActionNextFile))
		require.NoError(t, err)
	}
	require.NoError(t, wait(t, done))

	assert.Equal(t, map[string]string{
		"a.txt":          "alpha",
		"empty/":         "",
		"sub/":           "",
		"sub/b.txt":      "bravo",
		"sub/resume.txt": "456789",
	}, got)
}

// sendItem writes a folder upload item header.
func sendItem(t *testing.T, w io.Writer, relPath string, isDir bool) {
	t.Helper()
	header := hotline.FolderItemHeader{Path: strings.Split(relPath, "/"), IsFolder: isDir}
	require.NoError(t, writeBinary(w, header))
}

// sendFileData writes the transfer size, flattened file object and data for content.
func sendFileData(t *testing.T, w io.Writer, name string, content []byte) {
	t.Helper()
	info := fakeInfo{name: name, size: int64(len(content))}
	ffo, err := FileObject(name, info, int64(len(content)))
	require.NoError(t, err)
	size, err := ffo.TransferSize()
	require.NoError(t, err)
	_, err = w.Write(binary.BigEndian.AppendUint32(nil, size))
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, writeBinary(&buf, ffo))
	buf.Write(content)
	_, err = w.Write(buf.Bytes())
	require.NoError(t, err)
}

func readAction(t *testing.T, r io.Reader) hotline.FolderAction {
	t.Helper()
	var b [2]byte
	_, err := io.ReadFull(r, b[:])
	require.NoError(t, err)
	return hotline.FolderAction(binary.BigEndian.Uint16(b[:]))
}

func TestReceiveFolderUpload(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Album")
	writeFiles(t, root, map[string]string{
		"exists.txt":                  "server copy",
		"part.txt" + IncompleteSuffix: "first ",
	})

	conn, done := serve(t, func(c net.Conn) error { return ReceiveFolderUpload(c, root, 4) })
	require.Equal(t, hotline.FolderActionNextFile, readAction(t, conn))

	sendItem(t, conn, "tracks", true)
	require.Equal(t, hotline.FolderActionNextFile, readAction(t, conn))

	sendItem(t, conn, "tracks/one.txt", false)
	require.Equal(t, hotline.FolderActionSendFile, readAction(t, conn))
	sendFileData(t, conn, "one.txt", []byte("track one"))
	require.Equal(t, hotline.FolderActionNextFile, readAction(t, conn))

	sendItem(t, conn, "exists.txt", false)
	require.Equal(t, hotline.FolderActionNextFile, readAction(t, conn))

	sendItem(t, conn, "part.txt", false)
	require.Equal(t, hotline.FolderActionResumeFile, readAction(t, conn))
	var resume hotline.FileResumeData
	require.NoError(t, readSized(conn, resume.UnmarshalBinary))
	require.Len(t, resume.Forks, 1)
	assert.Equal(t, hotline.ForkOffset{Fork: hotline.ForkTypeDATA, Offset: uint32(len("first "))}, resume.Forks[0])
	sendFileData(t, conn, "part.txt", []byte("second"))
	require.Equal(t, hotline.FolderActionNextFile, readAction(t, conn))

	require.NoError(t, wait(t, done))
	for name, want := range map[string]string{
		"tracks/one.txt": "track one",
		"exists.txt":     "server copy",
		"part.txt":       "first second",
	} {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		require.NoError(t, err)
		assert.Equal(t, want, string(b), name)
	}
}

func TestReceiveFolderUploadRejectsUnsafePaths(t *testing.T) {
	root := t.TempDir()
	conn, done := serve(t, func(c net.Conn) error { return ReceiveFolderUpload(c, root, 1) })
	readAction(t, conn)
	sendItem(t, conn, "../escape.txt", false)
	_ = conn.Close()
	err := wait(t, done)
	require.ErrorIs(t, err, errInvalidPath)
}

type fakeInfo struct {
	os.FileInfo
	name string
	size int64
}

func (f fakeInfo) Name() string       { return f.name }
func (f fakeInfo) Size() int64        { return f.size }
func (f fakeInfo) ModTime() time.Time { return time.Unix(0, 0) }

// FileObject refuses a data fork whose size does not fit in 32 bits, rather than announcing the
// size wrapped.
func TestFileObjectRefusesAForkOver4GiB(t *testing.T) {
	info := fakeInfo{name: "big", size: 1 << 32}
	_, err := FileObject("big", info, 1<<32)
	require.Error(t, err)
	_, err = FileObject("big", info, -1)
	require.Error(t, err)
	ffo, err := FileObject("big", info, 1<<32-1)
	require.NoError(t, err)
	assert.Equal(t, uint32(1<<32-1), ffo.DataHeader.DataSize)
}

func TestServeFolderDownloadSkip(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"skip.txt": "not requested"})
	var in, out bytes.Buffer
	in.Write(action(hotline.FolderActionNextFile))
	in.Write(action(hotline.FolderActionNextFile))
	require.NoError(t, ServeFolderDownload(testStream{&in, &out}, root))
	header, err := readItemHeader(&out)
	require.NoError(t, err)
	assert.Equal(t, hotline.FilePath{"skip.txt"}, header.Path)
	assert.Empty(t, out.Bytes(), "a skipped item has no transfer size or data")
}

func TestServeFolderDownloadErrors(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"file": "abc"})
	next := action(hotline.FolderActionNextFile)
	resume := action(hotline.FolderActionResumeFile)
	pastEnd, err := hotline.FileResumeData{
		Forks: []hotline.ForkOffset{{Fork: hotline.ForkTypeDATA, Offset: 4}},
	}.MarshalBinary()
	require.NoError(t, err)
	sized := append(binary.BigEndian.AppendUint16(nil, uint16(len(pastEnd))), pastEnd...)
	for _, tc := range []struct {
		name  string
		input [][]byte
		want  string
	}{
		{"missing opening action", nil, "read opening action"},
		{"missing item action", [][]byte{next}, "read action for"},
		{"unknown action", [][]byte{next, {0, 99}}, "unexpected action"},
		{"missing resume length", [][]byte{next, resume}, "read resume data"},
		{"truncated resume", [][]byte{next, resume, {0, 2, 0}}, "read resume data"},
		{"resume past end", [][]byte{next, resume, sized}, "resume offset 4"},
		{"truncated next action", [][]byte{next, action(hotline.FolderActionSendFile), {0}}, "read action after"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := bytes.NewReader(bytes.Join(tc.input, nil))
			err := ServeFolderDownload(testStream{in, io.Discard}, root)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestReceiveFolderUploadInterrupted(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "file")
	var in, out bytes.Buffer
	sendItem(t, &in, "file", false)
	sendFileData(t, &in, "file", []byte("abcdef"))
	in.Truncate(in.Len() - 3)
	err := ReceiveFolderUpload(testStream{&in, &out}, root, 1)
	require.ErrorIs(t, err, io.EOF)
	assert.NoFileExists(t, path)
	partial, err := os.ReadFile(path + IncompleteSuffix)
	require.NoError(t, err)
	assert.Equal(t, "abc", string(partial))

	in.Reset()
	out.Reset()
	sendItem(t, &in, "file", false)
	sendFileData(t, &in, "file", []byte("def"))
	require.NoError(t, ReceiveFolderUpload(testStream{&in, &out}, root, 1))
	require.Equal(t, hotline.FolderActionNextFile, readAction(t, &out))
	require.Equal(t, hotline.FolderActionResumeFile, readAction(t, &out))
	var resume hotline.FileResumeData
	require.NoError(t, readSized(&out, resume.UnmarshalBinary))
	assert.Equal(t, []hotline.ForkOffset{{Fork: hotline.ForkTypeDATA, Offset: 3}}, resume.Forks)
	assert.Equal(t, hotline.FolderActionNextFile, readAction(t, &out))
	complete, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "abcdef", string(complete))
	assert.NoFileExists(t, path+IncompleteSuffix)
}

func TestReceiveFolderUploadErrors(t *testing.T) {
	empty, err := (hotline.FolderItemHeader{}).MarshalBinary()
	require.NoError(t, err)
	var file bytes.Buffer
	sendItem(t, &file, "file", false)
	for _, tc := range []struct {
		name  string
		input []byte
		want  string
	}{
		{"short length", []byte{0}, "read header of item 1"},
		{"short header", []byte{0, 4, 0}, "read header of item 1"},
		{"empty path", empty, "empty path"},
		{"missing size", file.Bytes(), "read transfer size"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			err := ReceiveFolderUpload(testStream{bytes.NewReader(tc.input), io.Discard}, root, 1)
			require.ErrorContains(t, err, tc.want)
			entries, err := os.ReadDir(root)
			require.NoError(t, err)
			assert.Empty(t, entries)
		})
	}
}

// disconnectAfter simulates a peer that stops reading after a byte budget.
type disconnectAfter int

func (w *disconnectAfter) Write(p []byte) (int, error) {
	n := min(int(*w), len(p))
	*w -= disconnectAfter(n)
	if n < len(p) {
		return n, io.ErrClosedPipe
	}
	return n, nil
}

func TestServeFolderDownloadDisconnect(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"file": "abc"})
	var header bytes.Buffer
	sendItem(t, &header, "file", false)
	for _, tc := range []struct {
		name  string
		limit int
	}{
		{"item header", 0},
		{"transfer size", header.Len()},
		{"file metadata", header.Len() + 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var in bytes.Buffer
			in.Write(action(hotline.FolderActionNextFile))
			in.Write(action(hotline.FolderActionSendFile))
			out := disconnectAfter(tc.limit)
			require.ErrorIs(t, ServeFolderDownload(testStream{&in, &out}, root), io.ErrClosedPipe)
		})
	}
}

func TestReceiveFolderUploadDisconnect(t *testing.T) {
	for _, tc := range []struct {
		name   string
		folder bool
		resume bool
		limit  disconnectAfter
	}{
		{"opening action", false, false, 0},
		{"folder acknowledgement", true, false, 2},
		{"send action", false, false, 2},
		{"resume action", false, true, 2},
		{"resume data", false, true, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.resume {
				writeFiles(t, root, map[string]string{"item" + IncompleteSuffix: "abc"})
			}
			var in bytes.Buffer
			sendItem(t, &in, "item", tc.folder)
			err := ReceiveFolderUpload(testStream{&in, &tc.limit}, root, 1)
			require.ErrorIs(t, err, io.ErrClosedPipe)
			if tc.resume {
				data, err := os.ReadFile(filepath.Join(root, "item"+IncompleteSuffix))
				require.NoError(t, err)
				assert.Equal(t, "abc", string(data))
			}
		})
	}
}

func TestFolderTransferFilesystemErrors(t *testing.T) {
	root := t.TempDir()
	_, err := FolderItemCount(filepath.Join(root, "missing"))
	require.ErrorIs(t, err, os.ErrNotExist)

	// Neither the upload root nor a child folder can replace a regular file.
	writeFiles(t, root, map[string]string{"existing": "original"})
	path := filepath.Join(root, "existing")
	var in bytes.Buffer
	rw := testStream{&in, io.Discard}
	require.Error(t, ReceiveFolderUpload(rw, path, 1))
	sendItem(t, &in, "existing", true)
	require.Error(t, ReceiveFolderUpload(rw, root, 1))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "original", string(data))
}
