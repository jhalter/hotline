package hotline

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// NewsItemType says whether an item in the threaded news tree is a bundle or a category.
type NewsItemType uint16

// News item types.
const (
	NewsBundle   NewsItemType = 2 // Holds other bundles and categories
	NewsCategory NewsItemType = 3 // Holds articles
)

// NewsFlavor is the MIME type of every news article.
const NewsFlavor = "text/plain"

// NewsCategoryListData15 is an entry in the reply to TranGetNewsCatNameList: a news bundle or
// category inside the requested news path.
//
// A category's entry also carries a GUID and two serial numbers, which are undocumented and
// unused: they are encoded as zeros and skipped when decoding.
type NewsCategoryListData15 struct {
	Type  NewsItemType
	Count uint16 // Number of items (articles, or bundles and categories) the entry holds
	Name  string // At most 255 bytes
}

// newsCategorySerialsLen is the length of a category's GUID (16 bytes) and its add and delete
// serial numbers (4 bytes each).
const newsCategorySerialsLen = 16 + 4 + 4

// MarshalBinary encodes the category list entry. It returns an error if the name is longer than
// 255 bytes.
func (newscat NewsCategoryListData15) MarshalBinary() ([]byte, error) {
	b := binary.BigEndian.AppendUint16(nil, uint16(newscat.Type))
	b = binary.BigEndian.AppendUint16(b, newscat.Count)
	if newscat.Type == NewsCategory {
		b = append(b, make([]byte, newsCategorySerialsLen)...)
	}
	return appendPString(b, "news category name", []byte(newscat.Name))
}

// UnmarshalBinary decodes a news category list entry.
func (newscat *NewsCategoryListData15) UnmarshalBinary(p []byte) error {
	// Minimum size: Type(2) + Count(2) + NameLen(1) = 5 bytes
	if len(p) < 5 {
		return fmt.Errorf("news category entry too short: %d bytes", len(p))
	}

	var c NewsCategoryListData15
	c.Type = NewsItemType(binary.BigEndian.Uint16(p[0:2]))
	c.Count = binary.BigEndian.Uint16(p[2:4])
	offset := 4

	if c.Type == NewsCategory {
		// The GUID and serial numbers, then the name length
		if len(p) < offset+newsCategorySerialsLen+1 {
			return errors.New("news category entry too short for its serial numbers")
		}
		offset += newsCategorySerialsLen
	}

	nameLen := int(p[offset])
	offset++
	if len(p) < offset+nameLen {
		return errors.New("news category name overruns buffer")
	}
	c.Name = string(p[offset : offset+nameLen])

	*newscat = c
	return nil
}

// NewsArtData holds the fields of a news article as a TranGetNewsArtData reply carries them.
type NewsArtData struct {
	Title         string
	Poster        string
	Date          NewsTime
	PrevArt       uint32 // ID of the previous article, or 0
	NextArt       uint32 // ID of the next article, or 0
	ParentArt     uint32 // ID of the article this replies to, or 0
	FirstChildArt uint32 // ID of the first reply, or 0
	DataFlav      string // MIME type of Data. Always NewsFlavor.
	Data          string
}

// NewsArtListData is the list of articles in a news category, sent in reply to
// TranGetNewsArtNameList.
type NewsArtListData struct {
	ID          uint32
	Name        string // At most 255 bytes
	Description string // At most 255 bytes
	Articles    []NewsArtList
}

// MarshalBinary encodes the article list. It returns an error if a name, description, title or
// poster is longer than 255 bytes.
func (nald NewsArtListData) MarshalBinary() ([]byte, error) {
	b := binary.BigEndian.AppendUint32(nil, nald.ID)
	b = binary.BigEndian.AppendUint32(b, uint32(len(nald.Articles)))
	var err error
	if b, err = appendPString(b, "news article list name", []byte(nald.Name)); err != nil {
		return nil, err
	}
	if b, err = appendPString(b, "news article list description", []byte(nald.Description)); err != nil {
		return nil, err
	}
	for i, art := range nald.Articles {
		entry, err := art.MarshalBinary()
		if err != nil {
			return nil, fmt.Errorf("news article %d: %w", i+1, err)
		}
		b = append(b, entry...)
	}
	return b, nil
}

