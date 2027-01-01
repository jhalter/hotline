package hotline

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testPart is a header and the bytes of a body behind it.
func testPart(typ TranType, id uint32, total int, body []byte) []byte {
	b := []byte{0, 0}
	b = binary.BigEndian.AppendUint16(b, uint16(typ))
	b = binary.BigEndian.AppendUint32(b, id)
	b = binary.BigEndian.AppendUint32(b, 0)
	b = binary.BigEndian.AppendUint32(b, uint32(total))
	b = binary.BigEndian.AppendUint32(b, uint32(len(body)))
	return append(b, body...)
}

// testChatBody is the body of a chat line: the field count and one data field.
func testChatBody(t *testing.T, text string) []byte {
	t.Helper()
	b, err := NewTransaction(TranChatSend, NewField(FieldData, []byte(text))).MarshalBinary()
	require.NoError(t, err)
	return b[tranHeaderLen:]
}

// scanAll splits stream with a new assembler and returns the transactions and the error the
// scanner ended with.
func scanAll(t *testing.T, a *TransactionAssembler, stream []byte) ([]Transaction, error) {
	t.Helper()
	s := bufio.NewScanner(iotestOneByte{bytes.NewReader(stream)})
	s.Split(a.Split)
	var got []Transaction
	for s.Scan() {
		var tr Transaction
		require.NoError(t, tr.UnmarshalBinary(s.Bytes()))
		got = append(got, tr)
	}
	return got, s.Err()
}

// iotestOneByte hands a stream over a byte at a time, so that every part arrives in pieces.
type iotestOneByte struct{ r io.Reader }

func (o iotestOneByte) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return o.r.Read(p[:1])
}

func texts(trans []Transaction) []string {
	var s []string
	for _, tr := range trans {
		s = append(s, string(tr.Field(FieldData).Data))
	}
	return s
}

