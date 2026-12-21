package hotline

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilePath_UnmarshalBinary(t *testing.T) {
	type args struct {
		b []byte
	}
	tests := []struct {
		name    string
		args    args
		want    FilePath
		wantErr bool
	}{
		{
			name: "unmarshals bytes into struct",
			args: args{b: []byte{
				0x00, 0x02,
				0x00, 0x00,
				0x0f,
				0x46, 0x69, 0x72, 0x73, 0x74, 0x20, 0x4c, 0x65, 0x76, 0x65, 0x6c, 0x20, 0x44, 0x69, 0x72,
				0x00, 0x00,
				0x08,
				0x41, 0x20, 0x53, 0x75, 0x62, 0x44, 0x69, 0x72,
			}},
			want: FilePath{
				Items: []FilePathItem{
					{Name: []byte("First Level Dir")},
					{Name: []byte("A SubDir")},
				},
			},
			wantErr: false,
		},
		{
			name: "handles empty data payload",
			args: args{b: []byte{
				0x00, 0x00,
			}},
			want: FilePath{
				Items: []FilePathItem(nil),
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fp FilePath
			if err := fp.UnmarshalBinary(tt.args.b); (err != nil) != tt.wantErr {
				t.Errorf("Write() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !assert.Equal(t, tt.want, fp) {
				t.Errorf("Read() got = %v, want %v", fp, tt.want)
			}
		})
	}
}

func TestFilePath_MarshalBinary(t *testing.T) {
	got, err := NewFilePath("First Level Dir", "A SubDir").MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, []byte{
		0x00, 0x02,
		0x00, 0x00,
		0x0f,
		0x46, 0x69, 0x72, 0x73, 0x74, 0x20, 0x4c, 0x65, 0x76, 0x65, 0x6c, 0x20, 0x44, 0x69, 0x72,
		0x00, 0x00,
		0x08,
		0x41, 0x20, 0x53, 0x75, 0x62, 0x44, 0x69, 0x72,
	}, got)

	root, err := FilePath{}.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, []byte{0, 0}, root, "the root path has no items")

	var back FilePath
	require.NoError(t, back.UnmarshalBinary(got))
	assert.Equal(t, NewFilePath("First Level Dir", "A SubDir"), back)
}

// A name keeps a slash as a character: it is not split into two items.
func TestNewFilePath_keepsSlashesInNames(t *testing.T) {
	fp := NewFilePath("a/b", "c")
	assert.Equal(t, 2, fp.Len())
	assert.Equal(t, []byte("a/b"), fp.Items[0].Name)
}

func TestFilePath_MarshalBinary_nameLimit(t *testing.T) {
	_, err := NewFilePath(string(bytes.Repeat([]byte{'x'}, 255))).MarshalBinary()
	require.NoError(t, err)

	_, err = NewFilePath(string(bytes.Repeat([]byte{'x'}, 256))).MarshalBinary()
	require.ErrorContains(t, err, "256 bytes exceeds the 255 byte limit")
}
