package hotline

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
)

// TranType identifies the operation a transaction requests.
type TranType uint16

// Transaction types from the Hotline 1.9 protocol.
const (
	TranError                TranType = 0
	TranGetMsgs              TranType = 101
	TranNewMsg               TranType = 102
	TranOldPostNews          TranType = 103
	TranServerMsg            TranType = 104
	TranChatSend             TranType = 105
	TranChatMsg              TranType = 106
	TranLogin                TranType = 107
	TranSendInstantMsg       TranType = 108
	TranShowAgreement        TranType = 109
	TranDisconnectUser       TranType = 110
	TranDisconnectMsg        TranType = 111
	TranInviteNewChat        TranType = 112
	TranInviteToChat         TranType = 113
	TranRejectChatInvite     TranType = 114
	TranJoinChat             TranType = 115
	TranLeaveChat            TranType = 116
	TranNotifyChatChangeUser TranType = 117
	TranNotifyChatDeleteUser TranType = 118
	TranNotifyChatSubject    TranType = 119
	TranSetChatSubject       TranType = 120
	TranAgreed               TranType = 121
	TranServerBanner         TranType = 122
	TranGetFileNameList      TranType = 200
	TranDownloadFile         TranType = 202
	TranUploadFile           TranType = 203
	TranNewFolder            TranType = 205
	TranDeleteFile           TranType = 204
	TranGetFileInfo          TranType = 206
	TranSetFileInfo          TranType = 207
	TranMoveFile             TranType = 208
	TranMakeFileAlias        TranType = 209
	TranDownloadFldr         TranType = 210
	TranDownloadInfo         TranType = 211
	TranDownloadBanner       TranType = 212
	TranUploadFldr           TranType = 213
	TranCancelDownload       TranType = 214 // Undocumented: cancels the sender's download named by FieldRefNum
	TranGetUserNameList      TranType = 300
	TranNotifyChangeUser     TranType = 301
	TranNotifyDeleteUser     TranType = 302
	TranGetClientInfoText    TranType = 303
	TranSetClientUserInfo    TranType = 304
	TranListUsers            TranType = 348
	TranUpdateUser           TranType = 349
	TranNewUser              TranType = 350
	TranDeleteUser           TranType = 351
	TranGetUser              TranType = 352
	TranSetUser              TranType = 353
	TranUserAccess           TranType = 354
	TranUserBroadcast        TranType = 355
	TranGetNewsCatNameList   TranType = 370
	TranGetNewsArtNameList   TranType = 371
	TranDelNewsItem          TranType = 380
	TranNewNewsFldr          TranType = 381
	TranNewNewsCat           TranType = 382
	TranGetNewsArtData       TranType = 400
	TranPostNewsArt          TranType = 410
	TranDelNewsArt           TranType = 411
	TranKeepAlive            TranType = 500
)

// Transaction is a request, or a reply to one, made up of fields.
type Transaction struct {
	Type      TranType // Requested operation. Servers send replies with type 0.
	ID        uint32   // Chosen by the requester, and repeated in the reply
	IsReply   bool
	ErrorCode uint32 // Set in a reply: 0 means no error
	Fields    []Field
}

var tranTypeNames = map[TranType]string{
	TranSearchFiles:        "Search files",
	TranServerMsg:          "Server Message",
	TranChatMsg:            "Receive chat",
	TranNotifyChangeUser:   "User change",
	TranError:              "Error",
	TranShowAgreement:      "Show agreement",
	TranUserAccess:         "User access",
	TranNotifyDeleteUser:   "User left",
	TranAgreed:             "Accept agreement",
	TranLogin:              "Log In",
	TranChatSend:           "Send chat",
	TranDelNewsArt:         "Delete news article",
	TranDelNewsItem:        "Delete news item",
	TranDeleteFile:         "Delete file",
	TranDeleteUser:         "Delete user",
	TranDisconnectUser:     "Disconnect user",
	TranDownloadFile:       "Download file",
	TranDownloadFldr:       "Download folder",
	TranGetClientInfoText:  "Get client info",
	TranGetFileInfo:        "Get file info",
	TranGetFileNameList:    "Get file list",
	TranGetMsgs:            "Get messages",
	TranGetNewsArtData:     "Get news article",
	TranGetNewsArtNameList: "Get news article list",
	TranGetNewsCatNameList: "Get news categories",
	TranGetUser:            "Get user",
	TranGetUserNameList:    "Get user list",
	TranInviteNewChat:      "Invite to new chat",
	TranInviteToChat:       "Invite to chat",
	TranJoinChat:           "Join chat",
	TranKeepAlive:          "Keepalive",
	TranLeaveChat:          "Leave chat",
	TranListUsers:          "List user accounts",
	TranMoveFile:           "Move file",
	TranNewFolder:          "Create folder",
	TranNewNewsCat:         "Create news category",
	TranNewNewsFldr:        "Create news bundle",
	TranNewUser:            "Create user account",
	TranUpdateUser:         "Update user account",
	TranOldPostNews:        "Post to message board",
	TranPostNewsArt:        "Create news article",
	TranRejectChatInvite:   "Decline chat invite",
	TranSendInstantMsg:     "Send message",
	TranSetChatSubject:     "Set chat subject",
	TranMakeFileAlias:      "Make file alias",
	TranSetClientUserInfo:  "Set client user info",
	TranSetFileInfo:        "Set file info",
	TranSetUser:            "Set user",
	TranUploadFile:         "Upload file",
	TranUploadFldr:         "Upload folder",
	TranUserBroadcast:      "Send broadcast",
	TranDownloadBanner:     "Download banner",
	TranCancelDownload:     "Cancel download",
}

