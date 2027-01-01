package hotline_test

import (
	"context"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/jhalter/hotline"
	"github.com/jhalter/hotline/hotlinetest"
	"github.com/stretchr/testify/require"
)

func TestCapabilityLogin(t *testing.T) {
	for _, tc := range []struct {
		offer, reply, want hotline.Capabilities
		width              int
	}{
		{0, hotline.CapabilityFileSearch, 0, 0},
		{1, 0, 0, 2},
		{hotline.CapabilityFileSearch, 0, 0, 4},
		{1<<44 | hotline.CapabilityFileSearch, 1<<44 | 2, 1 << 44, 8},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second*2)
		client, server := net.Pipe()
		login := make(chan *hotline.Transaction, 1)
		go func() {
			defer func() { _ = server.Close() }()
			var fields []hotline.Field
			if tc.reply != 0 {
				fields = append(fields, tc.reply.Field())
			}
			req, _ := hotlinetest.ServeLogin(server, fields...)
			login <- req
		}()
		c, err := hotline.NewClient(ctx, client, hotline.Config{Capabilities: tc.offer})
		cancel()
		require.NoError(t, err)
		require.Equal(t, tc.want, c.Capabilities())
		l := <-login
		require.Len(t, l.Field(hotline.FieldCapabilities).Data, tc.width)
		require.Equal(t, tc.offer, hotline.LoginCapabilities(l))
		require.NoError(t, c.Close())
	}
	for _, b := range [][]byte{{4}, {0, 0, 4}, {255, 0, 0, 0, 0, 0, 0, 0, 4}} {
		l := hotline.NewTransaction(hotline.TranLogin, hotline.NewField(hotline.FieldCapabilities, b))
		require.Equal(t, hotline.Capabilities(4), hotline.LoginCapabilities(&l))
		l.Fields = append(l.Fields, hotline.CapabilityLargeFiles.Field())
		require.Equal(t, hotline.CapabilityLargeFiles, hotline.LoginCapabilities(&l))
	}
}

func TestSearchVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/file-search.json")
	require.NoError(t, err)
	vectors := map[string]string{}
	require.NoError(t, json.Unmarshal(raw, &vectors))
	check := func(key string, v encoding.BinaryMarshaler) []byte {
		b, err := v.MarshalBinary()
		require.NoError(t, err)
		require.Equal(t, vectors[key], hex.EncodeToString(b))
		return b
	}
	check("capability", hotline.CapabilityFileSearch.Field())
	search := hotline.FileSearch{Query: []byte("readme")}
	req, err := search.Transaction()
	require.NoError(t, err)
	req.ID = 42
	var parsed hotline.Transaction
	require.NoError(t, parsed.UnmarshalBinary(check("request", req)))
	got, err := hotline.ParseFileSearch(&parsed)
	require.NoError(t, err)
	require.Equal(t, search, got)
	h := hotline.FileSearchHit{Parent: hotline.FilePath{"Docs"}, Item: hotline.FileNameWithInfo{Type: "TEXT", Creator: "ttxt", Name: []byte("ReadMe.txt"), Size: 123}}
	f, err := h.Field()
	require.NoError(t, err)
	require.Equal(t, hotline.FieldFileSearchResult, f.Type)
	for _, k := range []string{"empty", "partial", "reply"} {
		r := hotline.Transaction{ID: 42, IsReply: true, Fields: []hotline.Field{hotline.SearchStatus(k == "partial")}}
		if k == "reply" {
			r.Fields = append(r.Fields, f)
		}
		require.NoError(t, parsed.UnmarshalBinary(check(k, r)))
		hits, err := hotline.ParseFileSearchResults(&parsed)
		require.NoError(t, err)
		require.Equal(t, k == "partial", hits.Incomplete)
		if k == "reply" {
			require.Equal(t, []hotline.FileSearchHit{h}, hits.Hits)
		} else {
			require.Empty(t, hits.Hits)
		}
	}

	size := uint64(1) << 32
	h.Size64 = &size
	f, err = h.Field()
	require.NoError(t, err)
	r := hotline.Transaction{ID: 42, IsReply: true, Fields: []hotline.Field{hotline.SearchStatus(false), f}}
	require.NoError(t, parsed.UnmarshalBinary(check("large", r)))
	hits, err := hotline.ParseFileSearchResultsWithCapabilities(&parsed, hotline.CapabilityLargeFiles)
	require.NoError(t, err)
	require.Len(t, hits.Hits, 1)
	require.Equal(t, size, hits.Hits[0].Size())
	require.Equal(t, ^uint32(0), hits.Hits[0].Item.Size)
	_, err = hotline.ParseFileSearchResults(&parsed)
	require.Error(t, err)
	r.ErrorCode = 1
	r.Fields = []hotline.Field{hotline.NewField(hotline.FieldError, []byte("Busy")), hotline.SearchErrorField(hotline.SearchBusy)}
	require.NoError(t, parsed.UnmarshalBinary(check("busy", r)))
	_, err = hotline.ParseFileSearchResults(&parsed)
	var failure *hotline.FileSearchError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, hotline.SearchBusy, failure.Reason)
	var header *hotline.ReplyError
	require.ErrorAs(t, err, &header)
	require.Equal(t, uint32(1), header.Code)
	require.Equal(t, "Busy", header.Text)
}

