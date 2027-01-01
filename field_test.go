package hotline

import (
	"bytes"
	"encoding"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

func TestField_AppendBinary(t *testing.T) {
	field := NewField(FieldData, []byte("hi"))
	var appender encoding.BinaryAppender = field
	buf := make([]byte, 1, 7)
	buf[0] = 42
	got, err := appender.AppendBinary(buf)
	require.NoError(t, err)
	assert.Equal(t, []byte{42, 0, 101, 0, 2, 'h', 'i'}, got)
	assert.Same(t, &buf[0], &got[0])

	_, err = (Field{Data: make([]byte, 65536)}).AppendBinary(buf)
	require.Error(t, err)
	assert.Equal(t, []byte{42}, buf)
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
			name:    "zero count",
			fields:  fields{Data: []byte{0, 0}},
			want:    []string{},
			wantErr: assert.NoError,
		},
		{
			name:    "ignore reserved and trailing bytes",
			fields:  fields{Data: []byte{0, 2, 1, 2, 0, 0, 0, 1, 'a', 'b'}},
			want:    []string{"", "a"},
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
			name: "nested categories",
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

func TestMarshalFields(t *testing.T) {
	got, err := MarshalFields([]Field{NewField(FieldUserName, []byte("Al")), NewField(FieldUserPassword, nil)})
	require.NoError(t, err)
	assert.Equal(t, []byte{
		0, 2, // field count
		0, 102, 0, 2, 'A', 'l',
		0, 106, 0, 0,
	}, got)

	got, err = MarshalFields(nil)
	require.NoError(t, err)
	assert.Equal(t, []byte{0, 0}, got, "an empty list is its count alone")
}

func TestMarshalFields_RejectsWhatItCannotEncode(t *testing.T) {
	_, err := MarshalFields([]Field{{Type: FieldData, Data: make([]byte, 65536)}})
	require.Error(t, err, "field data over 65535 bytes")

	_, err = MarshalFields(make([]Field, 65536))
	require.Error(t, err, "more fields than the count can declare")

	b, err := MarshalFields(make([]Field, 65535))
	require.NoError(t, err)
	fields, err := UnmarshalFields(b)
	require.NoError(t, err)
	assert.Len(t, fields, 65535)
}

func TestUnmarshalFields(t *testing.T) {
	want := []Field{
		NewField(FieldUserLogin, []byte("al")),
		NewField(FieldUserPassword, nil),
		NewField(FieldData, bytes.Repeat([]byte{'x'}, 65535)),
	}
	b, err := MarshalFields(want)
	require.NoError(t, err)

	got, err := UnmarshalFields(append(bytes.Clone(b), "trailing"...))
	require.NoError(t, err)
	assert.Equal(t, want, got)
	assert.NotNil(t, got[1].Data, "present but empty")

	clear(b)
	assert.Equal(t, want, got, "decoded fields do not alias the input")

	got, err = UnmarshalFields([]byte{0, 0})
	require.NoError(t, err)
	assert.Empty(t, got)
}

// A list cut short anywhere is an error, and none of its fields are returned.
func TestUnmarshalFields_Truncated(t *testing.T) {
	b, err := MarshalFields([]Field{NewField(FieldUserLogin, []byte("al")), NewField(FieldUserName, []byte("Al"))})
	require.NoError(t, err)
	for cut := range len(b) {
		fields, err := UnmarshalFields(b[:cut])
		assert.Error(t, err, "prefix of %d of %d bytes", cut, len(b))
		assert.Nil(t, fields, "prefix of %d of %d bytes", cut, len(b))
	}
}

func TestNewField_CopiesDataAndIsNeverNil(t *testing.T) {
	assert.Equal(t, []byte{}, NewField(FieldData, nil).Data)

	data := []byte("abc")
	f := NewField(FieldData, data)
	data[0] = 'X'
	assert.Equal(t, []byte("abc"), f.Data)
}

func TestField_MarshalBinaryRejectsOversizedData(t *testing.T) {
	_, err := Field{Type: FieldData, Data: make([]byte, 65536)}.MarshalBinary()
	require.Error(t, err)
}
