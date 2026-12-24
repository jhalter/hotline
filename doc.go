// Package hotline implements the Hotline wire protocol: transactions and fields, the session
// handshake, file transfer framing (transfer headers, flattened file objects, folder item headers
// and resume data), threaded news structures, tracker listings and registration, and a Hotline
// client.
//
// It depends only on the standard library, and contains no server policy: account storage,
// permissions, file storage, the checks a server applies to client-supplied file paths, and the
// session engine belong to the server built on it, such as Mobius (github.com/jhalter/mobius).
//
// Wire types implement encoding.BinaryMarshaler and encoding.BinaryUnmarshaler. To decode from
// a stream, use ReadTransaction for transactions and FlattenedFileObject.ReadFrom for file
// transfers.
//
// A Client is one logged-in connection to a server, made by Dial or NewClient. Run its Serve
// method to read from the server: Do sends a request and waits for its reply, and Send sends
// one whose reply, like the server's own transactions, goes to a handler registered with
// HandleFunc.
//
// Package hotlinetest provides reference server implementations for testing clients.
package hotline