func TestFileSearchFailures(t *testing.T) {
	message := hotline.NewField(hotline.FieldError, []byte("Busy"))
	reply := hotline.Transaction{ErrorCode: 4, Fields: []hotline.Field{message}}
	for _, reason := range []uint16{0, 1, 2, 3, 4, 5, 99} {
		// The same header and text must never imply Busy.
		if reason != 0 {
			reply.Fields = []hotline.Field{message, hotline.SearchErrorField(reason)}
		}
		_, err := hotline.ParseFileSearchResults(&reply)
		var failure *hotline.FileSearchError
		require.ErrorAs(t, err, &failure)
		if reason == 0 || reason == 99 {
			require.Equal(t, hotline.SearchFailed, failure.Reason)
		} else {
			require.Equal(t, reason, failure.Reason)
		}
	}
	code := hotline.SearchErrorField(hotline.SearchBusy)
	for _, fields := range [][]hotline.Field{
		{code}, {message, message}, {message, code, code}, {message, hotline.SearchStatus(false)},
		{message, hotline.NewField(hotline.FieldFileSearchError, []byte{0, 0, 0, 4})},
	} {
		reply.Fields = fields
		_, err := hotline.ParseFileSearchResults(&reply)
		require.Error(t, err)
		var failure *hotline.FileSearchError
		require.False(t, errors.As(err, &failure))
	}
}

func TestMalformedSearch(t *testing.T) {
	for _, query := range [][]byte{nil, []byte("  "), []byte("a\x00"), make([]byte, 256)} {
		_, err := (hotline.FileSearch{Query: query}).Transaction()
		require.Error(t, err)
	}
	_, err := (hotline.FileSearch{Query: []byte("abc"), Path: hotline.FilePath{""}}).Transaction()
	require.Error(t, err)
	_, err = (hotline.FileSearchHit{Item: hotline.FileNameWithInfo{Name: []byte("x\x00y")}}).Field()
	require.Error(t, err)
	q := hotline.NewField(hotline.FieldFileName, []byte("foo"))
	for _, fs := range [][]hotline.Field{{q, q}, {q, hotline.NewField(hotline.FieldFilePath, []byte{0, 1})}, {q, hotline.NewField(hotline.FieldFilePath, []byte{0, 0, 1})}} {
		_, err := hotline.ParseFileSearch(&hotline.Transaction{Fields: fs})
		require.Error(t, err)
	}
	flag := hotline.SearchStatus(false)
	for _, fs := range [][]hotline.Field{nil, {flag, flag}, {flag, hotline.NewField(hotline.FieldFileSearchResult, []byte{0, 0})}, {flag, hotline.NewField(hotline.FieldFileSearchResult, []byte{0, 1})}} {
		_, err := hotline.ParseFileSearchResults(&hotline.Transaction{Fields: fs})
		require.Error(t, err)
	}
}

