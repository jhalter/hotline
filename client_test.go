package hotline_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/jhalter/hotline"
	"github.com/jhalter/hotline/hotlinetest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pipeClient logs a client in over a net.Pipe, with hotlinetest.ServeLogin replying with fields,
// and returns the client, the server's end of the pipe and the login request the server read.
func pipeClient(t *testing.T, cfg hotline.Config, fields ...hotline.Field) (*hotline.Client, net.Conn, *hotline.Transaction) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	t.Cleanup(func() { _ = serverConn.Close() })

	type served struct {
		login *hotline.Transaction
		err   error
	}
	ch := make(chan served, 1)
	go func() {
		login, err := hotlinetest.ServeLogin(serverConn, fields...)
		ch <- served{login, err}
	}()

	c, err := hotline.NewClient(t.Context(), clientConn, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	s := <-ch
	require.NoError(t, s.err)
	return c, serverConn, s.login
}

// serve runs c.Serve in the background and returns a channel that receives its result.
func serve(ctx context.Context, c *hotline.Client) <-chan error {
	done := make(chan error, 1)
	go func() { done <- c.Serve(ctx) }()
	return done
}

func write(t *testing.T, w io.Writer, tran hotline.Transaction) {
	t.Helper()
	b, err := tran.MarshalBinary()
	require.NoError(t, err)
	_, err = w.Write(b)
	require.NoError(t, err)
}

func read(t *testing.T, r io.Reader) *hotline.Transaction {
	t.Helper()
	tran, err := hotline.ReadTransaction(r)
	require.NoError(t, err)
	return tran
}

func wait[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
		panic("unreachable")
	}
}

func TestNewClient_logsIn(t *testing.T) {
	cfg := hotline.Config{Login: "admin", Password: "secret", Username: "Ann", IconID: 0x0102}
	version := hotline.NewField(hotline.FieldVersion, []byte{0, 190})
	c, _, login := pipeClient(t, cfg, version)

	assert.Equal(t, uint32(1), login.ID, "IDs count up from 1")
	assert.Equal(t, "admin", login.Field(hotline.FieldUserLogin).DecodeObfuscatedString())
	assert.Equal(t, "secret", login.Field(hotline.FieldUserPassword).DecodeObfuscatedString())
	assert.Equal(t, []byte("Ann"), login.Field(hotline.FieldUserName).Data)
	assert.Equal(t, []byte{1, 2}, login.Field(hotline.FieldUserIconID).Data)
	assert.Equal(t, []byte{0, 190}, login.Field(hotline.FieldVersion).Data, "as Hotline 1.9 sends it")

	reply := c.LoginReply()
	require.NotNil(t, reply)
	assert.Equal(t, hotline.TranLogin, reply.Type)
	assert.Equal(t, []byte{0, 190}, reply.Field(hotline.FieldVersion).Data)
}

// A login without a name leaves out the name and icon fields: Hotline Server 1.9.1
// takes a login with both as that of a client from before 1.5, and then refuses TranAgreed.
func TestNewClient_logsInWithoutAName(t *testing.T) {
	_, _, login := pipeClient(t, hotline.Config{Login: "admin", Password: "secret", IconID: 0x0102})

	var types []hotline.FieldType
	for _, f := range login.Fields {
		types = append(types, f.Type)
	}
	assert.Equal(t, []hotline.FieldType{hotline.FieldUserLogin, hotline.FieldUserPassword, hotline.FieldVersion}, types)
}

func TestNewClient_refusedLogin(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = serverConn.Close() }()
	go func() {
		_, _ = io.ReadFull(serverConn, make([]byte, len(hotline.ClientHandshake)))
		_, _ = io.WriteString(serverConn, hotline.ServerHandshake)
		login, err := hotline.ReadTransaction(serverConn)
		if err != nil {
			return
		}
		b, _ := hotline.Transaction{
			IsReply: true, ID: login.ID, ErrorCode: 1,
			Fields: []hotline.Field{hotline.NewField(hotline.FieldError, []byte("Incorrect login."))},
		}.MarshalBinary()
		_, _ = serverConn.Write(b)
	}()

	c, err := hotline.NewClient(t.Context(), clientConn, hotline.Config{Login: "bad"})
	assert.Nil(t, c)
	var re *hotline.ReplyError
	require.ErrorAs(t, err, &re)
	assert.Equal(t, "Incorrect login.", re.Text)
}

