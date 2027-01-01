package hotline

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// Identifiers reserved for the File Search draft.
const (
	TranSearchFiles       TranType  = 1030
	FieldFileSearchResult FieldType = 0x0430
	FieldFileSearchError  FieldType = 0x0431
)

// Reasons carried by FieldFileSearchError on a failed Search Files reply.
const (
	SearchFailed            uint16 = 1
	SearchInvalidRequest    uint16 = 2
	SearchFolderUnavailable uint16 = 3
	SearchBusy              uint16 = 4
	SearchDeclined          uint16 = 5
)

// FileSearchError wraps a [ReplyError] with the server's search failure reason.
// Missing or unknown reasons map to [SearchFailed]. Only [SearchBusy] suggests
// retrying the same request later.
type FileSearchError struct {
	*ReplyError
	Reason uint16
}

// Unwrap returns the server's [ReplyError].
func (e *FileSearchError) Unwrap() error { return e.ReplyError }

// SearchErrorField encodes a reason alongside FieldError in a failed reply.
func SearchErrorField(reason uint16) Field {
	return Field{Type: FieldFileSearchError, Data: binary.BigEndian.AppendUint16(nil, reason)}
}

func parseSearchError(t *Transaction) error {
	reason := SearchFailed
	var message, code bool
	for _, f := range t.Fields {
		switch f.Type {
		case FieldError:
			if message {
				return errors.New("duplicate search error message")
			}
			message = true
		case FieldFileSearchError:
			if code || len(f.Data) != 2 {
				return errors.New("invalid search error reason")
			}
			code = true
			if n := binary.BigEndian.Uint16(f.Data); n >= SearchFailed && n <= SearchDeclined {
				reason = n
			}
		case FieldOptions, FieldFileSearchResult:
			return errors.New("results in failed search")
		}
	}
	if !message {
		return errors.New("missing search error message")
	}
	return &FileSearchError{ReplyError: &ReplyError{Code: t.ErrorCode, Text: string(t.Field(FieldError).Data)}, Reason: reason}
}

// FileSearch uses the same text encoding as folder listings. An empty path
// starts at the account's file root.
type FileSearch struct {
	Query []byte
	Path  FilePath
}

// FileSearchHit describes an entry and its parent relative to the account root.
type FileSearchHit struct {
	Parent FilePath
	Item   FileNameWithInfo
	// Size64 is present for every file in Large File mode, never for folders.
	// The wire entry's 32-bit Size is clamped when this value is larger.
	Size64 *uint64
}

// Size returns the full byte length for a file or the child count for a folder.
func (h FileSearchHit) Size() uint64 {
	if h.Size64 != nil {
		return *h.Size64
	}
	return uint64(h.Item.Size)
}

// FileSearchResults holds the matches returned by [Client.SearchFiles].
// If Incomplete is true, the hits are usable but other matches may exist.
// Narrow the query or scope to a subfolder for more specific results.
type FileSearchResults struct {
	Hits       []FileSearchHit
	Incomplete bool
}

func (s FileSearch) validate() error {
	if len(s.Query) > 255 || len(bytes.Trim(s.Query, " \t\r\n\v\f")) == 0 || bytes.IndexByte(s.Query, 0) >= 0 {
		return errors.New("invalid search query")
	}
	return validateSearchPath(s.Path)
}

func validateSearchPath(path FilePath) error {
	for _, name := range path {
		if len(name) == 0 || len(name) > 255 || strings.IndexByte(name, 0) >= 0 {
			return errors.New("invalid search path component")
		}
	}
	return nil
}

// Transaction constructs a request for [Client.Send] or [Client.Do].
func (s FileSearch) Transaction() (Transaction, error) {
	if err := s.validate(); err != nil {
		return Transaction{}, err
	}
	t := NewTransaction(TranSearchFiles, NewField(FieldFileName, s.Query))
	if len(s.Path) > 0 {
		b, err := s.Path.MarshalBinary()
		if err != nil {
			return Transaction{}, err
		}
		if len(b)+len(s.Query)+30 > 65536 {
			return Transaction{}, errors.New("search request too large")
		}
		t.Fields = append(t.Fields, NewField(FieldFilePath, b))
	}
	return t, nil
}