func TestSearchResultBoundaries(t *testing.T) {
	// Two small fields with distinct parents and identical names. Only the second
	// one needs more than 32 bits, but both must have exact sizes in large mode.
	first := hotline.FileSearchHit{Item: hotline.FileNameWithInfo{Type: "TEXT", Creator: "ttxt", Name: []byte("Same.txt")}}
	zero, wide := uint64(0), uint64(1)<<32+11
	first.Size64 = &zero
	second := first
	second.Parent = hotline.FilePath{"Archive"}
	second.Size64 = &wide
	a, err := first.Field()
	require.NoError(t, err)
	b, err := second.Field()
	require.NoError(t, err)
	folder := hotline.FileSearchHit{Item: hotline.FileNameWithInfo{Type: "fldr", Name: []byte("Archive"), Size: 2}}
	dir, err := folder.Field()
	require.NoError(t, err)
	options := hotline.NewField(hotline.FieldOptions, []byte{1, 0, 0, 1})
	decode := func(fs ...hotline.Field) (hotline.FileSearchResults, error) {
		return hotline.ParseFileSearchResultsWithCapabilities(&hotline.Transaction{Fields: append([]hotline.Field{options}, fs...)}, hotline.CapabilityLargeFiles)
	}
	r, err := decode(a, hotline.NewField(60000, []byte{2}), b, dir)
	require.NoError(t, err)
	require.True(t, r.Incomplete)
	require.Len(t, r.Hits, 3)
	require.NotNil(t, r.Hits[0].Size64)
	require.Equal(t, zero, r.Hits[0].Size())
	require.Equal(t, wide, r.Hits[1].Size())
	require.Equal(t, second.Parent, r.Hits[1].Parent)
	require.Nil(t, r.Hits[2].Size64)
	require.Equal(t, uint64(2), r.Hits[2].Size())

	fields, err := hotline.UnmarshalFields(b.Data)
	require.NoError(t, err)
	parent, item, size := fields[0], fields[1], fields[2]
	folders, err := hotline.UnmarshalFields(dir.Data)
	require.NoError(t, err)
	short := hotline.NewField(hotline.FieldFileSize64, make([]byte, 4))
	malformed := [][]hotline.Field{
		{parent, item}, {parent, item, size, size}, {parent, item, short}, {parent, size, item},
		{parent, item, hotline.NewSizeField(hotline.FieldFileSize64, 123)},
		{parent, folders[1], size}, {item, size}, {parent, parent, item, size},
		{hotline.NewField(hotline.FieldFilePath, nil), item, size},
	}
	for i, inner := range malformed {
		body, err := hotline.MarshalFields(inner)
		require.NoError(t, err)
		bad := hotline.NewField(hotline.FieldFileSearchResult, body)
		r, err := decode(a, bad, b)
		require.Error(t, err, "case %d", i)
		require.Empty(t, r.Hits)
	}
	extra := hotline.NewField(hotline.FieldFileSearchResult, append(b.Data, 0))
	_, err = decode(extra)
	require.Error(t, err)
	folder.Size64 = &wide
	_, err = folder.Field()
	require.Error(t, err)
	tooLong := first
	tooLong.Item.Name = make([]byte, 256)
	for i := range tooLong.Item.Name {
		tooLong.Item.Name[i] = 'x'
	}
	_, err = tooLong.Field()
	require.Error(t, err)
	_, err = decode(make([]hotline.Field, 65535)...)
	require.Error(t, err)
}

