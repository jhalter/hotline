package hotline

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReadUser(t *testing.T) {
	type args struct {
		b []byte
	}
	tests := []struct {
		name    string
		args    args
		want    *User
		wantErr bool
	}{
		{
			name: "returns expected User struct",
			args: args{
				b: []byte{
					0x00, 0x01,
					0x07, 0xd0,
					0x00, 0x01,
					0x00, 0x03,
					0x61, 0x61, 0x61,
				},
			},
			want: &User{
				ID:    1,
				Icon:  0x07d0,
				Flags: 1,
				Name:  "aaa",
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var user User
			err := user.UnmarshalBinary(tt.args.b)
			if (err != nil) != tt.wantErr {
				t.Errorf("ReadUser() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !assert.Equal(t, tt.want, &user) {
				t.Errorf("ReadUser() got = %v, want %v", user, tt.want)
			}
		})
	}
}

func TestObfuscate(t *testing.T) {
	type args struct {
		encodedString []byte
	}
	tests := []struct {
		name string
		args args
		want []byte
	}{
		{
			name: "encodes bytes to expected string",
			args: args{
				encodedString: []byte("guest"),
			},
			want: []byte{0x98, 0x8a, 0x9a, 0x8c, 0x8b},
		},
		{
			name: "encodes bytes with numerals to expected string",
			args: args{
				encodedString: []byte("foo1"),
			},
			want: []byte{0x99, 0x90, 0x90, 0xce},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Obfuscate(tt.args.encodedString); !bytes.Equal(got, tt.want) {
				t.Errorf("NegatedUserString() = %x, want %x", got, tt.want)
			}
		})
	}
}

func TestUserFlags(t *testing.T) {
	var f UserFlags
	f.Set(UserFlagAdmin, true)
	f.Set(UserFlagRefusePChat, true)
	assert.True(t, f.IsSet(UserFlagAdmin))
	assert.False(t, f.IsSet(UserFlagAway))
	assert.Equal(t, []byte{0, 0b1010}, f.Bytes(), "admin is bit 1 and refuse private chat bit 3")

	f.Set(UserFlagAdmin, false)
	assert.False(t, f.IsSet(UserFlagAdmin))
	assert.True(t, f.IsSet(UserFlagRefusePChat))
}

// The flag and option constants are bit masks with the protocol's values, not bit positions.
func TestUserFlagAndOptionValues(t *testing.T) {
	assert.Equal(t, UserFlags(1), UserFlagAway)
	assert.Equal(t, UserFlags(2), UserFlagAdmin)
	assert.Equal(t, UserFlags(4), UserFlagRefusePM)
	assert.Equal(t, UserFlags(8), UserFlagRefusePChat)
	assert.Equal(t, UserOptions(1), UserOptRefusePM)
	assert.Equal(t, UserOptions(2), UserOptRefuseChat)
	assert.Equal(t, UserOptions(4), UserOptAutoResponse)
	var opts UserOptions
	opts.Set(UserOptRefuseChat, true)
	assert.True(t, opts.IsSet(UserOptRefuseChat))
	assert.False(t, opts.IsSet(UserOptRefusePM))
	assert.Equal(t, []byte{0, 2}, opts.Bytes())
	opts.Set(UserOptRefuseChat, false)
	assert.Equal(t, UserOptions(0), opts)
}

func TestUser_MarshalBinaryRejectsLongName(t *testing.T) {
	_, err := User{Name: strings.Repeat("x", 65536)}.MarshalBinary()
	assert.Error(t, err)
}