// searchPath requires exactly the declared components. Filesystem and access
// checks still belong to the server.
func searchPath(b []byte) (FilePath, error) {
	p, rest, err := cutPath(b)
	if err != nil {
		return nil, fmt.Errorf("search path: %w", err)
	}
	if len(rest) != 0 {
		return nil, errors.New("invalid search path length")
	}
	return p, validateSearchPath(p)
}

// ParseFileSearch decodes a search request, rejecting repeated singleton fields.
func ParseFileSearch(t *Transaction) (FileSearch, error) {
	var s FileSearch
	var query, path bool
	for _, f := range t.Fields {
		switch f.Type {
		case FieldFileName:
			if query {
				return s, errors.New("duplicate search query")
			}
			query = true
			s.Query = bytes.Clone(f.Data)
		case FieldFilePath:
			if path {
				return s, errors.New("duplicate search path")
			}
			path = true
			p, err := searchPath(f.Data)
			if err != nil {
				return s, err
			}
			s.Path = p
		}
	}
	return s, s.validate()
}

// Field encodes one binary result. Set Size64 exactly when returning a file
// in Large File mode. Keep the legacy listing size in sync with its companion.
func (h FileSearchHit) Field() (Field, error) {
	if err := validateSearchPath(h.Parent); err != nil {
		return Field{}, err
	}
	if !validSearchName(h.Item.Name) {
		return Field{}, errors.New("invalid item name")
	}
	if h.Item.Type == "fldr" {
		h.Item.Creator = ""
	}
	p, err := h.Parent.MarshalBinary()
	if err != nil {
		return Field{}, err
	}
	if h.Size64 != nil {
		if h.Item.Type == "fldr" {
			return Field{}, errors.New("folder cannot carry a file size")
		}
		h.Item.Size = uint32(min(*h.Size64, math.MaxUint32))
	}
	item, err := h.Item.MarshalBinary()
	if err != nil {
		return Field{}, err
	}
	fields := []Field{NewField(FieldFilePath, p), NewField(FieldFileNameWithInfo, item)}
	if h.Size64 != nil {
		fields = append(fields, NewSizeField(FieldFileSize64, *h.Size64))
	}
	b, err := MarshalFields(fields)
	if err != nil {
		return Field{}, err
	}
	if len(b) > 65535 {
		return Field{}, errors.New("search hit too large")
	}
	return NewField(FieldFileSearchResult, b), nil
}

// SearchStatus encodes the required reply status.
func SearchStatus(incomplete bool) Field {
	var flag byte
	if incomplete {
		flag = 1
	}
	return NewField(FieldOptions, []byte{0, flag})
}

func validSearchName(name []byte) bool {
	return len(name) > 0 && len(name) <= 255 && bytes.IndexByte(name, 0) < 0
}

