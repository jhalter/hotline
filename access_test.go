package hotline

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func Test_accessBitmap_IsSet(t *testing.T) {
	type args struct {
		i Access
	}
	tests := []struct {
		name string
		bits AccessBitmap
		args args
		want bool
	}{
		{
			name: "returns true when bit is set",
			bits: func() (access AccessBitmap) {
				access.Set(22)
				return access
			}(),
			args: args{i: 22},
			want: true,
		},
		{
			name: "returns false when bit is unset",
			bits: AccessBitmap{},
			args: args{i: 22},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equalf(t, tt.want, tt.bits.IsSet(tt.args.i), "IsSet(%v)", tt.args.i)
		})
	}
}

func TestAccessBitmapBitOrder(t *testing.T) {
	var bits AccessBitmap
	bits.Set(AccessDeleteFile)
	bits.Set(AccessDownloadFolder)
	bits.Set(63)
	assert.Equal(t, AccessBitmap{0x80, 0, 0, 0, 0x01, 0, 0, 0x01}, bits)
	assert.True(t, bits.IsSet(63))
	assert.False(t, bits.IsSet(AccessUploadFile))
}

func TestAccessBitmapPanicsOutOfRange(t *testing.T) {
	var bits AccessBitmap
	assert.PanicsWithValue(t, "hotline: access privilege 64 is out of range: an AccessBitmap holds 0 to 63", func() { bits.Set(64) })
	assert.Panics(t, func() { bits.IsSet(255) })
	assert.Equal(t, AccessBitmap{}, bits)
}
