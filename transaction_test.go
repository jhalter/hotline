package hotline

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_transactionScanner(t *testing.T) {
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
			name: "when too few bytes are provided to read the transaction size",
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
					0,
					1,
					0, 0,
					0, 00, 00, 04,
					00, 00, 00, 00,
					00, 00, 00, 10,
					00, 00, 00, 10,
				},
				in1: false,
			},
			wantAdvance: 0,
			wantToken:   []byte(nil),
			wantErr:     assert.NoError,
		},
		{
			name: "when a full transaction is provided",
			args: args{
				data: []byte{
					0,
					1,
					0, 0,
					0, 00, 00, 0x04,
					00, 00, 00, 0x00,
					00, 00, 00, 0x10,
					00, 00, 00, 0x10,
					00, 02,
					00, 0x6c, // 108 - FieldTransferSize
					00, 02,
					0x63, 0x3b,
					00, 0x6b, // 107 = FieldRefNum
					00, 0x04,
					00, 0x02, 0x93, 0x47,
				},
				in1: false,
			},
			wantAdvance: 36,
			wantToken: []byte{
				0,
				1,
				0, 0,
				0, 00, 00, 0x04,
				00, 00, 00, 0x00,
				00, 00, 00, 0x10,
				00, 00, 00, 0x10,
				00, 02,
				00, 0x6c, // 108 - FieldTransferSize
				00, 02,
				0x63, 0x3b,
				00, 0x6b, // 107 = FieldRefNum
				00, 0x04,
				00, 0x02, 0x93, 0x47,
			},
			wantErr: assert.NoError,
		},
		{
			name: "when a full transaction plus extra bytes are provided",
			args: args{
				data: []byte{
					0,
					1,
					0, 0,
					0, 00, 00, 0x04,
					00, 00, 00, 0x00,
					00, 00, 00, 0x10,
					00, 00, 00, 0x10,
					00, 02,
					00, 0x6c, // 108 - FieldTransferSize
					00, 02,
					0x63, 0x3b,
					00, 0x6b, // 107 = FieldRefNum
					00, 0x04,
					00, 0x02, 0x93, 0x47,
					1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
				},
				in1: false,
			},
			wantAdvance: 36,
			wantToken: []byte{
				0,
				1,
				0, 0,
				0, 00, 00, 0x04,
				00, 00, 00, 0x00,
				00, 00, 00, 0x10,
				00, 00, 00, 0x10,
				00, 02,
				00, 0x6c, // 108 - FieldTransferSize
				00, 02,
				0x63, 0x3b,
				00, 0x6b, // 107 = FieldRefNum
				00, 0x04,
				00, 0x02, 0x93, 0x47,
			},
			wantErr: assert.NoError,
		},
		{
			name: "when two full transactions are provided",
			args: args{
				data: []byte{
					0,
					1,
					0, 0,
					0, 00, 00, 0x04,
					00, 00, 00, 0x00,
					00, 00, 00, 0x10,
					00, 00, 00, 0x10,
					00, 02,
					00, 0x6c, // 108 - FieldTransferSize
					00, 02,
					0x63, 0x3b,
					00, 0x6b, // 107 = FieldRefNum
					00, 0x04,
					00, 0x02, 0x93, 0x47,
					0,
					1,
					0, 0,
					0, 00, 00, 0x04,
					00, 00, 00, 0x00,
					00, 00, 00, 0x10,
					00, 00, 00, 0x10,
					00, 02,
					00, 0x6c, // 108 - FieldTransferSize
					00, 02,
					0x63, 0x3b,
					00, 0x6b, // 107 = FieldRefNum
					00, 0x04,
					00, 0x02, 0x93, 0x47,
				},
				in1: false,
			},
			wantAdvance: 36,
			wantToken: []byte{
				0,
				1,
				0, 0,
				0, 00, 00, 0x04,
				00, 00, 00, 0x00,
				00, 00, 00, 0x10,
				00, 00, 00, 0x10,
				00, 02,
				00, 0x6c, // 108 - FieldTransferSize
				00, 02,
				0x63, 0x3b,
				00, 0x6b, // 107 = FieldRefNum
				00, 0x04,
				00, 0x02, 0x93, 0x47,
			},
			wantErr: assert.NoError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotAdvance, gotToken, err := TransactionScanner(tt.args.data, tt.args.in1)
			if !tt.wantErr(t, err, fmt.Sprintf("transactionScanner(%v, %v)", tt.args.data, tt.args.in1)) {
				return
			}
			assert.Equalf(t, tt.wantAdvance, gotAdvance, "transactionScanner(%v, %v)", tt.args.data, tt.args.in1)
			assert.Equalf(t, tt.wantToken, gotToken, "transactionScanner(%v, %v)", tt.args.data, tt.args.in1)
		})
	}
}

func TestTransaction_MarshalBinary(t *testing.T) {
	tran := Transaction{
		IsReply: true,
		ID:      2596996162,
		Fields: []Field{
			NewField(FieldData, []byte("TEST")),
		},
	}
	want := []byte{0x0, 0x1, 0x0, 0x0, 0x9a, 0xcb, 0x4, 0x42, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0xa, 0x0, 0x0, 0x0, 0xa, 0x0, 0x1, 0x0, 0x65, 0x0, 0x4, 0x54, 0x45, 0x53, 0x54}

	got, err := tran.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, want, got)

	// Encoding has no hidden state: a second call returns the same bytes.
	again, err := tran.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, want, again)
}

