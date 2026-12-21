package hotline

import (
	"bytes"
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
