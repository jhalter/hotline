package hotline

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_fieldScanner(t *testing.T) {
	type args struct {
		data []byte
		in1  bool
	}
	tests := []struct {
		name        string
		args        args
		wantAdvance int
		wantToken   []byte
		wantErr     assert.ErrorAssertionFunc
	}{
		{
			name: "when too few bytes are provided to read the field size",
			args: args{
				data: []byte{},
				in1:  false,
			},
			wantAdvance: 0,
			wantToken:   []byte(nil),
			wantErr:     assert.NoError,
		},
		{
			name: "when too few bytes are provided to read the full payload",
			args: args{
				data: []byte{
					0, 1,
					0, 4,
					0, 0,
				},
				in1: false,
			},
			wantAdvance: 0,
			wantToken:   []byte(nil),
			wantErr:     assert.NoError,
		},
		{
			name: "when a full field is provided",
			args: args{
				data: []byte{
					0, 1,
					0, 4,
					0, 0,
					0, 0,
				},
				in1: false,
			},
			wantAdvance: 8,
			wantToken: []byte{
				0, 1,
				0, 4,
				0, 0,
				0, 0,
			},
			wantErr: assert.NoError,
		},
		{
			name: "when a full field plus extra bytes are provided",
			args: args{
				data: []byte{
					0, 1,
					0, 4,
					0, 0,
					0, 0,
					1, 1,
				},
				in1: false,
			},
			wantAdvance: 8,
			wantToken: []byte{
				0, 1,
				0, 4,
				0, 0,
				0, 0,
			},
			wantErr: assert.NoError,
		},
		{
			name:        "when the input ends inside a field's header",
			args:        args{data: []byte{0, 1, 0}, in1: true},
			wantAdvance: 0,
			wantToken:   nil,
			wantErr:     unexpectedEOF,
		},
		{
			name:        "when the input ends inside a field's data",
			args:        args{data: []byte{0, 1, 0, 4, 0, 0}, in1: true},
			wantAdvance: 0,
			wantToken:   nil,
			wantErr:     unexpectedEOF,
		},
		{
			name:        "when the input ends with no data left",
			args:        args{data: []byte{}, in1: true},
			wantAdvance: 0,
			wantToken:   nil,
			wantErr:     assert.NoError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotAdvance, gotToken, err := FieldScanner(tt.args.data, tt.args.in1)
			if !tt.wantErr(t, err, fmt.Sprintf("FieldScanner(%v, %v)", tt.args.data, tt.args.in1)) {
				return
			}
			assert.Equalf(t, tt.wantAdvance, gotAdvance, "FieldScanner(%v, %v)", tt.args.data, tt.args.in1)
			assert.Equalf(t, tt.wantToken, gotToken, "FieldScanner(%v, %v)", tt.args.data, tt.args.in1)
		})
	}
}

func TestField_MarshalBinary(t *testing.T) {
	f := Field{
		Type: FieldType(0x62),
		Data: []byte("hai!"),
	}
	want := []byte{
		0x00, 0x62,
		0x00, 0x04,
		0x68, 0x61, 0x69, 0x21,
	}

	got, err := f.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, want, got)

	// Encoding has no hidden state: a second call returns the same bytes.
	again, err := f.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, want, again)
}

func TestField_DecodeInt(t *testing.T) {
	type fields struct {
		Data []byte
	}
	tests := []struct {
		name    string
		fields  fields
		want    int
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name:    "with 2 bytes of input",
			fields:  fields{Data: []byte{0, 1}},
			want:    1,
			wantErr: assert.NoError,
		},
		{
			name:    "with 4 bytes of input",
			fields:  fields{Data: []byte{0, 1, 0, 0}},
			want:    65536,
			wantErr: assert.NoError,
		},
		{
			name:    "with invalid number of bytes of input",
			fields:  fields{Data: []byte{1, 0, 0, 0, 0, 0, 0, 0}},
			want:    0,
			wantErr: assert.Error,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &Field{
				Data: tt.fields.Data,
			}
			got, err := f.DecodeInt()
			if !tt.wantErr(t, err) {
				return
			}
			assert.Equalf(t, tt.want, got, "DecodeInt()")
		})
	}
}