// String returns the human-readable name of the transaction type, or "TranType(n)" if the type
// is unknown.
func (t TranType) String() string {
	if name, ok := tranTypeNames[t]; ok {
		return name
	}
	return fmt.Sprintf("TranType(%d)", uint16(t))
}

// NewTransaction returns a request of type t with the given fields and ID 0. A Client gives a
// request with ID 0 the next of its IDs when it sends it.
func NewTransaction(t TranType, fields ...Field) Transaction {
	return Transaction{Type: t, Fields: fields}
}

// UnmarshalBinary decodes a complete transaction, such as a token from TransactionScanner or the
// result of ReadTransaction. Bytes after the transaction are ignored.
func (t *Transaction) UnmarshalBinary(p []byte) error {
	// Make sure we have the minimum number of bytes for a transaction.
	if len(p) < 22 {
		return errors.New("transaction shorter than its 22 byte minimum")
	}

	// Read the total size field.
	totalSize := binary.BigEndian.Uint32(p[12:16])
	tranLen := int(20 + totalSize)

	// The size fields are untrusted network input; reject sizes that fall outside the buffer
	// rather than letting the field slice below panic.
	if tranLen < 22 || tranLen > len(p) {
		return errors.New("transaction size field does not fit the data")
	}

	fields, err := UnmarshalFields(p[tranHeaderLen:tranLen])
	if err != nil {
		return err
	}

	// p[0] is a reserved flags byte, and p[16:20] repeats the total size.
	// Any value but 0 marks a reply: Hotline Server 1.9.1 takes no transaction for a request
	// whose flag is set, whatever its value.
	t.IsReply = p[1] != 0
	t.Type = TranType(binary.BigEndian.Uint16(p[2:4]))
	t.ID = binary.BigEndian.Uint32(p[4:8])
	t.ErrorCode = binary.BigEndian.Uint32(p[8:12])
	t.Fields = fields

	return nil
}

const tranHeaderLen = 20 // fixed length of transaction fields before the variable length fields

// TransactionFramingError describes a malformed transaction frame. It holds only lengths, never
// the frame's contents, so it is safe to log.
type TransactionFramingError struct {
	// Reason is "truncated_transaction" or "invalid_transaction_size", or from a
	// TransactionAssembler also "empty_transaction_part", "transaction_too_large" or
	// "too_many_unfinished_transactions".
	Reason   string
	Buffered int   // Bytes available when the frame was rejected
	Expected int64 // Bytes the frame needed
}

// Error describes the frame's problem and its lengths.
func (e *TransactionFramingError) Error() string {
	return fmt.Sprintf("%s: buffered %d bytes, expected %d", e.Reason, e.Buffered, e.Expected)
}

