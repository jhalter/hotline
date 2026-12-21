package hotlinetest

import (
	"fmt"
	"io"

	"github.com/jhalter/hotline"
)

// ServeLogin plays the server's side of a client's handshake and login on rw: it checks the
// client's handshake, accepts it, reads the login request and replies to it with fields. It
// returns the login request. It reads no further than the login, so rw can be used to go on
// playing the server.
//
// Run it on one end of a net.Pipe while hotline.NewClient runs on the other:
//
//	clientConn, serverConn := net.Pipe()
//	go hotlinetest.ServeLogin(serverConn)
//	c, err := hotline.NewClient(ctx, clientConn, hotline.Config{Login: hotline.GuestAccount})
func ServeLogin(rw io.ReadWriter, fields ...hotline.Field) (*hotline.Transaction, error) {
	if err := hotline.AcceptHandshake(rw); err != nil {
		return nil, fmt.Errorf("handshake: %w", err)
	}

	login, err := hotline.ReadTransaction(rw)
	if err != nil {
		return nil, fmt.Errorf("read login: %w", err)
	}
	if login.Type != hotline.TranLogin {
		return nil, fmt.Errorf("expected a login, got %v", login.Type)
	}

	reply := hotline.Transaction{IsReply: true, ID: login.ID, Fields: fields}
	if err := writeBinary(rw, reply); err != nil {
		return nil, fmt.Errorf("write login reply: %w", err)
	}
	return login, nil
}