func TestNewClient_badHandshake(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = serverConn.Close() }()
	go func() {
		_, _ = io.ReadFull(serverConn, make([]byte, len(hotline.ClientHandshake)))
		_, _ = io.WriteString(serverConn, "TRTP\x00\x00\x00\x01")
	}()

	_, err := hotline.NewClient(t.Context(), clientConn, hotline.Config{})
	require.ErrorContains(t, err, "handshake")
}

// A server that never replies to the login is given up on when ctx ends.
func TestNewClient_contextEnds(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = serverConn.Close() }()
	go func() {
		_, _ = io.ReadFull(serverConn, make([]byte, len(hotline.ClientHandshake)))
		_, _ = io.WriteString(serverConn, hotline.ServerHandshake)
		_, _ = hotline.ReadTransaction(serverConn)
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := hotline.NewClient(ctx, clientConn, hotline.Config{})
	require.ErrorIs(t, err, context.DeadlineExceeded)

	_, err = clientConn.Write([]byte{0})
	assert.Error(t, err, "the connection was closed")
}

// Transactions the server sends before its login reply wait for Serve, which dispatches them
// first, in order.
func TestNewClient_transactionsBeforeTheLoginReply(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = serverConn.Close() }()
	go func() {
		_, _ = io.ReadFull(serverConn, make([]byte, len(hotline.ClientHandshake)))
		_, _ = io.WriteString(serverConn, hotline.ServerHandshake)
		login, _ := hotline.ReadTransaction(serverConn)
		for _, text := range []string{"one", "two"} {
			b, _ := hotline.NewTransaction(hotline.TranServerMsg, hotline.NewField(hotline.FieldData, []byte(text))).MarshalBinary()
			_, _ = serverConn.Write(b)
		}
		b, _ := hotline.Transaction{IsReply: true, ID: login.ID}.MarshalBinary()
		_, _ = serverConn.Write(b)
	}()

	c, err := hotline.NewClient(t.Context(), clientConn, hotline.Config{})
	require.NoError(t, err)
	defer func() { _ = c.Close() }()

	got := make(chan string, 2)
	c.HandleFunc(hotline.TranServerMsg, func(_ context.Context, _ *hotline.Client, tran *hotline.Transaction) ([]hotline.Transaction, error) {
		got <- string(tran.Field(hotline.FieldData).Data)
		return nil, nil
	})
	serve(t.Context(), c)
	assert.Equal(t, "one", wait(t, got))
	assert.Equal(t, "two", wait(t, got))
}

func TestNewClient_tooManyTransactionsBeforeTheLoginReply(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = serverConn.Close() }()
	go func() {
		_, _ = io.ReadFull(serverConn, make([]byte, len(hotline.ClientHandshake)))
		_, _ = io.WriteString(serverConn, hotline.ServerHandshake)
		_, _ = hotline.ReadTransaction(serverConn)
		b, _ := hotline.NewTransaction(hotline.TranServerMsg).MarshalBinary()
		for range 17 {
			if _, err := serverConn.Write(b); err != nil {
				return
			}
		}
	}()

	_, err := hotline.NewClient(t.Context(), clientConn, hotline.Config{})
	require.ErrorContains(t, err, "without replying to the login")
}

func TestDial(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = hotlinetest.ServeLogin(conn)
		_, _ = io.Copy(io.Discard, conn)
	}()

	c, err := hotline.Dial(t.Context(), ln.Addr().String(), hotline.Config{Login: hotline.GuestAccount})
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	assert.Equal(t, ln.Addr().String(), c.RemoteAddr().String())
}