// UnmarshalBinary decodes a news article list.
func (nald *NewsArtListData) UnmarshalBinary(p []byte) error {
	// Minimum size: ID(4) + Count(4) + NameLen(1) + DescLen(1) = 10 bytes
	if len(p) < 10 {
		return fmt.Errorf("news article list too short: %d bytes", len(p))
	}

	var l NewsArtListData
	l.ID = binary.BigEndian.Uint32(p[0:4])
	count := binary.BigEndian.Uint32(p[4:8])
	rest := p[8:]

	var err error
	if l.Name, rest, err = cutPString(rest); err != nil {
		return fmt.Errorf("news article list name: %w", err)
	}
	if l.Description, rest, err = cutPString(rest); err != nil {
		return fmt.Errorf("news article list description: %w", err)
	}

	// Each entry is at least newsArtListMinLen bytes, which bounds the count before allocating.
	if uint64(count) > uint64(len(rest)/newsArtListMinLen) {
		return fmt.Errorf("news article list of %d bytes cannot hold %d articles", len(rest), count)
	}
	for i := range int(count) {
		var art NewsArtList
		n, err := art.decode(rest)
		if err != nil {
			return fmt.Errorf("news article %d: %w", i+1, err)
		}
		l.Articles = append(l.Articles, art)
		rest = rest[n:]
	}

	*nald = l
	return nil
}

// NewsArtList is one article's entry in a NewsArtListData.
type NewsArtList struct {
	ID          uint32
	TimeStamp   NewsTime
	ParentID    uint32 // ID of the article this replies to, or 0
	Flags       uint32
	Title       string // At most 255 bytes
	Poster      string // At most 255 bytes
	ArticleSize uint16 // Length of the article's text
}

// newsArtListMinLen is the length of an entry with an empty title and poster and no flavors.
const newsArtListMinLen = 4 + 8 + 4 + 4 + 2 + 1 + 1

// MarshalBinary encodes the entry, which has a single flavor, NewsFlavor. It returns an error if
// the title or poster is longer than 255 bytes.
func (nal NewsArtList) MarshalBinary() ([]byte, error) {
	b := binary.BigEndian.AppendUint32(nil, nal.ID)
	b = append(b, nal.TimeStamp[:]...)
	b = binary.BigEndian.AppendUint32(b, nal.ParentID)
	b = binary.BigEndian.AppendUint32(b, nal.Flags)
	b = binary.BigEndian.AppendUint16(b, 1) // flavor count
	var err error
	if b, err = appendPString(b, "news article title", []byte(nal.Title)); err != nil {
		return nil, err
	}
	if b, err = appendPString(b, "news article poster", []byte(nal.Poster)); err != nil {
		return nil, err
	}
	b = append(b, byte(len(NewsFlavor)))
	b = append(b, NewsFlavor...)
	return binary.BigEndian.AppendUint16(b, nal.ArticleSize), nil
}

// UnmarshalBinary decodes an entry. Its ArticleSize is the size of its first flavor.
func (nal *NewsArtList) UnmarshalBinary(p []byte) error {
	_, err := nal.decode(p)
	return err
}

// decode decodes the entry at the start of p, returning its length.
func (nal *NewsArtList) decode(p []byte) (int, error) {
	if len(p) < newsArtListMinLen {
		return 0, fmt.Errorf("news article entry too short: %d bytes", len(p))
	}

	var a NewsArtList
	a.ID = binary.BigEndian.Uint32(p[0:4])
	a.TimeStamp = NewsTime(p[4:12])
	a.ParentID = binary.BigEndian.Uint32(p[12:16])
	a.Flags = binary.BigEndian.Uint32(p[16:20])
	flavors := int(binary.BigEndian.Uint16(p[20:22]))
	rest := p[22:]

	var err error
	if a.Title, rest, err = cutPString(rest); err != nil {
		return 0, fmt.Errorf("title: %w", err)
	}
	if a.Poster, rest, err = cutPString(rest); err != nil {
		return 0, fmt.Errorf("poster: %w", err)
	}
	for i := range flavors {
		if _, rest, err = cutPString(rest); err != nil {
			return 0, fmt.Errorf("flavor %d: %w", i+1, err)
		}
		if len(rest) < 2 {
			return 0, fmt.Errorf("flavor %d size: %w", i+1, errShortPString)
		}
		if i == 0 {
			a.ArticleSize = binary.BigEndian.Uint16(rest[0:2])
		}
		rest = rest[2:]
	}

	*nal = a
	return len(p) - len(rest), nil
}

// errShortPString reports a length-prefixed string that runs past the end of its data.
var errShortPString = errors.New("data ends early")

// cutPString returns the string at the start of b, preceded by its one-byte length, and the rest
// of b after it.
func cutPString(b []byte) (s string, rest []byte, err error) {
	if len(b) < 1 || len(b) < 1+int(b[0]) {
		return "", nil, errShortPString
	}
	n := 1 + int(b[0])
	return string(b[1:n]), b[n:], nil
}

// newsPathScanner implements bufio.SplitFunc for parsing incoming byte slices into complete tokens
func newsPathScanner(data []byte, _ bool) (advance int, token []byte, err error) {
	if len(data) < 3 {
		return 0, nil, nil
	}

	// An item whose declared length runs past the data is incomplete: ask for more rather than
	// slicing out of range. At EOF the scan stops and DecodeNewsPath reports the path truncated.
	advance = 3 + int(data[2])
	if advance > len(data) {
		return 0, nil, nil
	}
	return advance, data[3:advance], nil
}
