// Package hotline implements the Hotline wire protocol: transactions and fields, the session
// handshake, file transfer framing (flattened file objects, file headers and resume data),
// threaded news structures, tracker listings and registration, and a Hotline client.
//
// It has no dependencies outside the standard library and golang.org/x/text, and contains no
// server policy: account storage, permissions, file storage and the session engine belong to
// the server built on it, such as Mobius (github.com/jhalter/mobius).
//
// Wire types implement encoding.BinaryMarshaler and encoding.BinaryUnmarshaler. To decode from
// a stream, use ReadTransaction for transactions and FlattenedFileObject.ReadFrom for file
// transfers.
//
// Package hotlinetest provides reference server implementations for testing clients.
package hotline
