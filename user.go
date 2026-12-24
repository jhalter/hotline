package hotline

import (
	"encoding/binary"
	"fmt"
	"math"
)

// GuestAccount is the account a server uses when a client logs in without a login name.
const GuestAccount = "guest"

// UserFlags is the bitmap of a user's states that a server sends in user lists and change
// notifications.
type UserFlags uint16

// The user flag bits.
const (
	UserFlagAway        UserFlags = 1 << iota // User is away
	UserFlagAdmin                             // User is admin
	UserFlagRefusePM                          // User refuses private messages
	UserFlagRefusePChat                       // User refuses private chat
)

// IsSet reports whether every bit of flag is set in f.
func (f UserFlags) IsSet(flag UserFlags) bool {
	return f&flag == flag
}

// Set sets or clears the bits of flag in f.
func (f *UserFlags) Set(flag UserFlags, on bool) {
	if on {
		*f |= flag
	} else {
		*f &^= flag
	}
}

// Bytes returns the flags in their 2-byte wire form.
func (f UserFlags) Bytes() []byte {
	return binary.BigEndian.AppendUint16(nil, uint16(f))
}

// UserOptions is the bitmap of preferences a client sends in FieldOptions with
// TranSetClientUserInfo and TranAgreed.
type UserOptions uint16

// The user option bits.
const (
	UserOptRefusePM     UserOptions = 1 << iota // "Refuse private messages" is set
	UserOptRefuseChat                           // "Refuse private chat" is set
	UserOptAutoResponse                         // "Automatic response" is set
)

// IsSet reports whether every bit of opt is set in o.
func (o UserOptions) IsSet(opt UserOptions) bool {
	return o&opt == opt
}

// Set sets or clears the bits of opt in o.
func (o *UserOptions) Set(opt UserOptions, on bool) {
	if on {
		*o |= opt
	} else {
		*o &^= opt
	}
}

// Bytes returns the options in their 2-byte wire form.
func (o UserOptions) Bytes() []byte {
	return binary.BigEndian.AppendUint16(nil, uint16(o))
}

// User is an entry in a server's user list.
type User struct {
	ID    ClientID
	Icon  uint16
	Flags UserFlags
	Name  string
}

// MarshalBinary encodes the user list entry.
func (u User) MarshalBinary() ([]byte, error) {
	if len(u.Name) > math.MaxUint16 {
		return nil, fmt.Errorf("user name of %d bytes exceeds the %d byte limit", len(u.Name), math.MaxUint16)
	}
	b := make([]byte, 0, 8+len(u.Name))
	b = binary.BigEndian.AppendUint16(b, uint16(u.ID))
	b = binary.BigEndian.AppendUint16(b, u.Icon)
	b = binary.BigEndian.AppendUint16(b, uint16(u.Flags))
	b = binary.BigEndian.AppendUint16(b, uint16(len(u.Name)))
	return append(b, u.Name...), nil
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
	u.ID = ClientID(binary.BigEndian.Uint16(p[0:2]))
	u.Icon = binary.BigEndian.Uint16(p[2:4])
	u.Flags = UserFlags(binary.BigEndian.Uint16(p[4:6]))
	u.Name = string(p[8 : 8+namelen])

	return nil
}

// Obfuscate returns a copy of p with every byte inverted (255 - b), the scrambling Hotline
// applies to logins and passwords on the wire. It is its own inverse, and it is not encryption.
func Obfuscate(p []byte) []byte {
	out := make([]byte, len(p))
	for i, b := range p {
		out[i] = 255 - b
	}
	return out
}
