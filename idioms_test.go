package hotline

import (
	"bytes"
	"fmt"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTranType_String(t *testing.T) {
	assert.Equal(t, "Get file list", TranGetFileNameList.String())
	assert.Equal(t, "TranType(9999)", TranType(9999).String())
	assert.Equal(t, "Keepalive", fmt.Sprint(TranKeepAlive))
}

func TestTransaction_Field(t *testing.T) {
	tran := NewTransaction(TranChatSend, NewField(FieldData, []byte("a")), NewField(FieldData, []byte("b")))

	assert.Equal(t, []byte("b"), tran.Field(FieldData).Data, "last field of the type")

	missing := tran.Field(FieldUserName)
	require.NotNil(t, missing)
	assert.Empty(t, missing.Data)

	f := tran.Field(FieldData)
	f.Type = FieldUserName
	assert.Equal(t, FieldData, tran.Fields[1].Type)
	f.Data[0] = 'c'
	assert.Equal(t, []byte("c"), tran.Fields[1].Data)
}

func TestTransaction_MarshalBinaryDerivesSizes(t *testing.T) {
	tran := Transaction{Type: TranChatSend, ID: 0x01020304, IsReply: true, ErrorCode: 7, Fields: []Field{
		{Type: FieldData, Data: []byte("hai")},
	}}
	got, err := tran.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, []byte{
		0, 1, // flags, is reply
		0, 105, // type
		1, 2, 3, 4, // ID
		0, 0, 0, 7, // error code
		0, 0, 0, 9, // total size
		0, 0, 0, 9, // data size
		0, 1, // field count
		0, 101, 0, 3, 'h', 'a', 'i',
	}, got)
}

func TestMarshalBinary_RejectsValuesTooLongToEncode(t *testing.T) {
	long := bytes.Repeat([]byte{'x'}, 65536)

	_, err := Field{Type: FieldData, Data: long}.MarshalBinary()
	assert.Error(t, err, "field data over 65535 bytes")

	_, err = NewTransaction(TranChatSend, Field{Type: FieldData, Data: long}).MarshalBinary()
	assert.Error(t, err, "transaction with an oversized field")

	_, err = User{Name: string(long)}.MarshalBinary()
	assert.Error(t, err, "user name over 65535 bytes")

	_, err = FileNameWithInfo{Name: long}.MarshalBinary()
	assert.Error(t, err, "file name over 65535 bytes")
}

func TestFileNameWithInfo_NameLengthIsDerived(t *testing.T) {
	b, err := FileNameWithInfo{Type: "TEXT", Name: []byte("notes.txt")}.MarshalBinary()
	require.NoError(t, err)

	var got FileNameWithInfo
	require.NoError(t, got.UnmarshalBinary(b))
	assert.Equal(t, []byte("notes.txt"), got.Name)
	assert.Equal(t, FourCC("TEXT"), got.Type)
}

func TestNewField_CopiesDataAndIsNeverNil(t *testing.T) {
	assert.Equal(t, []byte{}, NewField(FieldData, nil).Data)

	data := []byte("abc")
	f := NewField(FieldData, data)
	data[0] = 'X'
	assert.Equal(t, []byte("abc"), f.Data)
}

// Servers tell a field that is present but empty from one that is missing by its data being
// non-nil, so decoding must keep that distinction.
func TestTransaction_EmptyFieldIsNotNil(t *testing.T) {
	b, err := NewTransaction(TranSetUser, NewField(FieldUserPassword, nil)).MarshalBinary()
	require.NoError(t, err)

	var got Transaction
	require.NoError(t, got.UnmarshalBinary(b))
	assert.NotNil(t, got.Field(FieldUserPassword).Data, "present but empty")
	assert.Nil(t, got.Field(FieldUserName).Data, "missing")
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

func TestIDs_Bytes(t *testing.T) {
	assert.Equal(t, []byte{0x01, 0x02}, ClientID(0x0102).Bytes())
	assert.Equal(t, []byte{0x01, 0x02, 0x03, 0x04}, ChatID(0x01020304).Bytes())

	id, ok := ClientIDFromBytes(ClientID(7).Bytes())
	assert.True(t, ok)
	assert.Equal(t, ClientID(7), id)
	chat, ok := ChatIDFromBytes(ChatID(9).Bytes())
	assert.True(t, ok)
	assert.Equal(t, ChatID(9), chat)
}

func TestHandshakeConstants(t *testing.T) {
	assert.Equal(t, []byte{'T', 'R', 'T', 'P', 'H', 'O', 'T', 'L', 0, 1, 0, 2}, []byte(ClientHandshake))
	assert.Equal(t, []byte{'T', 'R', 'T', 'P', 0, 0, 0, 0}, []byte(ServerHandshake))
}

func TestServerRecord_Addr(t *testing.T) {
	s := ServerRecord{IP: netip.AddrFrom4([4]byte{127, 0, 0, 1}), Port: 5500}
	assert.Equal(t, "127.0.0.1:5500", s.Addr())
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
	assert.Equal(t, []byte{0, 3}, FolderActionNextFile.Bytes())
	assert.Equal(t, NewsItemType(2), NewsBundle)
	assert.Equal(t, NewsItemType(3), NewsCategory)
}