// These follow what Hotline Server 1.9.1 was measured doing with the same bytes.
func TestTransactionAssembler(t *testing.T) {
	body := testChatBody(t, "sent in parts of one transaction")
	n := len(body)

	t.Run("a transaction in one part", func(t *testing.T) {
		got, err := scanAll(t, new(TransactionAssembler), testPart(TranChatSend, 7, n, body))
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, TranChatSend, got[0].Type)
		assert.Equal(t, uint32(7), got[0].ID)
		assert.Equal(t, []string{"sent in parts of one transaction"}, texts(got))
	})

	t.Run("parts of any size are joined", func(t *testing.T) {
		for _, cuts := range [][]int{{15}, {8, 16}, {2}, {1}, {4, 8, 12, 16, 20, 24, 28, 32, 36}} {
			var stream []byte
			at := 0
			for _, c := range append(cuts, n) {
				stream = append(stream, testPart(TranChatSend, 7, n, body[at:c])...)
				at = c
			}
			got, err := scanAll(t, new(TransactionAssembler), stream)
			require.NoError(t, err)
			assert.Equal(t, []string{"sent in parts of one transaction"}, texts(got), "cut at %v", cuts)
		}
	})

	t.Run("parts that arrive together are taken in one call", func(t *testing.T) {
		// A Scanner reads from the stream before it calls again without a token, so the
		// transaction must not wait for that.
		stream := append(testPart(TranChatSend, 7, n, body[:8]), testPart(TranChatSend, 7, n, body[8:16])...)
		stream = append(stream, testPart(TranChatSend, 7, n, body[16:])...)
		advance, token, err := new(TransactionAssembler).Split(append(stream, 0, 0, 0), false)
		require.NoError(t, err)
		assert.Equal(t, len(stream), advance)
		var tr Transaction
		require.NoError(t, tr.UnmarshalBinary(token))
		assert.Equal(t, "sent in parts of one transaction", string(tr.Field(FieldData).Data))

		// An unfinished transaction is passed over, up to what is yet to arrive.
		advance, token, err = new(TransactionAssembler).Split(stream[:len(stream)-1], false)
		require.NoError(t, err)
		assert.Equal(t, 2*tranHeaderLen+16, advance)
		assert.Nil(t, token)
	})

	t.Run("the transaction after one in parts is read", func(t *testing.T) {
		next := testChatBody(t, "next")
		stream := append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranChatSend, 7, n, body[15:])...)
		stream = append(stream, testPart(TranChatSend, 8, len(next), next)...)
		got, err := scanAll(t, new(TransactionAssembler), stream)
		require.NoError(t, err)
		assert.Equal(t, []string{"sent in parts of one transaction", "next"}, texts(got))
	})

	t.Run("a part with another request ID starts another transaction", func(t *testing.T) {
		stream := append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranChatSend, 8, n, body[15:])...)
		got, err := scanAll(t, new(TransactionAssembler), stream)
		require.NoError(t, err)
		assert.Empty(t, got)
	})

	t.Run("a whole transaction between two parts", func(t *testing.T) {
		between := testChatBody(t, "between")
		stream := append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranChatSend, 8, len(between), between)...)
		stream = append(stream, testPart(TranChatSend, 7, n, body[15:])...)
		got, err := scanAll(t, new(TransactionAssembler), stream)
		require.NoError(t, err)
		assert.Equal(t, []string{"between", "sent in parts of one transaction"}, texts(got))
	})

	t.Run("the last part's header is the transaction's", func(t *testing.T) {
		stream := append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranGetMsgs, 7, n, body[15:])...)
		got, err := scanAll(t, new(TransactionAssembler), stream)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, TranGetMsgs, got[0].Type)
	})

	t.Run("the last part's total size decides", func(t *testing.T) {
		// A larger total leaves the transaction unfinished.
		stream := append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranChatSend, 7, n+4, body[15:])...)
		got, err := scanAll(t, new(TransactionAssembler), stream)
		require.NoError(t, err)
		assert.Empty(t, got)

		// A smaller one, here the part's own size, completes it.
		stream = append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranChatSend, 7, n-15, body[15:])...)
		got, err = scanAll(t, new(TransactionAssembler), stream)
		require.NoError(t, err)
		assert.Equal(t, []string{"sent in parts of one transaction"}, texts(got))
	})

	t.Run("bytes beyond the total stay behind the fields", func(t *testing.T) {
		last := append(append([]byte{}, body[15:]...), 0, 0, 0, 0)
		stream := append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranChatSend, 7, n, last)...)
		got, err := scanAll(t, new(TransactionAssembler), stream)
		require.NoError(t, err)
		assert.Equal(t, []string{"sent in parts of one transaction"}, texts(got))

		// So does a data size above the total in a transaction of one part.
		got, err = scanAll(t, new(TransactionAssembler), testPart(TranChatSend, 7, n-4, body))
		require.NoError(t, err)
		assert.Equal(t, []string{"sent in parts of one transaction"}, texts(got))
	})

	t.Run("a part without data is refused", func(t *testing.T) {
		for name, stream := range map[string][]byte{
			"the first":  append(testPart(TranChatSend, 7, n, nil), testPart(TranChatSend, 7, n, body)...),
			"the second": append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranChatSend, 7, n, nil)...),
		} {
			_, err := scanAll(t, new(TransactionAssembler), stream)
			var framing *TransactionFramingError
			require.ErrorAs(t, err, &framing, name)
			assert.Equal(t, "empty_transaction_part", framing.Reason, name)
		}
	})

	t.Run("a total size below a field count is refused", func(t *testing.T) {
		for _, total := range []int{0, 1} {
			stream := append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranChatSend, 7, total, body[15:])...)
			_, err := scanAll(t, new(TransactionAssembler), stream)
			var framing *TransactionFramingError
			require.ErrorAs(t, err, &framing)
			assert.Equal(t, "invalid_transaction_size", framing.Reason)
		}
	})

	t.Run("a part cut short by the end of the stream", func(t *testing.T) {
		stream := append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranChatSend, 7, n, body[15:])...)
		for _, cut := range []int{10, 25, 45, len(stream) - 1} {
			_, err := scanAll(t, new(TransactionAssembler), stream[:cut])
			assert.ErrorIs(t, err, io.ErrUnexpectedEOF, "cut at %d", cut)
		}
		// An unfinished transaction is no error when the stream ends between parts.
		_, err := scanAll(t, new(TransactionAssembler), stream[:35])
		assert.NoError(t, err)
	})

	t.Run("holds no more than MaxSize", func(t *testing.T) {
		tooLarge := func(err error) {
			t.Helper()
			var framing *TransactionFramingError
			require.ErrorAs(t, err, &framing)
			assert.Equal(t, "transaction_too_large", framing.Reason)
		}
		// A total above the limit is refused at its header, before any data.
		header := testPart(TranChatSend, 7, 101, nil)
		binary.BigEndian.PutUint32(header[16:20], 101)
		_, _, err := (&TransactionAssembler{MaxSize: 100}).Split(header, false)
		tooLarge(err)

		// Unfinished transactions count together.
		a := &TransactionAssembler{MaxSize: 100}
		big := make([]byte, 60)
		_, err = scanAll(t, a, append(testPart(TranChatSend, 1, 100, big), testPart(TranChatSend, 2, 100, big)...))
		tooLarge(err)

		// What a finished transaction held is free again.
		a = &TransactionAssembler{MaxSize: n}
		var stream []byte
		for id := uint32(1); id <= 3; id++ {
			stream = append(stream, testPart(TranChatSend, id, n, body[:15])...)
			stream = append(stream, testPart(TranChatSend, id, n, body[15:])...)
		}
		got, err := scanAll(t, a, stream)
		require.NoError(t, err)
		assert.Len(t, got, 3)
	})

	t.Run("holds no more than 16 unfinished transactions", func(t *testing.T) {
		var stream []byte
		for id := uint32(1); id <= maxUnfinishedTransactions; id++ {
			stream = append(stream, testPart(TranChatSend, id, n, body[:15])...)
		}
		a := new(TransactionAssembler)
		_, err := scanAll(t, a, stream)
		require.NoError(t, err)

		// A further part of one that is held is taken; the first part of another is not.
		got, err := scanAll(t, a, testPart(TranChatSend, 3, n, body[15:]))
		require.NoError(t, err)
		assert.Len(t, got, 1)
		_, err = scanAll(t, a, append(testPart(TranChatSend, 90, n, body[:15]), testPart(TranChatSend, 91, n, body[:15])...))
		var framing *TransactionFramingError
		require.ErrorAs(t, err, &framing)
		assert.Equal(t, "too_many_unfinished_transactions", framing.Reason)
	})
}

