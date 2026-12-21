package hotline

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/netip"
	"strconv"
)

// TrackerRegistration is the datagram a Hotline server sends a tracker to be listed on it.
type TrackerRegistration struct {
	Port        uint16 // Server's listening TCP port
	UserCount   uint16 // Number of users connected to the server
	TLSPort     uint16 // Server's TLS port, or 0 if it has none
	PassID      uint32 // Random number the server chooses at startup, the same in each registration
	Name        string // Server name, at most 255 bytes
	Description string // Server description, at most 255 bytes
	Password    string // Tracker password, if the tracker requires one; at most 255 bytes
}

// MarshalBinary encodes the registration. It returns an error if the name, description or
// password is longer than the 255 bytes the protocol can carry.
func (tr TrackerRegistration) MarshalBinary() ([]byte, error) {
	b := []byte{0x00, 0x01} // Magic number, always 1
	b = binary.BigEndian.AppendUint16(b, tr.Port)
	b = binary.BigEndian.AppendUint16(b, tr.UserCount)
	b = binary.BigEndian.AppendUint16(b, tr.TLSPort)
	b = binary.BigEndian.AppendUint32(b, tr.PassID)
	for _, s := range []struct{ what, value string }{
		{"name", tr.Name},
		{"description", tr.Description},
		{"password", tr.Password},
	} {
		var err error
		if b, err = appendPString(b, s.what, []byte(s.value)); err != nil {
			return nil, fmt.Errorf("tracker registration: %w", err)
		}
	}
	return b, nil
}

// RegisterWithTracker sends r to the tracker at addr, a host and port, as a single UDP datagram.
// Trackers do not reply, so a nil error means only that the datagram was sent.
func RegisterWithTracker(ctx context.Context, addr string, r TrackerRegistration) error {
	payload, err := r.MarshalBinary()
	if err != nil {
		return err
	}

	var d net.Dialer
	conn, err := d.DialContext(ctx, "udp", addr)
	if err != nil {
		return fmt.Errorf("dial tracker: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.Write(payload); err != nil {
		return fmt.Errorf("send registration: %w", err)
	}
	return nil
}

// ServerRecord is a tracker's listing for one server.
type ServerRecord struct {
	IP          netip.Addr // IPv4 address
	Port        uint16
	NumUsers    uint16 // Number of users connected to the server
	TLSPort     uint16 // 0 if the server has no TLS port
	Name        string
	Description string
}

// Addr returns the server's address as a host and port, ready to dial.
func (s ServerRecord) Addr() string {
	return net.JoinHostPort(s.IP.String(), strconv.Itoa(int(s.Port)))
}

// serverRecordHeaderLen is the length of a server record's fixed fields: address, port, user
// count and TLS port.
const serverRecordHeaderLen = 10

// UnmarshalBinary decodes a server record from a tracker listing.
func (s *ServerRecord) UnmarshalBinary(b []byte) error {
	if len(b) < serverRecordHeaderLen+2 {
		return errors.New("server record shorter than its 12 byte minimum")
	}
	s.setHeader(b)
	nameLen := int(b[10])
	if len(b) < 12+nameLen {
		return errors.New("server name overruns record")
	}
	s.Name = string(b[11 : 11+nameLen])
	descLen := int(b[11+nameLen])
	if len(b) < 12+nameLen+descLen {
		return errors.New("server description overruns record")
	}
	s.Description = string(b[12+nameLen : 12+nameLen+descLen])
	return nil
}

// setHeader decodes the fixed fields at the start of a record.
func (s *ServerRecord) setHeader(b []byte) {
	s.IP = netip.AddrFrom4([4]byte(b[0:4]))
	s.Port = binary.BigEndian.Uint16(b[4:6])
	s.NumUsers = binary.BigEndian.Uint16(b[6:8])
	s.TLSPort = binary.BigEndian.Uint16(b[8:10])
}

// trackerListingRequest asks a tracker for its listing: the magic "HTRK" and protocol version 1.
const trackerListingRequest = "HTRK\x00\x01"

// trackerReplyHeaderLen is the length of the tracker's reply header: "HTRK" and its version.
const trackerReplyHeaderLen = 6

// The tracker sends its listing in batches, each preceded by a batch header:
//
//	Message type     2  Always 1
//	Message size     2  Remaining size of the batch
//	Server count     2  Total number of servers across all batches
//	Batch size       2  Number of servers in this batch
//
// For example, 106 servers might arrive as a header for 97 servers, 97 records, then a header for
// 9 servers and 9 records.
const trackerBatchHeaderLen = 8

// TrackerListing requests the server listing from the tracker connected on rw and reads it. It
// does not close rw: the caller that opened the connection closes it, and sets any deadline.
func TrackerListing(rw io.ReadWriter) ([]ServerRecord, error) {
	if _, err := io.WriteString(rw, trackerListingRequest); err != nil {
		return nil, fmt.Errorf("send listing request: %w", err)
	}

	r := bufio.NewReader(rw)
	var header [trackerReplyHeaderLen]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, fmt.Errorf("read tracker header: %w", err)
	}

	totalSrv, batchSize, err := readTrackerBatchHeader(r)
	if err != nil {
		return nil, err
	}

	servers := make([]ServerRecord, 0, totalSrv)
	inBatch := 0
	for len(servers) < totalSrv {
		if inBatch == batchSize {
			if _, batchSize, err = readTrackerBatchHeader(r); err != nil {
				return nil, fmt.Errorf("after %d servers: %w", len(servers), err)
			}
			inBatch = 0
		}

		srv, err := readServerRecord(r)
		if err != nil {
			return nil, fmt.Errorf("read server record %d: %w", len(servers)+1, err)
		}
		servers = append(servers, srv)
		inBatch++
	}

	return servers, nil
}

// readTrackerBatchHeader reads a batch header, returning the total number of servers and the
// number in this batch.
func readTrackerBatchHeader(r io.Reader) (total, batch int, err error) {
	var h [trackerBatchHeaderLen]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, 0, fmt.Errorf("read server batch header: %w", err)
	}
	return int(binary.BigEndian.Uint16(h[4:6])), int(binary.BigEndian.Uint16(h[6:8])), nil
}

// readServerRecord reads a single server record.
func readServerRecord(r *bufio.Reader) (ServerRecord, error) {
	var srv ServerRecord

	var header [serverRecordHeaderLen]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return srv, fmt.Errorf("read server header: %w", err)
	}
	srv.setHeader(header[:])

	name, err := readPString(r)
	if err != nil {
		return srv, fmt.Errorf("read name: %w", err)
	}
	srv.Name = name

	desc, err := readPString(r)
	if err != nil {
		return srv, fmt.Errorf("read description: %w", err)
	}
	srv.Description = desc

	return srv, nil
}

// readPString reads a string preceded by a one-byte length.
func readPString(r *bufio.Reader) (string, error) {
	n, err := r.ReadByte()
	if err != nil {
		return "", err
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", err
	}
	return string(b), nil
}

// appendPString appends s to b preceded by a one-byte length. It returns an error, naming s by
// what, if s is longer than 255 bytes.
func appendPString(b []byte, what string, s []byte) ([]byte, error) {
	if len(s) > math.MaxUint8 {
		return nil, fmt.Errorf("%s of %d bytes exceeds the %d byte limit", what, len(s), math.MaxUint8)
	}
	b = append(b, byte(len(s)))
	return append(b, s...), nil
}