// Unwrap returns io.ErrUnexpectedEOF for a frame cut short by the end of the stream, so that
// errors.Is detects it, and nil otherwise.
func (e *TransactionFramingError) Unwrap() error {
	if e.Reason == "truncated_transaction" {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// TransactionScanner is a bufio.SplitFunc that splits a stream into whole transactions, for
// UnmarshalBinary. It returns a *TransactionFramingError for a frame with an invalid size or one
// cut short by the end of the stream. It sets no size limit of its own: the scanner's buffer
// bounds a transaction, or use ReadTransaction, which allows up to MaxTransactionSize.
//
// It frames by the total size alone, so it takes a transaction sent in parts for one followed
// by garbage. Use a TransactionAssembler's Split to read those as Hotline Server 1.9.1 does.
func TransactionScanner(data []byte, atEOF bool) (advance int, token []byte, err error) {
	// The bytes that contain the size of a transaction are from 12:16, so we need at least 16 bytes
	if len(data) < 16 {
		if atEOF && len(data) != 0 {
			return 0, nil, &TransactionFramingError{"truncated_transaction", len(data), 22}
		}
		return 0, nil, nil
	}

	totalSize := binary.BigEndian.Uint32(data[12:16])

	// tranLen represents the length of bytes that are part of the transaction. Compute it in int64
	// so a near-max totalSize can't overflow (uint32 addition would wrap and yield a short length).
	tranLen := int64(tranHeaderLen) + int64(totalSize)
	if tranLen < 22 {
		return 0, nil, &TransactionFramingError{"invalid_transaction_size", len(data), tranLen}
	}
	if tranLen > int64(len(data)) {
		if atEOF {
			return 0, nil, &TransactionFramingError{"truncated_transaction", len(data), tranLen}
		}
		return 0, nil, nil
	}

	return int(tranLen), data[0:tranLen], nil
}

const minFieldLen = 4

// MaxTransactionSize is the largest transaction body ReadTransaction accepts and
// Transaction.MarshalBinary produces. It is far above any real transaction (a list of tens of
// thousands of files is a few MiB) and keeps a hostile size field from forcing a huge allocation.
const MaxTransactionSize = 16 << 20

// ReadTransaction reads the next whole transaction from r and decodes it, putting it together
// if it comes in parts. Unlike a bufio.Scanner using TransactionScanner, it has no buffer limit
// below MaxTransactionSize. It returns io.EOF only if r ends before the transaction starts.
//
// It allocates up to MaxTransactionSize as the transaction arrives: a server reading from
// untrusted clients may want a lower limit of its own. A stream on which other transactions
// come between the parts of one needs a TransactionAssembler of its own, which remembers the
// unfinished ones from one Read to the next.
func ReadTransaction(r io.Reader) (*Transaction, error) {
	return new(TransactionAssembler).Read(r)
}

// MarshalBinary encodes the transaction, computing its size and field count from its fields. It
// returns an error for a transaction this package would refuse to read: one with more than 65,535
// fields, a field over 65,535 bytes, or a body over MaxTransactionSize.
func (t Transaction) MarshalBinary() ([]byte, error) {
	// The size stays within MaxTransactionSize as it is summed, so it cannot overflow an int.
	size := 2 // the field count
	for i, field := range t.Fields {
		if len(field.Data) > MaxTransactionSize-size-minFieldLen {
			return nil, fmt.Errorf("transaction body exceeds the %d byte limit at field %d", MaxTransactionSize, i)
		}
		size += minFieldLen + len(field.Data)
	}

	buf := make([]byte, 0, tranHeaderLen+size)
	var isReply byte
	if t.IsReply {
		isReply = 1
	}
	buf = append(buf, 0, isReply)
	buf = binary.BigEndian.AppendUint16(buf, uint16(t.Type))
	buf = binary.BigEndian.AppendUint32(buf, t.ID)
	buf = binary.BigEndian.AppendUint32(buf, t.ErrorCode)
	buf = binary.BigEndian.AppendUint32(buf, uint32(size)) // total size
	buf = binary.BigEndian.AppendUint32(buf, uint32(size)) // size of this part: transactions are never split
	return appendFields(buf, t.Fields)
}

// Field returns the first field of type id. If the transaction has none, it returns an empty
// field, so the result can be used without a nil check.
func (t *Transaction) Field(id FieldType) *Field {
	// When a field comes more than once, the last one counts, as on Hotline Server 1.9.1.
	for i := range slices.Backward(t.Fields) {
		if t.Fields[i].Type == id {
			f := t.Fields[i]
			return &f
		}
	}

	return &Field{}
}

// ReplyError is an error reply from the server.
type ReplyError struct {
	Code uint32 // The reply's error code, never 0
	Text string // The reply's FieldError, as the server sent it: it may not be UTF-8
}

// Error returns the server's error text, or the error code when the server sent no text.
func (e *ReplyError) Error() string {
	if e.Text == "" {
		return fmt.Sprintf("server error %d", e.Code)
	}
	return "server error: " + e.Text
}

// Err returns the transaction's error as a *ReplyError, or nil if its error code is 0.
func (t *Transaction) Err() error {
	if t.ErrorCode == 0 {
		return nil
	}
	return &ReplyError{Code: t.ErrorCode, Text: string(t.Field(FieldError).Data)}
}
