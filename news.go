package hotline

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

var (
	NewsBundle   = [2]byte{0, 2}
	NewsCategory = [2]byte{0, 3}
)

// NewsCategoryListData15 is an entry in the reply to TranGetNewsCatNameList: a news bundle or
// category inside the requested news path.
type NewsCategoryListData15 struct {
	Type     [2]byte  // NewsBundle or NewsCategory
	Count    uint16   // Number of items (articles, or bundles and categories) the entry holds
	GUID     [16]byte // Categories only. Undocumented and seemingly unused.
	AddSN    [4]byte  // Categories only. Undocumented and seemingly unused.
	DeleteSN [4]byte  // Categories only. Undocumented and seemingly unused.
	Name     string
}

// NewsArtData holds the fields of a news article as a TranGetNewsArtData reply carries them.
type NewsArtData struct {
	Title         string
	Poster        string
	Date          [8]byte
	PrevArt       [4]byte
	NextArt       [4]byte
	ParentArt     [4]byte
	FirstChildArt [4]byte
	DataFlav      []byte // MIME type string. Always "text/plain".
	Data          string
}

// DataSize returns the length of the article text as a 2-byte protocol value.
func (art *NewsArtData) DataSize() [2]byte {
	dataLen := make([]byte, 2)
	binary.BigEndian.PutUint16(dataLen, uint16(len(art.Data)))

	return [2]byte(dataLen)
}

// NewsArtListData is the list of articles in a news category, sent in reply to
// TranGetNewsArtNameList.
type NewsArtListData struct {
	ID          [4]byte
	Name        []byte
	Description []byte // not used?
	NewsArtList []byte // Encoded NewsArtList entries, one per article
	Count       int
}

func (nald NewsArtListData) MarshalBinary() ([]byte, error) {
	count := make([]byte, 4)
	binary.BigEndian.PutUint32(count, uint32(nald.Count))

	buf := slices.Concat(
		nald.ID[:],
		count,
		[]byte{uint8(len(nald.Name))},
		nald.Name,
		[]byte{uint8(len(nald.Description))},
		nald.Description,
		nald.NewsArtList,
	)

	return buf, nil
}

// UnmarshalBinary decodes a news article list.
func (nald *NewsArtListData) UnmarshalBinary(p []byte) error {
	// Minimum size: ID(4) + Count(4) + NameLen(1) + DescLen(1) = 10 bytes
	if len(p) < 10 {
		return fmt.Errorf("news article list too short: %d bytes", len(p))
	}

	copy(nald.ID[:], p[0:4])
	nald.Count = int(binary.BigEndian.Uint32(p[4:8]))
	offset := 8

	nameLen := int(p[offset])
	offset++
	if len(p) < offset+nameLen+1 {
		return errors.New("news article list name overruns buffer")
	}
	nald.Name = bytes.Clone(p[offset : offset+nameLen])
	offset += nameLen

	descLen := int(p[offset])
	offset++
	if len(p) < offset+descLen {
		return errors.New("news article list description overruns buffer")
	}
	nald.Description = bytes.Clone(p[offset : offset+descLen])
	offset += descLen

	nald.NewsArtList = bytes.Clone(p[offset:])
	if nald.NewsArtList == nil {
		nald.NewsArtList = []byte{}
	}

	return nil
}

// NewsArtList is a summarized version of a NewArtData record for display in list view
type NewsArtList struct {
	ID          [4]byte
	TimeStamp   [8]byte // Year (2 bytes), milliseconds (2 bytes) and seconds (4 bytes)
	ParentID    [4]byte
	Flags       [4]byte
	FlavorCount [2]byte
	// Title size	1
	Title []byte // string
	// Poster size	1
	// Poster	Poster string
	Poster []byte
	// Flavor list: always the single NewsFlavor, so it is not stored.
	ArticleSize [2]byte // Size 2

}

var (
	NewsFlavor      = []byte("text/plain") // NewsFlavor is always "text/plain"
	NewsFlavorCount = []byte{0, 1}         // NewsFlavorCount is always 1
)

func (nal NewsArtList) MarshalBinary() ([]byte, error) {
	out := slices.Concat(
		nal.ID[:],
		nal.TimeStamp[:],
		nal.ParentID[:],
		nal.Flags[:],
		NewsFlavorCount,
		[]byte{uint8(len(nal.Title))},
		nal.Title,
		[]byte{uint8(len(nal.Poster))},
		nal.Poster,
		[]byte{uint8(len(NewsFlavor))},
		NewsFlavor,
		nal.ArticleSize[:],
	)

	return out, nil
}

// MarshalBinary encodes the category list entry.
func (newscat NewsCategoryListData15) MarshalBinary() ([]byte, error) {
	count := binary.BigEndian.AppendUint16(nil, newscat.Count)

	out := slices.Concat(
		newscat.Type[:],
		count,
	)
	if newscat.Type == NewsCategory {
		out = slices.Concat(out,
			newscat.GUID[:],
			newscat.AddSN[:],
			newscat.DeleteSN[:],
		)
	}
	out = slices.Concat(out,
		newscat.nameLen(),
		[]byte(newscat.Name),
	)

	return out, nil
}

// UnmarshalBinary decodes a news category list entry.
func (newscat *NewsCategoryListData15) UnmarshalBinary(p []byte) error {
	// Minimum size: Type(2) + Count(2) + NameLen(1) = 5 bytes
	if len(p) < 5 {
		return fmt.Errorf("news category entry too short: %d bytes", len(p))
	}

	copy(newscat.Type[:], p[0:2])
	newscat.Count = binary.BigEndian.Uint16(p[2:4])
	offset := 4

	if newscat.Type == NewsCategory {
		// GUID(16) + AddSN(4) + DeleteSN(4), then the name length
		if len(p) < offset+24+1 {
			return errors.New("news category entry too short for its serial numbers")
		}
		copy(newscat.GUID[:], p[offset:offset+16])
		offset += 16
		copy(newscat.AddSN[:], p[offset:offset+4])
		offset += 4
		copy(newscat.DeleteSN[:], p[offset:offset+4])
		offset += 4
	}

	nameLen := int(p[offset])
	offset++
	if len(p) < offset+nameLen {
		return errors.New("news category name overruns buffer")
	}
	newscat.Name = string(p[offset : offset+nameLen])

	return nil
}

func (newscat *NewsCategoryListData15) nameLen() []byte {
	return []byte{uint8(len(newscat.Name))}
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