func TestTransaction_UnmarshalBinary(t1 *testing.T) {
	type args struct {
		p []byte
	}
	tests := []struct {
		name            string
		args            args
		wantErr         assert.ErrorAssertionFunc
		wantTransaction Transaction
	}{
		{
			name: "returns error if arg p is too small",
			args: args{p: []byte{
				0x00, 0x00,
			}},
			wantErr:         assert.Error,
			wantTransaction: Transaction{},
		},
		//{
		//	name: "returns error if param data is invalid",
		//	args: args{p: []byte{
		//		0x00, 0x00, 0x00, 0x69, 0x00, 0x00, 0x15, 0x72,
		//		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x09,
		//		0x00, 0x00, 0x00, 0x09, 0x00, 0x00, 0x00, 0x65,
		//		0x00, 0x03, 0x68, 0x61, 0x69,
		//	}},
		//	wantErr:         assert.Error,
		//	wantTransaction: Transaction{},
		//},
		{
			name: "writes bytes to transaction",
			args: args{p: []byte{
				0x00, 0x00, 0x00, 0x69, 0x00, 0x00, 0x15, 0x72,
				0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x09,
				0x00, 0x00, 0x00, 0x09, 0x00, 0x01, 0x00, 0x65,
				0x00, 0x03, 0x68, 0x61, 0x69,
			}},
			wantErr: assert.NoError,
			wantTransaction: Transaction{
				Type: TranChatSend,
				ID:   5490,
				Fields: []Field{
					{Type: FieldData, Data: []byte("hai")},
				},
			},
		},
	}
	for _, tt := range tests {
		t1.Run(tt.name, func(t1 *testing.T) {
			t := &Transaction{}
			err := t.UnmarshalBinary(tt.args.p)
			if !tt.wantErr(t1, err, fmt.Sprintf("UnmarshalBinary(%v)", tt.args.p)) {
				return
			}

			assert.Equal(t1, tt.wantTransaction, *t)
		})
	}
}

func TestTransaction_UnmarshalBinaryLargestField(t *testing.T) {
	// A field's data can be up to 65535 bytes, so the field itself is just over 64 KiB.
	for _, n := range []int{65532, 65533, 65535} {
		data := bytes.Repeat([]byte{'x'}, n)
		b, err := NewTransaction(TranChatMsg, NewField(FieldData, data), NewField(FieldUserName, []byte("a"))).MarshalBinary()
		require.NoError(t, err)

		var got Transaction
		require.NoError(t, got.UnmarshalBinary(b), "data of %d bytes", n)
		require.Len(t, got.Fields, 2)
		assert.Equal(t, data, got.Fields[0].Data)
		assert.Equal(t, []byte("a"), got.Fields[1].Data)
	}
}

func TestTransaction_UnmarshalBinaryReplacesFields(t *testing.T) {
	first, err := NewTransaction(TranChatMsg, NewField(FieldData, []byte("one")), NewField(FieldUserName, []byte("x"))).MarshalBinary()
	require.NoError(t, err)
	second, err := NewTransaction(TranChatMsg, NewField(FieldData, []byte("two"))).MarshalBinary()
	require.NoError(t, err)

	var tran Transaction
	require.NoError(t, tran.UnmarshalBinary(first))
	require.NoError(t, tran.UnmarshalBinary(second))
	require.Len(t, tran.Fields, 1)
	assert.Equal(t, []byte("two"), tran.Fields[0].Data)
}

func TestTransaction_UnmarshalBinaryFieldCountTooHigh(t *testing.T) {
	b, err := NewTransaction(TranChatMsg, NewField(FieldData, []byte("one"))).MarshalBinary()
	require.NoError(t, err)
	b[21] = 2 // declare a second field that is not there

	var tran Transaction
	assert.Error(t, tran.UnmarshalBinary(b))
}

// MarshalBinary refuses a transaction whose fields add up to more than ReadTransaction reads,
// without allocating it.
func TestTransaction_MarshalBinaryRefusesAnOversizedBody(t *testing.T) {
	field := NewField(FieldData, make([]byte, 65535))
	fields := make([]Field, MaxTransactionSize/(65535+4)+1) // just over the limit
	for i := range fields {
		fields[i] = field
	}
	_, err := Transaction{Type: TranGetFileNameList, IsReply: true, Fields: fields}.MarshalBinary()
	require.ErrorContains(t, err, "exceeds")

	b, err := Transaction{Type: TranGetFileNameList, IsReply: true, Fields: fields[:len(fields)-1]}.MarshalBinary()
	require.NoError(t, err, "a body within the limit is encoded")
	_, err = ReadTransaction(bytes.NewReader(b))
	require.NoError(t, err, "and read back")
}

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

func TestTransaction_MarshalBinaryRejectsOversizedField(t *testing.T) {
	_, err := NewTransaction(TranChatSend, Field{Type: FieldData, Data: make([]byte, 65536)}).MarshalBinary()
	require.Error(t, err)
}

func benchmarkTransaction(count int) Transaction {
	fields := make([]Field, count)
	for i := range fields {
		fields[i] = NewField(FieldData, make([]byte, 64))
	}
	return NewTransaction(TranGetFileNameList, fields...)
}

func BenchmarkTransactionMarshalBinary(b *testing.B) {
	for _, count := range []int{1, 100, 1000} {
		b.Run(fmt.Sprintf("%d_fields", count), func(b *testing.B) {
			t := benchmarkTransaction(count)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := t.MarshalBinary(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkTransactionUnmarshalBinary(b *testing.B) {
	for _, count := range []int{1, 100, 1000} {
		b.Run(fmt.Sprintf("%d_fields", count), func(b *testing.B) {
			data, err := benchmarkTransaction(count).MarshalBinary()
			require.NoError(b, err)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			var tr Transaction
			for b.Loop() {
				if err := tr.UnmarshalBinary(data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
