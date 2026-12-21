package hotline

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/big"
	"slices"
)

// GuestAccount is the account a server uses when a client logs in without a login name.
const GuestAccount = "guest"

// User flags are stored as a 2 byte bitmap and represent various user states
const (
	UserFlagAway        = 0 // User is away
	UserFlagAdmin       = 1 // User is admin
	UserFlagRefusePM    = 2 // User refuses private messages
	UserFlagRefusePChat = 3 // User refuses private chat
)

// User options are sent from clients and represent options set in the client's preferences.
const (
	UserOptRefusePM     = 0 // User has "Refuse private messages" pref set
	UserOptRefuseChat   = 1 // User has "Refuse private chat" pref set
	UserOptAutoResponse = 2 // User has "Automatic response" pref set
)

type UserFlags [2]byte

func (f *UserFlags) IsSet(i int) bool {
	flagBitmap := big.NewInt(int64(binary.BigEndian.Uint16(f[:])))
	return flagBitmap.Bit(i) == 1
}

func (f *UserFlags) Set(i int, newVal uint) {
	flagBitmap := big.NewInt(int64(binary.BigEndian.Uint16(f[:])))
	flagBitmap.SetBit(flagBitmap, i, newVal)
	binary.BigEndian.PutUint16(f[:], uint16(flagBitmap.Int64()))
}

type User struct {
	ID    [2]byte
	Icon  []byte // Size 2
	Flags []byte // Size 2
	Name  string // Variable length user name

}

// MarshalBinary encodes the user list entry.
func (u User) MarshalBinary() ([]byte, error) {
	nameLen := make([]byte, 2)
	binary.BigEndian.PutUint16(nameLen, uint16(len(u.Name)))

	b := slices.Concat(
		u.ID[:],
		fixed16(u.Icon),
		fixed16(u.Flags),
		nameLen,
		[]byte(u.Name),
	)

	return b, nil
}

// UnmarshalBinary decodes a user list entry.
func (u *User) UnmarshalBinary(p []byte) error {
	if len(p) < 8 {
		return fmt.Errorf("user entry too short: %d bytes", len(p))
	}
	namelen := int(binary.BigEndian.Uint16(p[6:8]))
	if len(p) < 8+namelen {
		return fmt.Errorf("user name overruns entry: need %d bytes, have %d", 8+namelen, len(p))
	}
	u.ID = [2]byte(p[0:2])
	u.Icon = bytes.Clone(p[2:4])
	u.Flags = bytes.Clone(p[4:6])
	u.Name = string(p[8 : 8+namelen])

	return nil
}

// fixed16 returns the 2-byte form of a protocol integer sent as 16 or 32 bits, so a malformed
// value cannot shift the fields that follow it in a user list entry. Other lengths encode as 0.
func fixed16(b []byte) []byte {
	switch len(b) {
	case 2:
		return b
	case 4:
		return b[2:]
	}
	return []byte{0, 0}
}

// EncodeString takes []byte s containing cleartext and rotates by 255 into obfuscated cleartext.
// The Hotline protocol uses this format for sending passwords over network.
// Not secure, but hey, it was the 90s!
func EncodeString(clearText []byte) []byte {
	obfuText := make([]byte, len(clearText))
	for i := 0; i < len(clearText); i++ {
		obfuText[i] = 255 - clearText[i]
	}
	return obfuText
}
