// Package hotline implements the Hotline wire protocol and provides a client.
// It depends only on the standard library. Servers supply their own account
// storage, access checks, session management and filesystem policy.
//
// # Client sessions
//
// [Dial] connects and logs in. Use [NewClient] to log in over an existing
// connection. Check [Client.LoginReply] for the server version and
// [Client.Capabilities] for negotiated extensions.
//
// Register handlers with [Client.HandleFunc], then run [Client.Serve] to
// read incoming transactions. [Client.Send] writes a transaction and returns
// without waiting for a reply. [Client.Do] waits for the matching reply,
// so run Serve in another goroutine.
//
// # Wire format
//
// A [Transaction] carries a list of [Field] values. Wire types use
// [encoding.BinaryMarshaler] and [encoding.BinaryUnmarshaler] for encoding
// and decoding. Read a transaction from a stream with [ReadTransaction].
// Use one [TransactionAssembler] per connection if parts can be interleaved.
//
// [FlattenedFileObject.ReadFrom] reads file metadata and leaves the data
// fork in the stream. Use [ReceiveFile] or [ReceiveLargeFile] to stream
// the forks to separate writers.
//
// Package [hotlinetest] provides server implementations for testing clients.
//
// [hotlinetest]: https://pkg.go.dev/github.com/jhalter/hotline/hotlinetest
package hotline
