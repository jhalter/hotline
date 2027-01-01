package hotlinetest

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/jhalter/hotline"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testStream keeps scripted client input separate from the server's replies.
type testStream struct {
	io.Reader
	io.Writer
}

func TestServeLogin(t *testing.T) {
	var in, out bytes.Buffer
	in.WriteString(hotline.ClientHandshake)
	login := hotline.NewTransaction(hotline.TranLogin, hotline.NewField(hotline.FieldUserName, []byte("Ann")))
	login.ID = 42
	require.NoError(t, writeBinary(&in, login))
	next := hotline.NewTransaction(hotline.TranGetMsgs)
	next.ID = 43
	require.NoError(t, writeBinary(&in, next))

	version := hotline.NewField(hotline.FieldVersion, []byte{0, 190})
	got, err := ServeLogin(testStream{&in, &out}, version)
	require.NoError(t, err)
	assert.Equal(t, &login, got)
	assert.Equal(t, hotline.ServerHandshake, string(out.Next(len(hotline.ServerHandshake))))
	reply, err := hotline.ReadTransaction(&out)
	require.NoError(t, err)
	assert.Equal(t, &hotline.Transaction{IsReply: true, ID: login.ID, Fields: []hotline.Field{version}}, reply)
	assert.Empty(t, out.Bytes())

	// The server can continue reading requests after ServeLogin returns.
	remaining, err := hotline.ReadTransaction(&in)
	require.NoError(t, err)
	assert.Equal(t, &next, remaining)
}

func TestServeLoginErrors(t *testing.T) {
	t.Run("unsupported protocol", func(t *testing.T) {
		var out bytes.Buffer
		_, err := ServeLogin(testStream{strings.NewReader("XXXXHOTL\x00\x01\x00\x02"), &out})
		require.ErrorIs(t, err, hotline.ErrInvalidHandshake)
		assert.Empty(t, out.Bytes())
	})

	t.Run("truncated login", func(t *testing.T) {
		_, err := ServeLogin(testStream{strings.NewReader(hotline.ClientHandshake + "\x00"), io.Discard})
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	})

	t.Run("wrong transaction", func(t *testing.T) {
		var in, out bytes.Buffer
		in.WriteString(hotline.ClientHandshake)
		require.NoError(t, writeBinary(&in, hotline.NewTransaction(hotline.TranChatSend)))
		_, err := ServeLogin(testStream{&in, &out})
		require.ErrorContains(t, err, "expected a login")
		assert.Equal(t, hotline.ServerHandshake, out.String())
	})

	t.Run("oversized reply field", func(t *testing.T) {
		var in, out bytes.Buffer
		in.WriteString(hotline.ClientHandshake)
		require.NoError(t, writeBinary(&in, hotline.NewTransaction(hotline.TranLogin)))
		_, err := ServeLogin(testStream{&in, &out}, hotline.Field{Type: hotline.FieldData, Data: make([]byte, 65536)})
		require.ErrorContains(t, err, "write login reply")
		assert.Equal(t, hotline.ServerHandshake, out.String())
	})
}
