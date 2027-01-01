package hotline_test

import (
	"context"
	"fmt"
	"log"
	"net"
	"time"

	"github.com/jhalter/hotline"
)

// A minimal server: it accepts any login, replies to every request with an empty reply, and
// echoes chat back to the client that sent it.
func ExampleAcceptHandshake() {
	ln, err := net.Listen("tcp", ":5500")
	if err != nil {
		log.Fatal(err)
	}
	serve := func(conn net.Conn) {
		defer func() { _ = conn.Close() }()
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
	for {
		conn, err := ln.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go serve(conn)
	}
}

// Log in to a server as a guest, print public chat as it arrives, and say hello.
func ExampleDial() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := hotline.Dial(ctx, "localhost:5500", hotline.Config{Login: hotline.GuestAccount, Username: "guest", IconID: 1})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	c.HandleFunc(hotline.TranChatMsg, func(_ context.Context, _ *hotline.Client, t *hotline.Transaction) ([]hotline.Transaction, error) {
		fmt.Print(string(t.Field(hotline.FieldData).Data))
		return nil, nil
	})
	if err := c.Send(ctx, hotline.NewTransaction(hotline.TranChatSend, hotline.NewField(hotline.FieldData, []byte("hello")))); err != nil {
		log.Fatal(err)
	}

	// Serve returns when the connection closes.
	log.Print(c.Serve(context.Background()))
}

// Do sends a request and waits for its reply.
func ExampleClient_Do() {
	ctx := context.Background()
	c, err := hotline.Dial(ctx, "localhost:5500", hotline.Config{Login: hotline.GuestAccount, Username: "guest", IconID: 1})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	go func() { _ = c.Serve(ctx) }()

	reply, err := c.Do(ctx, hotline.NewTransaction(hotline.TranGetMsgs))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(reply.Field(hotline.FieldData).Data))
}

// Transactions encode to, and decode from, their wire form.
func ExampleTransaction_MarshalBinary() {
	t := hotline.Transaction{
		Type:   hotline.TranChatSend,
		ID:     1,
		Fields: []hotline.Field{hotline.NewField(hotline.FieldData, []byte("hi"))},
	}
	b, err := t.MarshalBinary()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("% x\n", b)

	var decoded hotline.Transaction
	if err := decoded.UnmarshalBinary(b); err != nil {
		log.Fatal(err)
	}
	fmt.Println(decoded.Type, string(decoded.Field(hotline.FieldData).Data))
	// Output:
	// 00 00 00 69 00 00 00 01 00 00 00 00 00 00 00 08 00 00 00 08 00 01 00 65 00 02 68 69
	// Send chat hi
}

// Handlers are registered under the type of the request, and also receive the replies to
// requests sent with Send.
func ExampleClient_HandleFunc() {
	var c *hotline.Client // from Dial
	c.HandleFunc(hotline.TranGetUserNameList, func(_ context.Context, _ *hotline.Client, t *hotline.Transaction) ([]hotline.Transaction, error) {
		for _, f := range t.Fields {
			if f.Type != hotline.FieldUsernameWithInfo {
				continue
			}
			var u hotline.User
			if err := u.UnmarshalBinary(f.Data); err != nil {
				return nil, err
			}
			fmt.Println(u.Name)
		}
		return nil, nil
	})
}

// A handler that follows up with a request calls Do from a new goroutine: Serve reads nothing,
// the reply included, until the handler returns.
func ExampleClientHandler_followUp() {
	var c *hotline.Client // from Dial, with Serve running
	c.HandleFunc(hotline.TranNotifyChangeUser, func(ctx context.Context, c *hotline.Client, t *hotline.Transaction) ([]hotline.Transaction, error) {
		id := t.Field(hotline.FieldUserID).Data
		go func() {
			info, err := c.Do(ctx, hotline.NewTransaction(hotline.TranGetClientInfoText, hotline.NewField(hotline.FieldUserID, id)))
			if err != nil {
				log.Print(err)
				return
			}
			fmt.Println(string(info.Field(hotline.FieldData).Data))
		}()
		return nil, nil
	})
}
