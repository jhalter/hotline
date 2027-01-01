package hotline

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrackerRegistration_Payload(t *testing.T) {
	type fields struct {
		Port        uint16
		UserCount   uint16
		PassID      uint32
		Name        string
		Description string
	}
	tests := []struct {
		name   string
		fields fields
		want   []byte
	}{
		{
			name: "returns expected payload bytes",
			fields: fields{
				Port:        16,
				UserCount:   2,
				PassID:      1,
				Name:        "Test Serv",
				Description: "Fooz",
			},
			want: []byte{
				0x00, 0x01,
				0x00, 0x10,
				0x00, 0x02,
				0x00, 0x00,
				0x00, 0x00, 0x00, 0x01,
				0x09,
				0x54, 0x65, 0x73, 0x74, 0x20, 0x53, 0x65, 0x72, 0x76,
				0x04,
				0x46, 0x6f, 0x6f, 0x7a,
				0x00,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := &TrackerRegistration{
				Port:        tt.fields.Port,
				UserCount:   tt.fields.UserCount,
				PassID:      tt.fields.PassID,
				Name:        tt.fields.Name,
				Description: tt.fields.Description,
			}

			got, err := tr.MarshalBinary()
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

type mockConn struct {
	readBuffer  *bytes.Buffer
	writeBuffer *bytes.Buffer
	closed      bool
}

func (m *mockConn) Read(b []byte) (n int, err error) {
	return m.readBuffer.Read(b)
}

func (m *mockConn) Write(b []byte) (n int, err error) {
	return m.writeBuffer.Write(b)
}

func (m *mockConn) Close() error {
	m.closed = true
	return nil
}

func TestTrackerListing(t *testing.T) {
	tests := []struct {
		name       string
		mockConn   *mockConn
		wantErr    bool
		wantResult []ServerRecord
	}{
		{
			name: "Successful retrieval",
			mockConn: &mockConn{
				readBuffer: bytes.NewBuffer([]byte{
					// TrackerHeader
					0x48, 0x54, 0x52, 0x4B, // Protocol "HTRK"
					0x00, 0x01, // Version 1
					// ServerInfoHeader
					0x00, 0x01, // MsgType (1)
					0x00, 0x14, // MsgDataSize (20)
					0x00, 0x02, // SrvCount (2)
					0x00, 0x02, // BatchSize (2)
					// ServerRecord 1
					192, 168, 1, 1, // IP address
					0x1F, 0x90, // Port 8080
					0x00, 0x10, // NumUsers 16
					0x00, 0x00, // TLSPort
					0x04,               // NameSize
					'S', 'e', 'r', 'v', // Name
					0x0B,                                                  // DescriptionSize
					'M', 'y', ' ', 'S', 'e', 'r', 'v', 'e', 'r', ' ', '1', // Description
					// ServerRecord 2
					10, 0, 0, 1, // IP address
					0x1F, 0x91, // Port 8081
					0x00, 0x05, // NumUsers 5
					0x00, 0x00, // TLSPort
					0x04,               // NameSize
					'S', 'e', 'r', 'v', // Name
					0x0B,                                                  // DescriptionSize
					'M', 'y', ' ', 'S', 'e', 'r', 'v', 'e', 'r', ' ', '2', // Description
				}),
				writeBuffer: &bytes.Buffer{},
			},
			wantErr: false,
			wantResult: []ServerRecord{
				{
					IP:          netip.AddrFrom4([4]byte{192, 168, 1, 1}),
					Port:        8080,
					NumUsers:    16,
					TLSPort:     0,
					Name:        "Serv",
					Description: "My Server 1",
				},
				{
					IP:          netip.AddrFrom4([4]byte{10, 0, 0, 1}),
					Port:        8081,
					NumUsers:    5,
					TLSPort:     0,
					Name:        "Serv",
					Description: "My Server 2",
				},
			},
		},
		{
			name: "Write error",
			mockConn: &mockConn{
				readBuffer:  &bytes.Buffer{},
				writeBuffer: &bytes.Buffer{},
			},
			wantErr:    true,
			wantResult: nil,
		},
		{
			name: "Read error on TrackerHeader",
			mockConn: &mockConn{
				readBuffer: bytes.NewBuffer([]byte{
					// incomplete data to cause read error
					0x48,
				}),
				writeBuffer: &bytes.Buffer{},
			},
			wantErr:    true,
			wantResult: nil,
		},
		{
			name: "Read error on ServerInfoHeader",
			mockConn: &mockConn{
				readBuffer: bytes.NewBuffer([]byte{
					// TrackerHeader
					0x48, 0x54, 0x52, 0x4B, // Protocol "HTRK"
					0x00, 0x01, // Version 1
					// incomplete ServerInfoHeader
					0x00,
				}),
				writeBuffer: &bytes.Buffer{},
			},
			wantErr:    true,
			wantResult: nil,
		},
		{
			name: "Scanner error",
			mockConn: &mockConn{
				readBuffer: bytes.NewBuffer([]byte{
					// TrackerHeader
					0x48, 0x54, 0x52, 0x4B, // Protocol "HTRK"
					0x00, 0x01, // Version 1
					// ServerInfoHeader
					0x00, 0x01, // MsgType (1)
					0x00, 0x14, // MsgDataSize (20)
					0x00, 0x01, // SrvCount (1)
					0x00, 0x01, // BatchSize (1)
					// incomplete ServerRecord to cause scanner error
					192, 168, 1, 1,
				}),
				writeBuffer: &bytes.Buffer{},
			},
			wantErr:    true,
			wantResult: nil,
		},
		{
			name: "Multiple batches with ServerInfoHeaders",
			mockConn: &mockConn{
				readBuffer: bytes.NewBuffer([]byte{
					// TrackerHeader
					0x48, 0x54, 0x52, 0x4B, // Protocol "HTRK"
					0x00, 0x01, // Version 1
					// First ServerInfoHeader
					0x00, 0x01, // MsgType (1)
					0x00, 0x14, // MsgDataSize (20)
					0x00, 0x03, // SrvCount (3 total)
					0x00, 0x02, // BatchSize (2 in first batch)
					// ServerRecord 1
					192, 168, 1, 1, // IP address
					0x1F, 0x90, // Port 8080
					0x00, 0x0A, // NumUsers 10
					0x00, 0x00, // TLSPort
					0x07,                              // NameSize
					'S', 'e', 'r', 'v', 'e', 'r', '1', // Name
					0x0C,                                                       // DescriptionSize
					'F', 'i', 'r', 's', 't', ' ', 'b', 'a', 't', 'c', 'h', '1', // Description
					// ServerRecord 2
					192, 168, 1, 2, // IP address
					0x1F, 0x91, // Port 8081
					0x00, 0x14, // NumUsers 20
					0x00, 0x00, // TLSPort
					0x07,                              // NameSize
					'S', 'e', 'r', 'v', 'e', 'r', '2', // Name
					0x0C,                                                       // DescriptionSize
					'F', 'i', 'r', 's', 't', ' ', 'b', 'a', 't', 'c', 'h', '2', // Description
					// Second ServerInfoHeader (next batch)
					0x00, 0x01, // MsgType (1)
					0x00, 0x0A, // MsgDataSize (10)
					0x00, 0x03, // SrvCount (3 total - same)
					0x00, 0x01, // BatchSize (1 in second batch)
					// ServerRecord 3
					192, 168, 1, 3, // IP address
					0x1F, 0x92, // Port 8082
					0x00, 0x1E, // NumUsers 30
					0x00, 0x00, // TLSPort
					0x07,                              // NameSize
					'S', 'e', 'r', 'v', 'e', 'r', '3', // Name
					0x0D,                                                            // DescriptionSize
					'S', 'e', 'c', 'o', 'n', 'd', ' ', 'b', 'a', 't', 'c', 'h', '1', // Description
				}),
				writeBuffer: &bytes.Buffer{},
			},
			wantErr: false,
			wantResult: []ServerRecord{
				{
					IP:          netip.AddrFrom4([4]byte{192, 168, 1, 1}),
					Port:        8080,
					NumUsers:    10,
					TLSPort:     0,
					Name:        "Server1",
					Description: "First batch1",
				},
				{
					IP:          netip.AddrFrom4([4]byte{192, 168, 1, 2}),
					Port:        8081,
					NumUsers:    20,
					TLSPort:     0,
					Name:        "Server2",
					Description: "First batch2",
				},
				{
					IP:          netip.AddrFrom4([4]byte{192, 168, 1, 3}),
					Port:        8082,
					NumUsers:    30,
					TLSPort:     0,
					Name:        "Server3",
					Description: "Second batch1",
				},
			},
		},
		{
			name: "Three batches",
			mockConn: &mockConn{
				readBuffer: bytes.NewBuffer([]byte{
					// TrackerHeader
					0x48, 0x54, 0x52, 0x4B, // Protocol "HTRK"
					0x00, 0x01, // Version 1
					// First ServerInfoHeader
					0x00, 0x01, // MsgType (1)
					0x00, 0x0A, // MsgDataSize
					0x00, 0x04, // SrvCount (4 total)
					0x00, 0x02, // BatchSize (2 in first batch)
					// ServerRecord 1
					192, 168, 1, 1, // IP
					0x15, 0x7c, // Port 5500
					0x00, 0x01, // NumUsers 1
					0x00, 0x00, // TLSPort
					0x01, // NameSize
					'A',  // Name
					0x01, // DescriptionSize
					'1',  // Description
					// ServerRecord 2
					192, 168, 1, 2, // IP
					0x15, 0x7c, // Port 5500
					0x00, 0x02, // NumUsers 2
					0x00, 0x00, // TLSPort
					0x01, // NameSize
					'B',  // Name
					0x01, // DescriptionSize
					'2',  // Description
					// Second ServerInfoHeader
					0x00, 0x01, // MsgType (1)
					0x00, 0x0A, // MsgDataSize
					0x00, 0x04, // SrvCount (4 total)
					0x00, 0x01, // BatchSize (1 in second batch)
					// ServerRecord 3
					192, 168, 1, 3, // IP
					0x15, 0x7c, // Port 5500
					0x00, 0x03, // NumUsers 3
					0x00, 0x00, // TLSPort
					0x01, // NameSize
					'C',  // Name
					0x01, // DescriptionSize
					'3',  // Description
					// Third ServerInfoHeader
					0x00, 0x01, // MsgType (1)
					0x00, 0x0A, // MsgDataSize
					0x00, 0x04, // SrvCount (4 total)
					0x00, 0x01, // BatchSize (1 in third batch)
					// ServerRecord 4
					192, 168, 1, 4, // IP
					0x15, 0x7c, // Port 5500
					0x00, 0x04, // NumUsers 4
					0x00, 0x00, // TLSPort
					0x01, // NameSize
					'D',  // Name
					0x01, // DescriptionSize
					'4',  // Description
				}),
				writeBuffer: &bytes.Buffer{},
			},
			wantErr: false,
			wantResult: []ServerRecord{
				{
					IP:          netip.AddrFrom4([4]byte{192, 168, 1, 1}),
					Port:        5500,
					NumUsers:    1,
					TLSPort:     0,
					Name:        "A",
					Description: "1",
				},
				{
					IP:          netip.AddrFrom4([4]byte{192, 168, 1, 2}),
					Port:        5500,
					NumUsers:    2,
					TLSPort:     0,
					Name:        "B",
					Description: "2",
				},
				{
					IP:          netip.AddrFrom4([4]byte{192, 168, 1, 3}),
					Port:        5500,
					NumUsers:    3,
					TLSPort:     0,
					Name:        "C",
					Description: "3",
				},
				{
					IP:          netip.AddrFrom4([4]byte{192, 168, 1, 4}),
					Port:        5500,
					NumUsers:    4,
					TLSPort:     0,
					Name:        "D",
					Description: "4",
				},
			},
		},
		{
			name: "Error reading second ServerInfoHeader",
			mockConn: &mockConn{
				readBuffer: bytes.NewBuffer([]byte{
					// TrackerHeader
					0x48, 0x54, 0x52, 0x4B, // Protocol "HTRK"
					0x00, 0x01, // Version 1
					// First ServerInfoHeader
					0x00, 0x01, // MsgType (1)
					0x00, 0x0A, // MsgDataSize
					0x00, 0x02, // SrvCount (2 total)
					0x00, 0x01, // BatchSize (1 in first batch)
					// ServerRecord 1
					192, 168, 1, 1, // IP
					0x15, 0x7c, // Port 5500
					0x00, 0x01, // NumUsers 1
					0x00, 0x00, // TLSPort
					0x01, // NameSize
					'A',  // Name
					0x01, // DescriptionSize
					'1',  // Description
					// Incomplete second ServerInfoHeader
					0x00, 0x01, // MsgType only
				}),
				writeBuffer: &bytes.Buffer{},
			},
			wantErr:    true,
			wantResult: nil,
		},
		{
			name: "Empty server list",
			mockConn: &mockConn{
				readBuffer: bytes.NewBuffer([]byte{
					// TrackerHeader
					0x48, 0x54, 0x52, 0x4B, // Protocol "HTRK"
					0x00, 0x01, // Version 1
					// ServerInfoHeader with 0 servers
					0x00, 0x01, // MsgType (1)
					0x00, 0x00, // MsgDataSize (0)
					0x00, 0x00, // SrvCount (0)
					0x00, 0x00, // BatchSize (0)
				}),
				writeBuffer: &bytes.Buffer{},
			},
			wantErr:    false,
			wantResult: []ServerRecord{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := TrackerListing(tt.mockConn)
			assert.False(t, tt.mockConn.closed, "the caller closes the connection")
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.wantResult, got)
			}
		})
	}
}

func TestTrackerListing_sendsRequest(t *testing.T) {
	conn := &mockConn{readBuffer: &bytes.Buffer{}, writeBuffer: &bytes.Buffer{}}
	_, _ = TrackerListing(conn)
	assert.Equal(t, []byte{'H', 'T', 'R', 'K', 0x00, 0x01}, conn.writeBuffer.Bytes())
}

func TestTrackerRegistration_MarshalBinary_allFields(t *testing.T) {
	tr := TrackerRegistration{
		Port:        5500,
		UserCount:   0x0102,
		TLSPort:     5600,
		PassID:      0x0a0b0c0d,
		Name:        "N",
		Description: "D",
		Password:    "pw",
	}
	got, err := tr.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, []byte{
		0x00, 0x01,
		0x15, 0x7c,
		0x01, 0x02,
		0x15, 0xe0,
		0x0a, 0x0b, 0x0c, 0x0d,
		0x01, 'N',
		0x01, 'D',
		0x02, 'p', 'w',
	}, got)
}

func TestTrackerRegistration_MarshalBinary_limits(t *testing.T) {
	long := strings.Repeat("x", 256)
	for what, tr := range map[string]TrackerRegistration{
		"name":        {Name: long},
		"description": {Description: long},
		"password":    {Password: long},
	} {
		_, err := tr.MarshalBinary()
		require.ErrorContains(t, err, what+" of 256 bytes exceeds the 255 byte limit")
	}
	_, err := TrackerRegistration{Name: long[:255], Description: long[:255], Password: long[:255]}.MarshalBinary()
	require.NoError(t, err)
}

func TestRegisterWithTracker(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = pc.Close() }()

	tr := TrackerRegistration{Port: 5500, UserCount: 3, PassID: 7, Name: "Server", Description: "Desc"}
	require.NoError(t, RegisterWithTracker(context.Background(), pc.LocalAddr().String(), tr))

	require.NoError(t, pc.SetReadDeadline(time.Now().Add(5*time.Second)))
	buf := make([]byte, 1024)
	n, _, err := pc.ReadFrom(buf)
	require.NoError(t, err)
	want, err := tr.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, want, buf[:n])
}

func TestRegisterWithTracker_errors(t *testing.T) {
	err := RegisterWithTracker(context.Background(), "127.0.0.1:1", TrackerRegistration{Name: strings.Repeat("x", 256)})
	require.ErrorContains(t, err, "exceeds the 255 byte limit", "nothing is sent for a registration that cannot be encoded")

	err = RegisterWithTracker(context.Background(), "no port", TrackerRegistration{})
	require.ErrorContains(t, err, "dial tracker")
}

// A reply cut short inside a header reports io.ErrUnexpectedEOF, as io.ReadFull does.
func TestTrackerListing_truncatedHeader(t *testing.T) {
	conn := &mockConn{readBuffer: bytes.NewBuffer([]byte{'H', 'T'}), writeBuffer: &bytes.Buffer{}}
	_, err := TrackerListing(conn)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

func TestServerRecord_Addr(t *testing.T) {
	s := ServerRecord{IP: netip.AddrFrom4([4]byte{127, 0, 0, 1}), Port: 5500}
	assert.Equal(t, "127.0.0.1:5500", s.Addr())
}
