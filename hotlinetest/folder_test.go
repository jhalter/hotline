package hotlinetest

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jhalter/go-hotline"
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

func action(a uint16) []byte { return binary.BigEndian.AppendUint16(nil, a) }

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
	_, err = conn.Write(action(hotline.DlFldrActionNextFile))
	require.NoError(t, err)

	got := map[string]string{}
	for range count {
		var head [4]byte
		_, err := io.ReadFull(conn, head[:])
		require.NoError(t, err)
		encoded := make([]byte, binary.BigEndian.Uint16(head[0:2])-2)
		_, err = io.ReadFull(conn, encoded)
		require.NoError(t, err)
		var fp hotline.FilePath
		err = fp.UnmarshalBinary(encoded)
		require.NoError(t, err)
		var name string
		for _, item := range fp.Items {
			name = filepath.ToSlash(filepath.Join(name, string(item.Name)))
		}

		if head[3] == 1 {
			got[name+"/"] = ""
			_, err = conn.Write(action(hotline.DlFldrActionSendFile))
			require.NoError(t, err)
			continue
		}
		if name == "sub/resume.txt" {
			resume, err := hotline.NewFileResumeData([]hotline.ForkInfoList{*hotline.NewForkInfoList([]byte{0, 0, 0, 4})}).BinaryMarshal()
			require.NoError(t, err)
			msg := append(action(hotline.DlFldrActionResumeFile), binary.BigEndian.AppendUint16(nil, uint16(len(resume)))...)
			_, err = conn.Write(append(msg, resume...))
			require.NoError(t, err)
		} else {
			_, err = conn.Write(action(hotline.DlFldrActionSendFile))
			require.NoError(t, err)
		}

		var size [4]byte
		_, err = io.ReadFull(conn, size[:])
		require.NoError(t, err)
		var ffo hotline.FlattenedFileObject
		_, err = ffo.ReadFrom(conn)
		require.NoError(t, err)
		data := make([]byte, binary.BigEndian.Uint32(ffo.FlatFileDataForkHeader.DataSize[:]))
		_, err = io.ReadFull(conn, data)
		require.NoError(t, err)
		got[name] = string(data)
		_, err = conn.Write(action(hotline.DlFldrActionNextFile))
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
	header := hotline.NewFileHeader(relPath, isDir)
	require.NoError(t, writeBinary(w, header))
}

// sendFileData writes the transfer size, flattened file object and data for content.
func sendFileData(t *testing.T, w io.Writer, name string, content []byte) {
	t.Helper()
	info := fakeInfo{name: name, size: int64(len(content))}
	ffo := FileObject(name, info, int64(len(content)))
	_, err := w.Write(ffo.TransferSize(0))
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, writeBinary(&buf, ffo))
	buf.Write(content)
	_, err = w.Write(buf.Bytes())
	require.NoError(t, err)
}

func readAction(t *testing.T, r io.Reader) uint16 {
	t.Helper()
	var b [2]byte
	_, err := io.ReadFull(r, b[:])
	require.NoError(t, err)
	return binary.BigEndian.Uint16(b[:])
}

func TestReceiveFolderUpload(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Album")
	writeFiles(t, root, map[string]string{
		"exists.txt":                  "server copy",
		"part.txt" + IncompleteSuffix: "first ",
	})

	conn, done := serve(t, func(c net.Conn) error { return ReceiveFolderUpload(c, root, 4) })
	require.Equal(t, uint16(hotline.DlFldrActionNextFile), readAction(t, conn))

	sendItem(t, conn, "tracks", true)
	require.Equal(t, uint16(hotline.DlFldrActionNextFile), readAction(t, conn))

	sendItem(t, conn, "tracks/one.txt", false)
	require.Equal(t, uint16(hotline.DlFldrActionSendFile), readAction(t, conn))
	sendFileData(t, conn, "one.txt", []byte("track one"))
	require.Equal(t, uint16(hotline.DlFldrActionNextFile), readAction(t, conn))

	sendItem(t, conn, "exists.txt", false)
	require.Equal(t, uint16(hotline.DlFldrActionNextFile), readAction(t, conn))

	sendItem(t, conn, "part.txt", false)
	require.Equal(t, uint16(hotline.DlFldrActionResumeFile), readAction(t, conn))
	var resume hotline.FileResumeData
	require.NoError(t, readSized(conn, resume.UnmarshalBinary))
	offset := binary.BigEndian.Uint32(resume.ForkInfoList[0].DataSize[:])
	assert.Equal(t, uint32(len("first ")), offset)
	sendFileData(t, conn, "part.txt", []byte("second"))
	require.Equal(t, uint16(hotline.DlFldrActionNextFile), readAction(t, conn))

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
	require.ErrorIs(t, err, hotline.ErrInvalidPath)
}

type fakeInfo struct {
	os.FileInfo
	name string
	size int64
}

func (f fakeInfo) Name() string       { return f.name }
func (f fakeInfo) Size() int64        { return f.size }
func (f fakeInfo) ModTime() time.Time { return time.Unix(0, 0) }