func parseSearchHit(b []byte, large bool) (FileSearchHit, error) {
	var h FileSearchHit
	fields, err := UnmarshalFields(b)
	if err != nil {
		return h, err
	}
	n := 2
	var path, item bool
	for i, f := range fields {
		n += 4 + len(f.Data)
		switch f.Type {
		case FieldFilePath:
			if path {
				return h, errors.New("duplicate parent")
			}
			path = true
			h.Parent, err = searchPath(f.Data)
		case FieldFileNameWithInfo:
			if item {
				return h, errors.New("duplicate item")
			}
			item = true
			err = h.Item.UnmarshalBinary(f.Data)
			if err != nil {
				return h, err
			}
			if binary.BigEndian.Uint32(f.Data[12:16]) != 0 {
				return h, errors.New("invalid search entry metadata")
			}
			if !validSearchName(h.Item.Name) || len(h.Item.Name)+fileNameWithInfoHeaderLen != len(f.Data) {
				return h, errors.New("invalid item name")
			}
		case FieldFileSize64:
			if !large || h.Size64 != nil || i == 0 || fields[i-1].Type != FieldFileNameWithInfo || h.Item.Type == "fldr" || len(f.Data) != 8 {
				return h, errors.New("invalid search size companion")
			}
			size := binary.BigEndian.Uint64(f.Data)
			if h.Item.Size != uint32(min(size, math.MaxUint32)) {
				return h, errors.New("inconsistent search sizes")
			}
			h.Size64 = &size
		}
		if err != nil {
			return h, err
		}
	}
	if large && item && h.Item.Type != "fldr" && h.Size64 == nil {
		return h, errors.New("missing search size companion")
	}
	if !path || !item || n != len(b) {
		return h, errors.New("invalid search hit")
	}
	return h, nil
}

// ParseFileSearchResults decodes a reply on a session without Large Files.
func ParseFileSearchResults(t *Transaction) (FileSearchResults, error) {
	return ParseFileSearchResultsWithCapabilities(t, 0)
}

// ParseFileSearchResultsWithCapabilities validates the nested entries against
// the negotiated session, including the 64-bit size on each file.
func ParseFileSearchResultsWithCapabilities(t *Transaction, caps Capabilities) (FileSearchResults, error) {
	var r FileSearchResults
	if t.ErrorCode != 0 {
		return r, parseSearchError(t)
	}
	if len(t.Fields) > math.MaxUint16 {
		return r, errors.New("too many search fields")
	}
	status := false
	for _, f := range t.Fields {
		switch f.Type {
		case FieldFileSearchError:
			return FileSearchResults{}, errors.New("error reason in successful search")
		case FieldOptions:
			flags, err := f.DecodeUint32()
			if status || err != nil {
				return FileSearchResults{}, errors.New("invalid search status")
			}
			status = true
			r.Incomplete = flags&1 != 0
		case FieldFileSearchResult:
			if len(f.Data) > math.MaxUint16 {
				return FileSearchResults{}, errors.New("search result too large")
			}
			h, err := parseSearchHit(f.Data, caps.Has(CapabilityLargeFiles))
			if err != nil {
				return FileSearchResults{}, fmt.Errorf("search hit %d: %w", len(r.Hits), err)
			}
			r.Hits = append(r.Hits, h)
		}
	}
	if !status {
		return FileSearchResults{}, errors.New("missing search status")
	}
	return r, nil
}

// SearchFiles searches for files and folders under s.Path. It requires
// [CapabilityFileSearch], a completed agreement exchange if required by the
// server, and a running [Client.Serve] loop. A server refusal returns a
// *[FileSearchError] wrapping a *[ReplyError].
func (c *Client) SearchFiles(ctx context.Context, s FileSearch) (FileSearchResults, error) {
	if !c.capabilities.Has(CapabilityFileSearch) {
		return FileSearchResults{}, errors.New("file search was not negotiated")
	}
	t, err := s.Transaction()
	if err != nil {
		return FileSearchResults{}, err
	}
	reply, err := c.Do(ctx, t)
	// Do returns the reply even on server errors. Decode its search-specific fields below.
	if reply == nil {
		return FileSearchResults{}, err
	}
	if reply.Type != 0 {
		return FileSearchResults{}, errors.New("invalid search reply type")
	}
	results, err := ParseFileSearchResultsWithCapabilities(reply, c.capabilities)
	if err != nil {
		return FileSearchResults{}, err
	}
	// Names are opaque listing bytes. A slash in a component isn't a separator.
	for _, hit := range results.Hits {
		if len(hit.Parent) < len(s.Path) || !slices.Equal(hit.Parent[:len(s.Path)], s.Path) {
			return FileSearchResults{}, errors.New("search result outside requested folder")
		}
	}
	return results, nil
}
