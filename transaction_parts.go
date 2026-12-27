package hotline

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// maxUnfinishedTransactions is how many transactions a TransactionAssembler holds the first
// parts of at once. Hotline Server 1.9.1 has no limit and keeps them for as long as the
// connection lasts.
const maxUnfinishedTransactions = 16

// A TransactionAssembler puts transactions together from the parts they are sent in. A
// transaction's header has two sizes: the total size of its body and the data size, the bytes
// of the body that follow this header. Where the data size is the smaller, the rest of the body
// comes in further parts, each behind a header of its own with the same request ID.
//
// It follows Hotline Server 1.9.1:
//   - Parts belong together by request ID alone. The last part's header is the transaction's:
//     its type, flags, error code and total size replace those of the parts before.
//   - A transaction is complete once its parts hold at least the total size. Bytes beyond the
//     total stay in the body, after the fields.
//   - Other transactions may come between the parts of one, under request IDs of their own.
//   - A part without data is an error, as is a total size too small to hold a field count.
//
// Unlike that server it bounds what it holds: MaxSize bytes of body, over all unfinished
// transactions, and 16 unfinished transactions.
//
// The zero value is ready to use. An assembler serves one stream and is not safe for
// concurrent use.
type TransactionAssembler struct {
	// MaxSize is the largest transaction body accepted, and the most bytes held of unfinished
	// transactions. Zero means MaxTransactionSize.
	MaxSize int

	unfinished map[uint32][]byte // the body so far, by request ID
	held       int               // bytes in unfinished
}

func (a *TransactionAssembler) maxSize() int64 {
	if a.MaxSize > 0 {
		return int64(a.MaxSize)
	}
	return MaxTransactionSize
}

// checkHeader returns the data size of the part that header begins, or an error for a part
// that cannot be taken. It needs the whole 20 byte header.
func (a *TransactionAssembler) checkHeader(header []byte, buffered int) (dataSize int, err error) {
	total := int64(binary.BigEndian.Uint32(header[12:16]))
	data := int64(binary.BigEndian.Uint32(header[16:20]))
	switch {
	case total < 2:
		return 0, &TransactionFramingError{"invalid_transaction_size", buffered, tranHeaderLen + total}
	case total > a.maxSize():
		return 0, &TransactionFramingError{"transaction_too_large", buffered, tranHeaderLen + total}
	case data == 0:
		return 0, &TransactionFramingError{"empty_transaction_part", buffered, tranHeaderLen + total}
	case int64(a.held)+data > a.maxSize():
		return 0, &TransactionFramingError{"transaction_too_large", buffered, tranHeaderLen + int64(a.held) + data}
	}
	return int(data), nil
}

// add takes one part, its header and the data size bytes behind it, and returns the whole
// transaction if the part completes one, encoded as a transaction sent in one part. It returns
// nil if more parts are to come. It keeps no reference to part.
func (a *TransactionAssembler) add(part []byte) ([]byte, error) {
	header, data := part[:tranHeaderLen], part[tranHeaderLen:]
	id := binary.BigEndian.Uint32(header[4:8])
	total := int(binary.BigEndian.Uint32(header[12:16]))

	body, ok := a.unfinished[id]
	if len(body)+len(data) < total {
		if !ok && len(a.unfinished) >= maxUnfinishedTransactions {
			return nil, &TransactionFramingError{"too_many_unfinished_transactions", len(part), int64(tranHeaderLen + total)}
		}
		if a.unfinished == nil {
			a.unfinished = make(map[uint32][]byte)
		}
		a.unfinished[id] = append(body, data...)
		a.held += len(data)
		return nil, nil
	}
	if ok {
		delete(a.unfinished, id)
		a.held -= len(body)
	}

	whole := make([]byte, 0, tranHeaderLen+len(body)+len(data))
	whole = append(whole, header[:12]...)
	whole = binary.BigEndian.AppendUint32(whole, uint32(len(body)+len(data)))
	whole = binary.BigEndian.AppendUint32(whole, uint32(len(body)+len(data)))
	whole = append(whole, body...)
	return append(whole, data...), nil
}

// Split is a bufio.SplitFunc that splits a stream into whole transactions, for
// Transaction.UnmarshalBinary. It returns a *TransactionFramingError for a part it cannot take
// or one cut short by the end of the stream. The scanner's buffer has to hold one part; a token
// is valid until the next call, like any of a Scanner's.
//
// It takes every part that data holds until one completes a transaction: a Scanner that is given
// no token reads from the stream before it calls again, and would leave a transaction whose last
// part it already holds waiting for the next bytes.
func (a *TransactionAssembler) Split(data []byte, atEOF bool) (advance int, token []byte, err error) {
	for {
		n, token, err := a.splitPart(data[advance:], atEOF)
		if err != nil {
			return 0, nil, err
		}
		advance += n
		if n == 0 || token != nil {
			return advance, token, nil
		}
	}
}

// splitPart takes the part at the start of data. It returns its length, or 0 if it is not all
// there yet, and the transaction if the part completes one.
func (a *TransactionAssembler) splitPart(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if len(data) < tranHeaderLen {
		if atEOF && len(data) != 0 {
			return 0, nil, &TransactionFramingError{"truncated_transaction", len(data), tranHeaderLen + 2}
		}
		return 0, nil, nil
	}
	dataSize, err := a.checkHeader(data, len(data))
	if err != nil {
		return 0, nil, err
	}
	partLen := tranHeaderLen + dataSize
	if partLen > len(data) {
		if atEOF {
			return 0, nil, &TransactionFramingError{"truncated_transaction", len(data), int64(partLen)}
		}
		return 0, nil, nil
	}
	token, err = a.add(data[:partLen])
	if err != nil {
		return 0, nil, err
	}
	return partLen, token, nil
}

// Read reads parts from r until one completes a transaction, and decodes it. It returns io.EOF
// only if r ends before a part starts and Read has taken no part in this call.
func (a *TransactionAssembler) Read(r io.Reader) (*Transaction, error) {
	header := make([]byte, tranHeaderLen)
	for parts := 0; ; parts++ {
		if _, err := io.ReadFull(r, header); err != nil {
			if parts > 0 && errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		dataSize, err := a.checkHeader(header, tranHeaderLen)
		if err != nil {
			var framing *TransactionFramingError
			if errors.As(err, &framing) && framing.Reason == "transaction_too_large" {
				return nil, fmt.Errorf("transaction body exceeds the %d byte limit: %w", a.maxSize(), err)
			}
			return nil, err
		}
		part := make([]byte, tranHeaderLen+dataSize)
		copy(part, header)
		if _, err := io.ReadFull(r, part[tranHeaderLen:]); err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		whole, err := a.add(part)
		if err != nil {
			return nil, err
		}
		if whole == nil {
			continue
		}
		var t Transaction
		if err := t.UnmarshalBinary(whole); err != nil {
			return nil, err
		}
		return &t, nil
	}
}
