# go-hotline

A Go implementation of the [Hotline](https://en.wikipedia.org/wiki/Hotline_Communications) wire
protocol, extracted from the [Mobius](https://github.com/jhalter/mobius) server.

```
go get github.com/jhalter/go-hotline
```

```go
import "github.com/jhalter/go-hotline" // package hotline
```

## Packages

| Package | Contents |
|---|---|
| `hotline` | Transactions and fields, the session handshake, file transfer framing (flattened file objects, file headers, resume data), threaded news structures, tracker listings and registration, and a client. |
| `hotline/hotlinetest` | Reference implementations of the server side of folder transfers, for testing clients without a full server, in the spirit of `net/http/httptest`. |

The `hotline` package depends only on the standard library and `golang.org/x/text`. It contains
no server policy: accounts, permissions, file storage and the session engine belong to the server
built on it. [Mobius](https://github.com/jhalter/mobius) is one such server, and
[mobius-hotline-client](https://github.com/jhalter/mobius-hotline-client) is a client.

## Example

```go
c := hotline.NewClient("guest", slog.Default())
c.HandleFunc(hotline.TranChatMsg, func(ctx context.Context, c *hotline.Client, t *hotline.Transaction) ([]hotline.Transaction, error) {
	fmt.Println(string(t.GetField(hotline.FieldData).Data))
	return nil, nil
})
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
if err := c.Connect(ctx, "localhost:5500", hotline.GuestAccount, ""); err != nil {
	log.Fatal(err)
}
log.Fatal(c.HandleTransactions(context.Background()))
```

`Client`'s exported fields are configuration: `Username`, `IconID`, `Logger` (a `*slog.Logger`),
`DialContext` (for TLS or a proxy) and `KeepAlive`. Wire types implement
`encoding.BinaryMarshaler` and `encoding.BinaryUnmarshaler`.

## Protocol reference

[docs/PROTOCOL.md](docs/PROTOCOL.md) documents the protocol as implemented here.

## Status

The API is not yet stable. Expect breaking changes before v1.0.0.

## Development

```
make test   # go test ./... -race -shuffle=on
make fuzz   # run each fuzz target for FUZZTIME (default 30s)
```