func TestField_DecodeNewsPath(t *testing.T) {
	type fields struct {
		Data []byte
	}
	tests := []struct {
		name    string
		fields  fields
		want    []string
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name:    "empty field data",
			fields:  fields{Data: []byte{}},
			want:    []string{},
			wantErr: assert.NoError,
		},
		{
			name:    "one byte of data returns an error instead of panicking",
			fields:  fields{Data: []byte{0x00}},
			want:    nil,
			wantErr: assert.Error,
		},
		{
			name: "declared path count exceeding available items returns an error",
			fields: fields{Data: []byte{
				0x00, 0x02, // path count = 2
				0x00, 0x00, 0x05, // 2 bytes unused + 1 byte length (5)
				0x48, 0x65, 0x6c, 0x6c, 0x6f, // "Hello" (only 1 item present)
			}},
			want:    nil,
			wantErr: assert.Error,
		},
		{
			name: "item length past the end of the field returns an error instead of panicking",
			fields: fields{Data: []byte{
				0x00, 0x01, // path count = 1
				0x00, 0x00, 0xff, // 2 bytes unused + 1 byte length (255)
				0x48, 0x69, // "Hi" (only 2 bytes present)
			}},
			want:    nil,
			wantErr: assert.Error,
		},
		{
			name: "single path",
			fields: fields{Data: []byte{
				0x00, 0x01, // path count = 1
				0x00, 0x00, 0x05, // 2 bytes unused + 1 byte length (5)
				0x48, 0x65, 0x6c, 0x6c, 0x6f, // "Hello"
			}},
			want:    []string{"Hello"},
			wantErr: assert.NoError,
		},
		{
			name: "multiple paths",
			fields: fields{Data: []byte{
				0x00, 0x02, // path count = 2
				0x00, 0x00, 0x05, // 2 bytes unused + 1 byte length (5)
				0x48, 0x65, 0x6c, 0x6c, 0x6f, // "Hello"
				0x00, 0x00, 0x05, // 2 bytes unused + 1 byte length (5)
				0x57, 0x6f, 0x72, 0x6c, 0x64, // "World"
			}},
			want:    []string{"Hello", "World"},
			wantErr: assert.NoError,
		},
		{
			name: "example from comments - nested categories",
			fields: fields{Data: []byte{
				0x00, 0x03, // path count = 3
				0x00, 0x00, 0x10, // 2 bytes unused + 1 byte length (16)
				0x54, 0x6f, 0x70, 0x20, 0x4c, 0x65, 0x76, 0x65, 0x6c, 0x20, 0x42, 0x75, 0x6e, 0x64, 0x6c, 0x65, // "Top Level Bundle"
				0x00, 0x00, 0x13, // 2 bytes unused + 1 byte length (19)
				0x53, 0x65, 0x63, 0x6f, 0x6e, 0x64, 0x20, 0x4c, 0x65, 0x76, 0x65, 0x6c, 0x20, 0x42, 0x75, 0x6e, 0x64, 0x6c, 0x65, // "Second Level Bundle"
				0x00, 0x00, 0x0f, // 2 bytes unused + 1 byte length (15)
				0x4e, 0x65, 0x73, 0x74, 0x65, 0x64, 0x20, 0x43, 0x61, 0x74, 0x65, 0x67, 0x6f, 0x72, 0x79, // "Nested Category"
			}},
			want:    []string{"Top Level Bundle", "Second Level Bundle", "Nested Category"},
			wantErr: assert.NoError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &Field{
				Data: tt.fields.Data,
			}
			got, err := f.DecodeNewsPath()
			if !tt.wantErr(t, err, "DecodeNewsPath()") {
				return
			}
			assert.Equalf(t, tt.want, got, "DecodeNewsPath()")
		})
	}
}

// unexpectedEOF asserts that err wraps io.ErrUnexpectedEOF.
func unexpectedEOF(t assert.TestingT, err error, msgAndArgs ...interface{}) bool {
	return assert.ErrorIs(t, err, io.ErrUnexpectedEOF, msgAndArgs...)
}

// TestFieldScannerReportsTruncatedFieldThroughScanner checks that a bufio.Scanner using
// FieldScanner stops with an error, instead of dropping a cut-short field.
func TestFieldScannerReportsTruncatedFieldThroughScanner(t *testing.T) {
	scanner := bufio.NewScanner(bytes.NewReader([]byte{0, 1, 0, 2, 'h', 'i', 0, 2, 0, 9, 'x'}))
	scanner.Split(FieldScanner)

	require.True(t, scanner.Scan())
	assert.Equal(t, []byte{0, 1, 0, 2, 'h', 'i'}, scanner.Bytes())
	assert.False(t, scanner.Scan())
	assert.ErrorIs(t, scanner.Err(), io.ErrUnexpectedEOF)
}

// A news path declaring more items than its bytes can hold is refused without allocating for the
// count it declares.
func TestField_DecodeNewsPathAllocatesForTheBytesPresent(t *testing.T) {
	f := NewField(FieldNewsPath, []byte{0xff, 0xff})
	_, err := f.DecodeNewsPath()
	require.Error(t, err)

	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	before := stats.TotalAlloc
	for range 10 {
		_, _ = f.DecodeNewsPath()
	}
	runtime.ReadMemStats(&stats)
	assert.Less(t, (stats.TotalAlloc-before)/10, uint64(64<<10), "bytes allocated per decode")
}