func TestSearchScope(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, server := net.Pipe()
	defer func() { _ = server.Close() }()
	go func() { _, _ = hotlinetest.ServeLogin(server, hotline.CapabilityFileSearch.Field()) }()
	client, err := hotline.NewClient(ctx, conn, hotline.Config{Capabilities: hotline.CapabilityFileSearch})
	require.NoError(t, err)
	defer func() { _ = client.Close() }()
	go func() { _ = client.Serve(ctx) }()
	scope := hotline.FilePath{"A/B", "Docs"}
	field := func(parent hotline.FilePath) hotline.Field {
		h, err := (hotline.FileSearchHit{Parent: parent, Item: hotline.FileNameWithInfo{Name: []byte("ReadMe")}}).Field()
		require.NoError(t, err)
		return h
	}
	for _, tc := range []struct {
		parent hotline.FilePath
		valid  bool
	}{
		{scope, true}, {hotline.FilePath{"A/B", "Docs", "More"}, true},
		{nil, false}, {hotline.FilePath{"A/B", "Docs2"}, false},
		{hotline.FilePath{"A", "B", "Docs"}, false},
	} {
		fields := []hotline.Field{hotline.SearchStatus(true), field(scope), field(tc.parent)}
		go func() {
			req, err := hotline.ReadTransaction(server)
			if err != nil {
				return
			}
			b, err := (hotline.Transaction{ID: req.ID, IsReply: true, Fields: fields}).MarshalBinary()
			if err == nil {
				_, _ = server.Write(b)
			}
		}()
		r, err := client.SearchFiles(ctx, hotline.FileSearch{Query: []byte("read"), Path: scope})
		if tc.valid {
			require.NoError(t, err)
			require.Len(t, r.Hits, 2)
		} else {
			require.ErrorContains(t, err, "outside requested folder")
			require.Zero(t, r)
		}
	}
}

func TestSearchEntryMetadata(t *testing.T) {
	folder := hotline.FileSearchHit{Item: hotline.FileNameWithInfo{Type: "fldr", Creator: "MACS", Name: []byte("Docs")}}
	good, err := folder.Field()
	require.NoError(t, err)
	fields, err := hotline.UnmarshalFields(good.Data)
	require.NoError(t, err)
	require.Equal(t, make([]byte, 4), fields[1].Data[4:8])
	decode := func() (hotline.FileSearchResults, error) {
		b, err := hotline.MarshalFields(fields)
		require.NoError(t, err)
		reply := hotline.Transaction{Fields: []hotline.Field{hotline.SearchStatus(false), good, hotline.NewField(hotline.FieldFileSearchResult, b)}}
		return hotline.ParseFileSearchResults(&reply)
	}
	copy(fields[1].Data[4:8], "MACS")
	results, err := decode()
	require.NoError(t, err)
	require.Len(t, results.Hits, 2)
	require.Equal(t, folder.Item.Type, results.Hits[1].Item.Type)
	fields[1].Data[12] = 1
	results, err = decode()
	require.Error(t, err)
	require.Zero(t, results)
}

func BenchmarkFileSearchResults(b *testing.B) {
	for _, mode := range []struct {
		name string
		caps hotline.Capabilities
	}{
		{"classic", hotline.CapabilityFileSearch},
		{"large", hotline.CapabilityFileSearch | hotline.CapabilityLargeFiles},
	} {
		for _, count := range []int{1, 100, 1000} {
			b.Run(fmt.Sprintf("%s/%d_hits", mode.name, count), func(b *testing.B) {
				reply := hotline.Transaction{IsReply: true, Fields: []hotline.Field{hotline.SearchStatus(false)}}
				for i := range count {
					hit := hotline.FileSearchHit{
						Parent: hotline.FilePath{"Docs", "Archive"},
						Item: hotline.FileNameWithInfo{
							Type: "TEXT", Creator: "ttxt", Size: 1024,
							Name: []byte(fmt.Sprintf("readme-%04d.txt", i)),
						},
					}
					if mode.caps.Has(hotline.CapabilityLargeFiles) {
						size := 1<<32 + uint64(i)
						hit.Size64 = &size
					}
					field, err := hit.Field()
					require.NoError(b, err)
					reply.Fields = append(reply.Fields, field)
				}
				b.ReportAllocs()
				for b.Loop() {
					results, err := hotline.ParseFileSearchResultsWithCapabilities(&reply, mode.caps)
					if err != nil || len(results.Hits) != count {
						b.Fatalf("parsed %d hits: %v", len(results.Hits), err)
					}
				}
			})
		}
	}
}
