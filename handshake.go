package hotline

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	handshakeProtocol    = "TRTP"
	handshakeSubprotocol = "HOTL"

	// ClientHandshake requests the HOTL subprotocol, version 1, sub-version 2.
	ClientHandshake = handshakeProtocol + handshakeSubprotocol + "\x00\x01\x00\x02"

	// ServerHandshake accepts a [ClientHandshake] with error code zero.
	ServerHandshake  = handshakeProtocol + "\x00\x00\x00\x00"
	handshakeRefusal = handshakeProtocol + "\x00\x00\x00\x01"
)

// ErrInvalidHandshake is returned by [AcceptHandshake] for an unsupported protocol or version.
var ErrInvalidHandshake = errors.New("invalid protocol or sub-protocol in handshake")

// AcceptHandshake reads a client handshake from rw and replies with [ServerHandshake]
// if the client requests HOTL version 1 and sub-version 2 or later.
//
// Like Hotline Server 1.9.1, it leaves protocols other than TRTP unanswered and
// replies with error code 1 for an unsupported TRTP subprotocol or version.
// In either case it returns [ErrInvalidHandshake] and the caller should close rw.
func AcceptHandshake(rw io.ReadWriter) error {
	var h [len(ClientHandshake)]byte
	if _, err := io.ReadFull(rw, h[:]); err != nil {
		return fmt.Errorf("read handshake: %w", err)
	}
	if string(h[:4]) != handshakeProtocol {
		return ErrInvalidHandshake
	}
	version := binary.BigEndian.Uint16(h[8:10])
	subversion := binary.BigEndian.Uint16(h[10:12])
	if string(h[4:8]) != handshakeSubprotocol || version != 1 || subversion < 2 {
		if _, err := io.WriteString(rw, handshakeRefusal); err != nil {
			return fmt.Errorf("refuse handshake: %w", err)
		}
		return ErrInvalidHandshake
	}
	if _, err := io.WriteString(rw, ServerHandshake); err != nil {
		return fmt.Errorf("send handshake response: %w", err)
	}
	return nil
}

// clientHandshake performs the client side of the session handshake, writing to w and reading
// the reply from r.
func clientHandshake(w io.Writer, r io.Reader) error {
	if _, err := io.WriteString(w, ClientHandshake); err != nil {
		return fmt.Errorf("write handshake: %w", err)
	}

	var reply [len(ServerHandshake)]byte
	if _, err := io.ReadFull(r, reply[:]); err != nil {
		return fmt.Errorf("read handshake reply: %w", err)
	}
	if string(reply[:]) != ServerHandshake {
		return fmt.Errorf("unexpected handshake response: %x", reply)
	}
	return nil
}
