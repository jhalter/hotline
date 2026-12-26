package hotline

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Hotline handshake process
//
// After establishing TCP connection, both client and server start the handshake process
// in order to confirm that each of them comply with requirements of the other.
// The information provided in this initial data exchange identifies protocols,
// and their versions, used in the communication. In the case where, after inspection,
// the capabilities of one of the subjects do not comply with the requirements of the other,
// the connection is dropped.
//
// The following information is sent to the server:
// Description		Size 	Data	Note
// Protocol Type		4		TRTP	0x54525450
// Sub-protocol Type	4		HOTL	User defined
// VERSION			2		1		Currently 1
// Sub-version		2		2		User defined
//
// The server replies with the following:
// Description		Size 	Data	Note
// Protocol Type		4		TRTP
// Error code		4				Error code returned by the server (0 = no error)

type handshake struct {
	Protocol    [4]byte // Must be 0x54525450 TRTP
	SubProtocol [4]byte // Must be 0x484F544C HOTL
	Version     [2]byte // Always 1 (?)
	SubVersion  [2]byte // Always 2 (?)
}

// UnmarshalBinary decodes a client handshake.
func (h *handshake) UnmarshalBinary(p []byte) error {
	if len(p) != handshakeSize {
		return errors.New("invalid handshake size")
	}

	return binary.Read(bytes.NewReader(p), binary.BigEndian, h)
}

// Valid checks if the handshake contains valid protocol and sub-protocol IDs.
func (h *handshake) Valid() bool {
	return h.Protocol == trtp && h.SubProtocol == hotl
}

// supported reports whether a handshake for the protocol TRTP is one a server goes on with: for
// the sub-protocol HOTL, version 1, and a sub-version of 2 or more.
func (h *handshake) supported() bool {
	return h.SubProtocol == hotl && h.Version == [2]byte{0, 1} && binary.BigEndian.Uint16(h.SubVersion[:]) >= 2
}

var (
	// trtp represents the Protocol Type "TRTP" in hex
	trtp = [4]byte{0x54, 0x52, 0x54, 0x50}

	// hotl represents the Sub-protocol Type "HOTL" in hex
	hotl = [4]byte{0x48, 0x4F, 0x54, 0x4C}

	// handshakeResponse represents the server's response after a successful handshake
	// Response with "TRTP" and no error code
	handshakeResponse = [8]byte{0x54, 0x52, 0x54, 0x50, 0x00, 0x00, 0x00, 0x00}

	// handshakeRefusal is the server's response to a handshake it does not go on with: "TRTP"
	// and error code 1.
	handshakeRefusal = [8]byte{0x54, 0x52, 0x54, 0x50, 0x00, 0x00, 0x00, 0x01}
)

const handshakeSize = 12

// ErrInvalidHandshake is returned by AcceptHandshake when the client's handshake does not name the
// protocol TRTP and the sub-protocol HOTL, or names a version that is not supported.
var ErrInvalidHandshake = errors.New("invalid protocol or sub-protocol in handshake")

// AcceptHandshake performs the server side of the session handshake: it reads the client's
// handshake from rw and replies to it. A client sends ClientHandshake and expects ServerHandshake.
//
// As Hotline Server 1.9.1 does, it leaves a handshake for another protocol than TRTP unanswered,
// and answers one for TRTP that it does not go on with (another sub-protocol than HOTL, a version
// other than 1, or a sub-version below 2) with error code 1. Either way it returns
// ErrInvalidHandshake, and the caller should close the connection.
func AcceptHandshake(rw io.ReadWriter) error {
	var h handshake

	// Read the whole handshake before decoding it. TCP may split it across reads;
	// ReadFull also distinguishes an empty disconnect from a truncated handshake.
	var payload [handshakeSize]byte
	if _, err := io.ReadFull(rw, payload[:]); err != nil {
		return fmt.Errorf("read handshake: %w", err)
	}
	if err := h.UnmarshalBinary(payload[:]); err != nil {
		return err
	}
	if h.Protocol != trtp {
		return ErrInvalidHandshake
	}
	if !h.supported() {
		if _, err := rw.Write(handshakeRefusal[:]); err != nil {
			return fmt.Errorf("refuse handshake: %w", err)
		}
		return ErrInvalidHandshake
	}

	if _, err := rw.Write(handshakeResponse[:]); err != nil {
		return fmt.Errorf("send handshake response: %w", err)
	}

	return nil
}