// Dial opened the connection, so it closes it when the login fails.
func TestDial_closesTheConnectionWhenLoginFails(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	closed := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			closed <- err
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.ReadFull(conn, make([]byte, len(hotline.ClientHandshake)))
		_, _ = io.WriteString(conn, "TRTP\x00\x00\x00\x01")
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, err = conn.Read(make([]byte, 1))
		closed <- err
	}()

	_, err = hotline.Dial(t.Context(), ln.Addr().String(), hotline.Config{})
	require.Error(t, err)

	err = wait(t, closed)
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatal("the connection was still open 5s after Dial failed")
	}
	require.Error(t, err, "the server's read ends when the client closes")
}

func TestDial_unreachable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())

	_, err = hotline.Dial(t.Context(), addr, hotline.Config{})
	require.ErrorContains(t, err, "dial")
}

// Requests sent with ID 0 get the client's next ID, and their replies go to the handler for the
// request's type.
func TestClient_Send(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})

	replies := make(chan *hotline.Transaction, 1)
	c.HandleFunc(hotline.TranGetUserNameList, func(_ context.Context, _ *hotline.Client, tran *hotline.Transaction) ([]hotline.Transaction, error) {
		replies <- tran
		return nil, nil
	})
	serve(t.Context(), c)

	go func() { _ = c.Send(t.Context(), hotline.NewTransaction(hotline.TranGetUserNameList)) }()
	req := read(t, server)
	assert.Equal(t, uint32(2), req.ID, "the login was 1")
	assert.Equal(t, uint32(3), c.NextID())

	write(t, server, hotline.Transaction{IsReply: true, ID: req.ID, Fields: []hotline.Field{hotline.NewField(hotline.FieldData, []byte("x"))}})
	reply := wait(t, replies)
	assert.Equal(t, hotline.TranGetUserNameList, reply.Type, "a reply is dispatched under its request's type")
	assert.True(t, reply.IsReply)
}

// An ID chosen with NextID before sending is kept.
func TestClient_Send_keepsAnID(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})
	tran := hotline.NewTransaction(hotline.TranGetMsgs)
	tran.ID = c.NextID()

	go func() { _ = c.Send(t.Context(), tran) }()
	assert.Equal(t, tran.ID, read(t, server).ID)
}

// A write that cannot finish within ctx fails. If part of the transaction is on the connection,
// the client closes; if none of it is, the client stays open.
func TestClient_Send_contextEnds(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{}) // nothing reads the server's end, so writes block

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	err := c.Send(ctx, hotline.NewTransaction(hotline.TranChatSend))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	go func() { _ = c.Send(t.Context(), hotline.NewTransaction(hotline.TranGetMsgs)) }()
	assert.Equal(t, hotline.TranGetMsgs, read(t, server).Type, "nothing was written, so the client is still open")

	go func() { _, _ = server.Read(make([]byte, 1)) }() // take one byte, then stop reading
	partial, cancelPartial := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancelPartial()
	require.ErrorIs(t, c.Send(partial, hotline.NewTransaction(hotline.TranChatSend)), context.DeadlineExceeded)
	again, cancelAgain := context.WithTimeout(t.Context(), time.Second)
	defer cancelAgain()
	assert.ErrorIs(t, c.Send(again, hotline.NewTransaction(hotline.TranChatSend)), hotline.ErrClosed, "part was written, so the client closed")

	cause := errors.New("gave up")
	c2, _, _ := pipeClient(t, hotline.Config{})
	ctx2, cancel2 := context.WithCancelCause(t.Context())
	time.AfterFunc(50*time.Millisecond, func() { cancel2(cause) })
	require.ErrorIs(t, c2.Send(ctx2, hotline.NewTransaction(hotline.TranChatSend)), cause, "a context without a deadline also ends the write")
}

