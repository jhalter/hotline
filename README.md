# hotline

A Go implementation of the [Hotline](https://en.wikipedia.org/wiki/Hotline_Communications) wire
protocol, extracted from the [Mobius](https://github.com/jhalter/mobius) server.

```
go get github.com/jhalter/hotline
```

```go
import "github.com/jhalter/hotline"
```

## Packages

| Package | Contents |
|---|---|
| `hotline` | Transactions and fields, the session handshake, file transfer framing (transfer headers, flattened file objects, folder item headers, resume data), threaded news structures, tracker listings and registration, and a client. |
| `hotlinetest` | Reference implementations of the server side of login and folder transfers, for testing clients without a full server, in the spirit of `net/http/httptest`. |

The `hotline` package depends only on the standard library. It contains no server policy:
accounts, permissions, file storage, the checks a server applies to client-supplied file paths, and
the session engine belong to the server built on it.

## Large transfers

To offer the [Large File extension](https://github.com/fogWraith/Hotline/blob/8c46c7ae48b802a79366255b19fecd63dcfe6ea5/Docs/Protocol/Capabilities-Large-File.md),
set `Config.Capabilities` to `hotline.CapabilityLargeFiles`. Check
`client.Capabilities().Has(hotline.CapabilityLargeFiles)` after login. Only then use the
64-bit companion fields, `LargeDownloadHeader`, `LargeUploadHeader` and `ForkHeader.LargeSize`.
Use `ReceiveLargeFile` to receive a negotiated flattened object and `UploadDigest`
to check a partial data fork before resuming.
`TransferHeader`, `FlattenedFileObject.TransferSize` and `ReceiveFile` retain their
classic 32-bit semantics. The zero configuration sends the classic login.

## File search

To offer the [File Search draft](https://github.com/fogWraith/Hotline/pull/11), add `hotline.CapabilityFileSearch` to
`Config.Capabilities` before login. Combine it with `hotline.CapabilityLargeFiles` to include files
of 4 GiB or more. Once `Serve` is running and any server agreement is complete, check the
negotiated capabilities before searching.

```go
func searchDocs(ctx context.Context, c *hotline.Client) error {
	if !c.Capabilities().Has(hotline.CapabilityFileSearch) {
		return errors.New("server did not confirm file search")
	}
	results, err := c.SearchFiles(ctx, hotline.FileSearch{
		Query: []byte("readme"),
		Path:  hotline.FilePath{"Docs"},
	})
	if err != nil {
		return err
	}
	for _, hit := range results.Hits {
		fmt.Printf("%q %q (%d)\n", hit.Parent, hit.Item.Name, hit.Size())
	}
	if results.Incomplete {
		fmt.Println("Partial results. Try a narrower search.")
	}
	return nil
}
```

Omit `Path` to search from the account's root. Encode the query like a name in a folder
listing. Keep the parent components and name as separate values for later file requests.
`Size()` returns bytes for a file or the visible child count for a folder. On failure, use
`errors.As` to obtain a `*hotline.FileSearchError`. Its `Reason` comes from field 1073.
Only `hotline.SearchBusy` suggests retrying later. The wrapped `*hotline.ReplyError`
preserves the header code and the server's display text. The
[wire examples](testdata/file-search.json) include large files and a busy server reply.

## Examples

### Server

The package has the protocol, not a server: this one accepts any login, replies to every request
with an empty reply, and echoes chat back to the client that sent it.

```go
func main() {
	ln, err := net.Listen("tcp", ":5500")
	if err != nil {
		log.Fatal(err)
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go serve(conn)
	}
}

func serve(conn net.Conn) {
	defer conn.Close()
	if err := hotline.AcceptHandshake(conn); err != nil {
		return
	}
	for {
		t, err := hotline.ReadTransaction(conn)
		if err != nil {
			return
		}
		out := hotline.Transaction{IsReply: true, ID: t.ID}
		if t.Type == hotline.TranChatSend {
			out = hotline.NewTransaction(hotline.TranChatMsg, hotline.NewField(hotline.FieldData, t.Field(hotline.FieldData).Data))
		}
		b, err := out.MarshalBinary()
		if err != nil {
			return
		}
		if _, err := conn.Write(b); err != nil {
			return
		}
	}
}
```

### Client

This client logs in as a guest, says hello and prints the chat it receives. Against the server
above, it prints `hello`.

```go
func main() {
	ctx := context.Background()
	c, err := hotline.Dial(ctx, "localhost:5500", hotline.Config{Login: hotline.GuestAccount, Username: "guest", IconID: 1})
	if err != nil {
		log.Fatal(err) // a refused login is a *hotline.ReplyError
	}
	defer c.Close()

	c.HandleFunc(hotline.TranChatMsg, func(_ context.Context, _ *hotline.Client, t *hotline.Transaction) ([]hotline.Transaction, error) {
		fmt.Println(string(t.Field(hotline.FieldData).Data))
		return nil, nil
	})
	if err := c.Send(ctx, hotline.NewTransaction(hotline.TranChatSend, hotline.NewField(hotline.FieldData, []byte("hello")))); err != nil {
		log.Fatal(err)
	}
	log.Fatal(c.Serve(ctx)) // Serve returns when the connection closes
}
```

A `Client` represents one logged-in connection. `Dial` connects and logs in.
Use `NewClient` to log in over an existing connection, such as TLS. The example
supplies a username and a nonzero icon ID so Hotline Server 1.9.1 admits the
user immediately after a successful login.

Run `Serve` to read incoming transactions. `Do` waits for a matching reply,
so call it from a separate goroutine. Register handlers with `HandleFunc`
to receive server events and replies to requests sent with `Send`.
Login uses request ID 1. Subsequent requests get increasing IDs.
The client sends no keepalives of its own.

`hotlinetest.ServeLogin` plays a server's side of the login, for testing clients over a
`net.Pipe`.

## Used by

For fuller examples than the ones above, see the two programs built on this package:

- [Mobius](https://github.com/jhalter/mobius), a Hotline server. It builds its session engine,
  accounts, file storage and file transfers on the package's handshake, transactions, access
  bitmaps, flattened file objects, threaded news and tracker registration.
- [mobius-hotline-client](https://github.com/jhalter/mobius-hotline-client), a terminal Hotline
  client. It uses `Client` for its server sessions, and the package's file lists, folder transfer
  framing, threaded news and tracker listings.

## Protocol reference

[docs/PROTOCOL.md](docs/PROTOCOL.md) documents the protocol as implemented here.

## Status

The API is not yet stable. Expect breaking changes before v1.0.0.

## License

The library is under the [MIT license](LICENSE.txt). [docs/PROTOCOL.md](docs/PROTOCOL.md) is not: it
is based on Hotsprings Inc.'s protocol documentation, and is under the
[GPL](docs/LICENSE).

## Development

```
make test   # go test ./... -race -shuffle=on
make fuzz   # run each fuzz target for FUZZTIME (default 30s)
```