func TestTransactionAssembler_Read(t *testing.T) {
	body := testChatBody(t, "sent in parts of one transaction")
	n := len(body)
	between := testChatBody(t, "between")

	stream := append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranChatSend, 8, len(between), between)...)
	stream = append(stream, testPart(TranChatSend, 7, n, body[15:])...)
	r := bytes.NewReader(stream)

	var a TransactionAssembler
	first, err := a.Read(r)
	require.NoError(t, err)
	assert.Equal(t, "between", string(first.Field(FieldData).Data))
	second, err := a.Read(r)
	require.NoError(t, err)
	assert.Equal(t, uint32(7), second.ID)
	assert.Equal(t, "sent in parts of one transaction", string(second.Field(FieldData).Data))
	_, err = a.Read(r)
	assert.ErrorIs(t, err, io.EOF)

	t.Run("ReadTransaction joins parts", func(t *testing.T) {
		stream := append(testPart(TranChatSend, 7, n, body[:15]), testPart(TranChatSend, 7, n, body[15:])...)
		got, err := ReadTransaction(bytes.NewReader(stream))
		require.NoError(t, err)
		assert.Equal(t, "sent in parts of one transaction", string(got.Field(FieldData).Data))
	})

	t.Run("the stream ends after the first part", func(t *testing.T) {
		_, err := ReadTransaction(bytes.NewReader(testPart(TranChatSend, 7, n, body[:15])))
		assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
		assert.NotErrorIs(t, err, io.EOF)
	})
}

// Keep the body fixed and measure framing and reassembly without decoding fields.
func BenchmarkTransactionAssembler(b *testing.B) {
	data, err := benchmarkTransaction(1000).MarshalBinary()
	require.NoError(b, err)
	body := data[tranHeaderLen:]
	for _, parts := range []int{2, 16, 64} {
		b.Run(fmt.Sprintf("%d_parts", parts), func(b *testing.B) {
			var stream []byte
			for i := range parts {
				chunk := body[i*len(body)/parts : (i+1)*len(body)/parts]
				stream = append(stream, testPart(TranGetFileNameList, 1, len(body), chunk)...)
			}
			var a TransactionAssembler
			b.SetBytes(int64(len(stream)))
			b.ReportAllocs()
			for b.Loop() {
				n, token, err := a.Split(stream, false)
				if err != nil || n != len(stream) || len(token) != len(data) {
					b.Fatalf("assembled %d bytes from %d: %v", len(token), n, err)
				}
			}
		})
	}
}