func TestClient_Send_logsTheTypeName(t *testing.T) {
	var logs bytes.Buffer
	var mu sync.Mutex
	logger := slog.New(slog.NewTextHandler(&lockedWriter{w: &logs, mu: &mu}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c, server, _ := pipeClient(t, hotline.Config{Logger: logger})

	go func() { _, _ = io.Copy(io.Discard, server) }()
	require.NoError(t, c.Send(t.Context(), hotline.NewTransaction(hotline.TranGetFileNameList)))
	mu.Lock()
	defer mu.Unlock()
	assert.Contains(t, logs.String(), `type="Get file list"`)
}

type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestClient_Do(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})
	called := make(chan struct{}, 1)
	c.HandleFunc(hotline.TranGetMsgs, func(context.Context, *hotline.Client, *hotline.Transaction) ([]hotline.Transaction, error) {
		called <- struct{}{}
		return nil, nil
	})
	serve(t.Context(), c)

	type result struct {
		reply *hotline.Transaction
		err   error
	}
	do := func(tran hotline.Transaction) <-chan result {
		ch := make(chan result, 1)
		go func() {
			reply, err := c.Do(t.Context(), tran)
			ch <- result{reply, err}
		}()
		return ch
	}

	t.Run("returns the reply", func(t *testing.T) {
		got := do(hotline.NewTransaction(hotline.TranGetMsgs))
		req := read(t, server)
		write(t, server, hotline.Transaction{IsReply: true, ID: req.ID, Fields: []hotline.Field{hotline.NewField(hotline.FieldData, []byte("board"))}})
		r := wait(t, got)
		require.NoError(t, r.err)
		assert.Equal(t, []byte("board"), r.reply.Field(hotline.FieldData).Data)
		select {
		case <-called:
			t.Fatal("the reply went to the handler as well as to Do")
		default:
		}
	})

	t.Run("returns an error reply as a ReplyError", func(t *testing.T) {
		got := do(hotline.NewTransaction(hotline.TranGetMsgs))
		req := read(t, server)
		write(t, server, hotline.Transaction{IsReply: true, ID: req.ID, ErrorCode: 1, Fields: []hotline.Field{hotline.NewField(hotline.FieldError, []byte("No."))}})
		r := wait(t, got)
		var re *hotline.ReplyError
		require.ErrorAs(t, r.err, &re)
		assert.Equal(t, "No.", re.Text)
		require.NotNil(t, r.reply)
	})

	t.Run("refuses a reply", func(t *testing.T) {
		_, err := c.Do(t.Context(), hotline.Transaction{IsReply: true})
		require.Error(t, err)
	})
}

func TestClient_Do_contextEnds(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})
	serve(t.Context(), c)

	ctx, cancel := context.WithCancel(t.Context())
	got := make(chan error, 1)
	go func() {
		_, err := c.Do(ctx, hotline.NewTransaction(hotline.TranGetMsgs))
		got <- err
	}()
	req := read(t, server)
	cancel()
	require.ErrorIs(t, wait(t, got), context.Canceled)

	// A reply that arrives after Do gave up is dropped, and the client carries on.
	write(t, server, hotline.Transaction{IsReply: true, ID: req.ID})
	go func() { _ = c.Send(t.Context(), hotline.NewTransaction(hotline.TranChatSend)) }()
	assert.Equal(t, hotline.TranChatSend, read(t, server).Type)
}

// Closing the client wakes a Do that is waiting for its reply.
func TestClient_Do_close(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})
	got := make(chan error, 1)
	go func() {
		_, err := c.Do(t.Context(), hotline.NewTransaction(hotline.TranGetMsgs))
		got <- err
	}()
	read(t, server)
	require.NoError(t, c.Close())
	require.ErrorIs(t, wait(t, got), hotline.ErrClosed)
}

// Serve sends what a handler returns.
func TestClient_Serve_sendsWhatHandlersReturn(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})
	c.HandleFunc(hotline.TranShowAgreement, func(context.Context, *hotline.Client, *hotline.Transaction) ([]hotline.Transaction, error) {
		return []hotline.Transaction{hotline.NewTransaction(hotline.TranAgreed)}, nil
	})
	serve(t.Context(), c)

	write(t, server, hotline.NewTransaction(hotline.TranShowAgreement))
	agreed := read(t, server)
	assert.Equal(t, hotline.TranAgreed, agreed.Type)
	assert.NotZero(t, agreed.ID)
}

