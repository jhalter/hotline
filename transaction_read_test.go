package hotline

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadTransaction(t *testing.T) {
	t.Run("rejects an oversized body", func(t *testing.T) {
		header := make([]byte, tranHeaderLen)
		binary.BigEndian.PutUint32(header[12:16], MaxTransactionSize+1)
		_, err := ReadTransaction(bytes.NewReader(header))
		assert.ErrorContains(t, err, "exceeds")
	})

	t.Run("reports a truncated body", func(t *testing.T) {
		raw, err := NewTransaction(TranChatSend, NewField(FieldData, []byte("hello"))).MarshalBinary()
		require.NoError(t, err)
		_, err = ReadTransaction(bytes.NewReader(raw[:len(raw)-1]))
		assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	})

	t.Run("returns EOF between transactions", func(t *testing.T) {
		_, err := ReadTransaction(bytes.NewReader(nil))
		assert.ErrorIs(t, err, io.EOF)
	})
}

func TestTransaction_Err(t *testing.T) {
	assert.NoError(t, (&Transaction{IsReply: true}).Err())

	err := (&Transaction{IsReply: true, ErrorCode: 1, Fields: []Field{NewField(FieldError, []byte("Bad password."))}}).Err()
	var re *ReplyError
	require.ErrorAs(t, err, &re)
	assert.Equal(t, ReplyError{Code: 1, Text: "Bad password."}, *re)
	assert.EqualError(t, err, "server error: Bad password.")

	assert.EqualError(t, (&Transaction{ErrorCode: 7}).Err(), "server error 7")
}

func TestNewTransaction_leavesIDToTheSender(t *testing.T) {
	assert.Zero(t, NewTransaction(TranChatSend).ID)
}

func BenchmarkReadTransaction(b *testing.B) {
	for _, count := range []int{1, 100, 1000} {
		b.Run(fmt.Sprintf("%d_fields", count), func(b *testing.B) {
			data, err := benchmarkTransaction(count).MarshalBinary()
			require.NoError(b, err)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			var r bytes.Reader
			for b.Loop() {
				r.Reset(data)
				if _, err := ReadTransaction(&r); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