// When the server closes the connection, Serve returns io.EOF and closes the client.
func TestClient_Serve_serverCloses(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})
	done := serve(t.Context(), c)
	require.NoError(t, server.Close())

	require.ErrorIs(t, wait(t, done), io.EOF)
	assert.ErrorIs(t, c.Send(t.Context(), hotline.NewTransaction(hotline.TranChatSend)), hotline.ErrClosed)
	assert.ErrorIs(t, c.Serve(t.Context()), hotline.ErrClosed)
}

// When ctx ends, Serve returns its cause and closes the client.
func TestClient_Serve_contextEnds(t *testing.T) {
	c, _, _ := pipeClient(t, hotline.Config{})
	cause := errors.New("shutting down")
	ctx, cancel := context.WithCancelCause(t.Context())
	done := serve(ctx, c)

	cancel(cause)
	require.ErrorIs(t, wait(t, done), cause)
	assert.ErrorIs(t, c.Send(t.Context(), hotline.NewTransaction(hotline.TranChatSend)), hotline.ErrClosed)
}

func TestClient_Serve_once(t *testing.T) {
	c, _, _ := pipeClient(t, hotline.Config{})
	first, second := serve(t.Context(), c), serve(t.Context(), c)
	var err error
	select {
	case err = <-first:
	case err = <-second:
	case <-time.After(5 * time.Second):
		t.Fatal("neither Serve returned")
	}
	assert.ErrorContains(t, err, "already running")
}

func TestClient_Close(t *testing.T) {
	c, _, _ := pipeClient(t, hotline.Config{})
	require.NoError(t, c.Close())
	require.NoError(t, c.Close(), "closing twice is harmless")
	assert.ErrorIs(t, c.Send(t.Context(), hotline.NewTransaction(hotline.TranChatSend)), hotline.ErrClosed)
	_, err := c.Do(t.Context(), hotline.NewTransaction(hotline.TranChatSend))
	assert.ErrorIs(t, err, hotline.ErrClosed)
}

func TestClient_NextID(t *testing.T) {
	c, _, _ := pipeClient(t, hotline.Config{})
	assert.Equal(t, uint32(2), c.NextID())
	assert.Equal(t, uint32(3), c.NextID())
}

func TestServeLogin_rejectsAnotherProtocol(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()
	go func() { _, _ = clientConn.Write([]byte("HTTP/1.1 GET")) }()
	_, err := hotlinetest.ServeLogin(serverConn)
	require.ErrorIs(t, err, hotline.ErrInvalidHandshake)
}

func TestServeLogin_rejectsAnotherSubProtocol(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()
	answer := make(chan []byte, 1)
	go func() {
		_, _ = clientConn.Write([]byte("TRTPXXXX\x00\x01\x00\x02"))
		b := make([]byte, 8)
		_, _ = io.ReadFull(clientConn, b)
		answer <- b
	}()
	_, err := hotlinetest.ServeLogin(serverConn)
	require.ErrorIs(t, err, hotline.ErrInvalidHandshake)
	assert.Equal(t, []byte("TRTP\x00\x00\x00\x01"), <-answer, "refused with error code 1")
}

// A Send whose ctx ends while another write holds the connection gives up without waiting for
// it, and leaves the client open: none of its transaction was written.
func TestClient_Send_contextEndsWaitingForAnotherWrite(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})

	first := make(chan error, 1)
	go func() { first <- c.Send(t.Context(), hotline.NewTransaction(hotline.TranGetMsgs)) }()
	// Reading one byte proves the first Send holds the write slot. The pipe
	// keeps it blocked until we read the rest of the transaction below.
	var firstByte [1]byte
	_, err := io.ReadFull(server, firstByte[:])
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	second := make(chan error, 1)
	go func() { second <- c.Send(ctx, hotline.NewTransaction(hotline.TranChatSend)) }()
	require.ErrorIs(t, wait(t, second), context.DeadlineExceeded)

	assert.Equal(t, hotline.TranGetMsgs, read(t, io.MultiReader(bytes.NewReader(firstByte[:]), server)).Type)
	require.NoError(t, wait(t, first))
	go func() { _ = c.Send(t.Context(), hotline.NewTransaction(hotline.TranGetUserNameList)) }()
	assert.Equal(t, hotline.TranGetUserNameList, read(t, server).Type, "the client is still open")
}

// A Send whose ctx has already ended sends nothing and leaves the client open.
func TestClient_Send_contextAlreadyEnded(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, c.Send(ctx, hotline.NewTransaction(hotline.TranChatSend)), context.Canceled)
	_, err := c.Do(ctx, hotline.NewTransaction(hotline.TranGetMsgs))
	require.ErrorIs(t, err, context.Canceled)

	go func() { _ = c.Send(t.Context(), hotline.NewTransaction(hotline.TranGetUserNameList)) }()
	assert.Equal(t, hotline.TranGetUserNameList, read(t, server).Type, "the client is still open")
}

// A request whose ID already awaits a reply is refused, whichever of Send and Do sent the first.
func TestClient_refusesAnOutstandingID(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})
	c.HandleFunc(hotline.TranGetUserNameList, func(context.Context, *hotline.Client, *hotline.Transaction) ([]hotline.Transaction, error) {
		return nil, nil
	})
	viaDo := hotline.NewTransaction(hotline.TranGetMsgs)
	viaDo.ID = c.NextID()
	go func() { _, _ = c.Do(t.Context(), viaDo) }()
	read(t, server) // Do awaits its reply once its request is written

	// Nothing reads the server's end now, so a request that is not refused times out instead.
	refused := func(err error) bool { return err != nil && !errors.Is(err, context.DeadlineExceeded) }
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	assert.True(t, refused(c.Send(ctx, hotline.Transaction{Type: hotline.TranGetUserNameList, ID: viaDo.ID})), "Send refuses an ID Do awaits")
	_, err := c.Do(ctx, hotline.Transaction{Type: hotline.TranGetMsgs, ID: viaDo.ID})
	assert.True(t, refused(err), "Do refuses an ID Do awaits")

	go func() { _, _ = io.Copy(io.Discard, server) }()

	viaSend := hotline.NewTransaction(hotline.TranGetUserNameList)
	viaSend.ID = c.NextID()
	require.NoError(t, c.Send(t.Context(), viaSend))
	assert.Error(t, c.Send(t.Context(), viaSend), "Send refuses an ID Send awaits")
	ctx2, cancel2 := context.WithTimeout(t.Context(), time.Second)
	defer cancel2()
	_, err = c.Do(ctx2, viaSend)
	assert.True(t, refused(err), "Do refuses an ID Send awaits")
}

// A reply that has arrived is returned even if the connection closes straight after it.
func TestClient_Do_replyWinsOverClose(t *testing.T) {
	for range 200 {
		c, server, _ := pipeClient(t, hotline.Config{})
		serve(t.Context(), c)
		go func() {
			req, err := hotline.ReadTransaction(server)
			if err != nil {
				return
			}
			b, _ := hotline.Transaction{IsReply: true, ID: req.ID}.MarshalBinary()
			_, _ = server.Write(b)
			_ = server.Close()
		}()
		reply, err := c.Do(t.Context(), hotline.NewTransaction(hotline.TranGetMsgs))
		require.NoError(t, err)
		require.NotNil(t, reply)
	}
}

// A request sent with an ID the caller chose moves the count past it, so a later request does
// not repeat the ID and receive the earlier request's reply.
func TestClient_chosenIDIsNotRepeated(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})
	serve(t.Context(), c)

	chosen := hotline.NewTransaction(hotline.TranChatSend) // no handler: its reply is dropped
	chosen.ID = 2                                          // the ID the count would give next
	go func() { _ = c.Send(t.Context(), chosen) }()
	require.Equal(t, uint32(2), read(t, server).ID)

	got := make(chan *hotline.Transaction, 1)
	go func() {
		reply, err := c.Do(t.Context(), hotline.NewTransaction(hotline.TranGetMsgs))
		assert.NoError(t, err)
		got <- reply
	}()
	req := read(t, server)
	require.NotEqual(t, uint32(2), req.ID)

	answer := func(id uint32) hotline.Transaction {
		return hotline.Transaction{IsReply: true, ID: id, Fields: []hotline.Field{hotline.NewField(hotline.FieldData, binary.BigEndian.AppendUint32(nil, id))}}
	}
	write(t, server, answer(2))
	write(t, server, answer(req.ID))
	assert.Equal(t, binary.BigEndian.AppendUint32(nil, req.ID), wait(t, got).Field(hotline.FieldData).Data, "Do gets its own reply")
}

// Each ID is sent once. A request may not reuse the ID of one whose reply goes to no handler,
// nor of one that has been answered: a late reply could answer it.
func TestClient_refusesAUsedID(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})
	serve(t.Context(), c)

	chat := hotline.NewTransaction(hotline.TranChatSend) // no handler: nothing awaits its reply
	chat.ID = 50
	go func() { _ = c.Send(t.Context(), chat) }()
	require.Equal(t, uint32(50), read(t, server).ID)
	// Nothing reads the server's end during the refusals, so a request not refused times out.
	bounded, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := c.Do(bounded, hotline.Transaction{Type: hotline.TranGetMsgs, ID: 50})
	require.ErrorIs(t, err, hotline.ErrIDUsed)

	got := make(chan error, 1)
	go func() {
		_, err := c.Do(t.Context(), hotline.Transaction{Type: hotline.TranGetMsgs, ID: 60})
		got <- err
	}()
	write(t, server, hotline.Transaction{IsReply: true, ID: read(t, server).ID})
	require.NoError(t, wait(t, got))
	bounded2, cancel2 := context.WithTimeout(t.Context(), time.Second)
	defer cancel2()
	_, err = c.Do(bounded2, hotline.Transaction{Type: hotline.TranGetMsgs, ID: 60})
	require.ErrorIs(t, err, hotline.ErrIDUsed, "an answered ID is not reused")
	require.ErrorIs(t, c.Send(bounded2, hotline.Transaction{Type: hotline.TranGetMsgs, ID: 3}), hotline.ErrIDUsed, "nor one the count passed")
}

// A reply that arrives after its Do gave up answers no later request: the ID is not used again.
func TestClient_Do_lateReplyAnswersNoLaterRequest(t *testing.T) {
	c, server, _ := pipeClient(t, hotline.Config{})
	serve(t.Context(), c)
	reply := func(id uint32, text string) hotline.Transaction {
		return hotline.Transaction{IsReply: true, ID: id, Fields: []hotline.Field{hotline.NewField(hotline.FieldData, []byte(text))}}
	}

	ctx, cancel := context.WithCancel(t.Context())
	gaveUp := make(chan error, 1)
	go func() {
		_, err := c.Do(ctx, hotline.Transaction{Type: hotline.TranGetMsgs, ID: 77})
		gaveUp <- err
	}()
	require.Equal(t, uint32(77), read(t, server).ID)
	cancel()
	require.ErrorIs(t, wait(t, gaveUp), context.Canceled)

	bounded, cancelBounded := context.WithTimeout(t.Context(), time.Second) // a reuse not refused times out
	defer cancelBounded()
	_, err := c.Do(bounded, hotline.Transaction{Type: hotline.TranGetMsgs, ID: 77})
	require.ErrorIs(t, err, hotline.ErrIDUsed)

	type result struct {
		reply *hotline.Transaction
		err   error
	}
	got := make(chan result, 1)
	go func() {
		r, err := c.Do(t.Context(), hotline.NewTransaction(hotline.TranGetMsgs))
		got <- result{r, err}
	}()
	req := read(t, server)
	write(t, server, reply(77, "late"))
	write(t, server, reply(req.ID, "new"))
	r := wait(t, got)
	require.NoError(t, r.err)
	assert.Equal(t, "new", string(r.reply.Field(hotline.FieldData).Data))
}
