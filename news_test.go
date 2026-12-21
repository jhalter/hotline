package hotline

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewsCategoryListData15_MarshalBinary(t *testing.T) {
	type fields struct {
		Type  NewsItemType
		Name  string
		Count uint16
	}
	tests := []struct {
		name     string
		fields   fields
		wantData []byte
		wantErr  bool
	}{
		{
			name: "returns expected bytes when type is a bundle",
			fields: fields{
				Type:  2,
				Count: 1,
				Name:  "foo",
			},
			wantData: []byte{
				0x00, 0x02,
				0x00, 0x01,
				0x03,
				0x66, 0x6f, 0x6f,
			},
			wantErr: false,
		},
		{
			name: "returns expected bytes when type is a category",
			fields: fields{
				Type:  3,
				Count: 1,
				Name:  "foo",
			},
			wantData: []byte{
				0x00, 0x03,
				0x00, 0x01,
				0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
				0x00, 0x00, 0x00, 0x00,
				0x00, 0x00, 0x00, 0x00,
				0x03,
				0x66, 0x6f, 0x6f,
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newscat := &NewsCategoryListData15{
				Type:  tt.fields.Type,
				Name:  tt.fields.Name,
				Count: tt.fields.Count,
			}
			gotData, err := newscat.MarshalBinary()
			if (err != nil) != tt.wantErr {
				t.Errorf("MarshalBinary() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !assert.Equal(t, tt.wantData, gotData) {
				t.Errorf("MarshalBinary() gotData = %v, want %v", gotData, tt.wantData)
			}
		})
	}
}

// artEntryBytes builds a news article list entry by hand, as the protocol lays it out, with a
// single text/plain flavor.
func artEntryBytes(id uint32, ts NewsTime, parent, flags uint32, title, poster string, size uint16) []byte {
	b := binary.BigEndian.AppendUint32(nil, id)
	b = append(b, ts[:]...)
	b = binary.BigEndian.AppendUint32(b, parent)
	b = binary.BigEndian.AppendUint32(b, flags)
	b = append(b, 0x00, 0x01) // flavor count
	b = append(b, byte(len(title)))
	b = append(b, title...)
	b = append(b, byte(len(poster)))
	b = append(b, poster...)
	b = append(b, 0x0a)
	b = append(b, "text/plain"...)
	return binary.BigEndian.AppendUint16(b, size)
}

var sampleTime = NewsTime{0x07, 0xe8, 0x00, 0x00, 0x00, 0x01, 0x02, 0x03}

func TestNewsArtList_MarshalBinary(t *testing.T) {
	nal := NewsArtList{
		ID:          0x00010203,
		TimeStamp:   sampleTime,
		ParentID:    7,
		Flags:       0x01020304,
		Title:       "Test Title",
		Poster:      "Test Poster",
		ArticleSize: 0x000a,
	}
	got, err := nal.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, artEntryBytes(0x00010203, sampleTime, 7, 0x01020304, "Test Title", "Test Poster", 0x000a), got)
	assert.Len(t, got, 58, "4 ID + 8 timestamp + 4 parent + 4 flags + 2 flavor count + 11 title + 12 poster + 11 flavor + 2 size")

	var back NewsArtList
	require.NoError(t, back.UnmarshalBinary(got))
	assert.Equal(t, nal, back)
}

func TestNewsArtList_MarshalBinary_limits(t *testing.T) {
	_, err := NewsArtList{Title: strings.Repeat("t", 255), Poster: strings.Repeat("p", 255)}.MarshalBinary()
	require.NoError(t, err)
	_, err = NewsArtList{Title: strings.Repeat("t", 256)}.MarshalBinary()
	require.ErrorContains(t, err, "title of 256 bytes exceeds the 255 byte limit")
	_, err = NewsArtList{Poster: strings.Repeat("p", 256)}.MarshalBinary()
	require.ErrorContains(t, err, "poster of 256 bytes exceeds the 255 byte limit")
}

// An entry's flavor list is read by its count: the size is the first flavor's.
func TestNewsArtList_UnmarshalBinary_flavors(t *testing.T) {
	head := binary.BigEndian.AppendUint32(nil, 9)
	head = append(head, sampleTime[:]...)
	head = append(head, make([]byte, 8)...) // parent, flags
	names := []byte{1, 'T', 1, 'P'}

	t.Run("no flavors", func(t *testing.T) {
		b := append(append(append([]byte{}, head...), 0, 0), names...)
		var nal NewsArtList
		require.NoError(t, nal.UnmarshalBinary(b))
		assert.Equal(t, NewsArtList{ID: 9, TimeStamp: sampleTime, Title: "T", Poster: "P"}, nal)
	})
	t.Run("two flavors", func(t *testing.T) {
		b := append(append(append([]byte{}, head...), 0, 2), names...)
		b = append(b, 1, 'a', 0x00, 0x05)
		b = append(b, 1, 'b', 0x00, 0x06)
		var nal NewsArtList
		require.NoError(t, nal.UnmarshalBinary(b))
		assert.Equal(t, uint16(5), nal.ArticleSize)
	})
	t.Run("a flavor without its size", func(t *testing.T) {
		b := append(append(append([]byte{}, head...), 0, 1), names...)
		b = append(b, 1, 'a', 0x00)
		var nal NewsArtList
		require.Error(t, nal.UnmarshalBinary(b))
	})
	t.Run("a flavor that runs past the data", func(t *testing.T) {
		b := append(append(append([]byte{}, head...), 0, 1), names...)
		b = append(b, 10, 't', 'e', 'x', 't')
		var nal NewsArtList
		require.Error(t, nal.UnmarshalBinary(b))
	})
}

func TestNewsArtListData_MarshalBinary(t *testing.T) {
	nald := NewsArtListData{
		ID:          0x00010203,
		Name:        "test",
		Description: "desc",
		Articles: []NewsArtList{
			{ID: 1, TimeStamp: sampleTime, Title: "First", Poster: "A", ArticleSize: 4},
			{ID: 2, TimeStamp: sampleTime, ParentID: 1, Title: "Second", Poster: "B", ArticleSize: 3},
		},
	}
	want := []byte{
		0x00, 0x01, 0x02, 0x03, // ID
		0x00, 0x00, 0x00, 0x02, // Count: 2
		0x04, 't', 'e', 's', 't', // Name
		0x04, 'd', 'e', 's', 'c', // Description
	}
	want = append(want, artEntryBytes(1, sampleTime, 0, 0, "First", "A", 4)...)
	want = append(want, artEntryBytes(2, sampleTime, 1, 0, "Second", "B", 3)...)

	got, err := nald.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, want, got)

	empty, err := NewsArtListData{}.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, empty)
}

func TestNewsArtListData_MarshalBinary_limits(t *testing.T) {
	_, err := NewsArtListData{Name: strings.Repeat("n", 256)}.MarshalBinary()
	require.ErrorContains(t, err, "name of 256 bytes exceeds the 255 byte limit")
	_, err = NewsArtListData{Description: strings.Repeat("d", 256)}.MarshalBinary()
	require.ErrorContains(t, err, "description of 256 bytes exceeds the 255 byte limit")
	_, err = NewsArtListData{Articles: []NewsArtList{{Title: strings.Repeat("t", 256)}}}.MarshalBinary()
	require.ErrorContains(t, err, "news article 1")
}

func TestNewsArtListData_UnmarshalBinary(t *testing.T) {
	entry := artEntryBytes(5, sampleTime, 0, 0, "Hi", "Al", 2)
	tests := []struct {
		name    string
		input   []byte
		want    NewsArtListData
		wantErr bool
	}{
		{
			name: "no articles",
			input: []byte{
				0x00, 0x01, 0x02, 0x03, // ID
				0x00, 0x00, 0x00, 0x00, // Count: 0
				0x04,                   // Name length: 4
				0x74, 0x65, 0x73, 0x74, // Name: "test"
				0x04,                   // Description length: 4
				0x64, 0x65, 0x73, 0x63, // Description: "desc"
			},
			want: NewsArtListData{ID: 0x00010203, Name: "test", Description: "desc"},
		},
		{
			name: "empty name and description",
			input: []byte{
				0xFF, 0xFE, 0xFD, 0xFC, // ID
				0x00, 0x00, 0x00, 0x00, // Count: 0
				0x00, // Name length: 0
				0x00, // Description length: 0
			},
			want: NewsArtListData{ID: 0xFFFEFDFC},
		},
		{
			name: "one article",
			input: append([]byte{
				0x00, 0x00, 0x00, 0x00,
				0x00, 0x00, 0x00, 0x01, // Count: 1
				0x01, 'A',
				0x00,
			}, entry...),
			want: NewsArtListData{Name: "A", Articles: []NewsArtList{
				{ID: 5, TimeStamp: sampleTime, Title: "Hi", Poster: "Al", ArticleSize: 2},
			}},
		},
		{
			name: "a count larger than the articles present",
			input: append([]byte{
				0x00, 0x00, 0x00, 0x00,
				0x00, 0x00, 0x00, 0x02, // Count: 2
				0x00, 0x00,
			}, entry...),
			wantErr: true,
		},
		{
			name: "a huge count is refused before allocating",
			input: []byte{
				0x00, 0x00, 0x00, 0x00,
				0xff, 0xff, 0xff, 0xff,
				0x00, 0x00,
			},
			wantErr: true,
		},
		{
			name: "article bytes that are not an entry",
			input: []byte{
				0x00, 0x00, 0x00, 0x00,
				0x00, 0x00, 0x00, 0x01,
				0x00, 0x00,
				0xAA, 0xBB, 0xCC,
			},
			wantErr: true,
		},
		{
			name:    "a name that overruns the data",
			input:   []byte{0, 0, 0, 0, 0, 0, 0, 0, 0x05, 'a', 'b', 'c', 'd'},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var nald NewsArtListData
			err := nald.UnmarshalBinary(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, nald)
		})
	}
}

func TestNewsArtListData_RoundTrip(t *testing.T) {
	for _, nald := range []NewsArtListData{
		{},
		{ID: 0xFFEEDDCC, Name: "Articles", Description: "Article Description"},
		{
			ID:          0x12345678,
			Name:        strings.Repeat("n", 255),
			Description: strings.Repeat("d", 255),
			Articles: []NewsArtList{
				{ID: 1, TimeStamp: sampleTime, Flags: 1, Title: "a", Poster: "b", ArticleSize: 100},
				{ID: 2, ParentID: 1, Title: strings.Repeat("t", 255), Poster: strings.Repeat("p", 255)},
			},
		},
	} {
		data, err := nald.MarshalBinary()
		require.NoError(t, err)
		var result NewsArtListData
		require.NoError(t, result.UnmarshalBinary(data))
		assert.Equal(t, nald, result)
	}
}

func TestNewsPathScanner(t *testing.T) {
	tests := []struct {
		name        string
		data        []byte
		wantAdvance int
		wantToken   []byte
		wantErr     bool
	}{
		{
			name:        "insufficient data",
			data:        []byte{0x00, 0x01},
			wantAdvance: 0,
			wantToken:   nil,
			wantErr:     false,
		},
		{
			name:        "valid token",
			data:        []byte{0x00, 0x01, 0x04, 0x74, 0x65, 0x73, 0x74}, // length 4, "test"
			wantAdvance: 7,
			wantToken:   []byte("test"),
			wantErr:     false,
		},
		{
			name:        "zero length token",
			data:        []byte{0x00, 0x01, 0x00},
			wantAdvance: 3,
			wantToken:   []byte{},
			wantErr:     false,
		},
		{
			name:        "single character token",
			data:        []byte{0x00, 0x01, 0x01, 0x61}, // length 1, "a"
			wantAdvance: 4,
			wantToken:   []byte("a"),
			wantErr:     false,
		},
		{
			name:        "declared length past the data asks for more",
			data:        []byte{0x00, 0x00, 0xff, 0x61}, // length 255, 1 byte present
			wantAdvance: 0,
			wantToken:   nil,
			wantErr:     false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotAdvance, gotToken, err := newsPathScanner(tt.data, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("newsPathScanner() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			assert.Equal(t, tt.wantAdvance, gotAdvance)
			assert.Equal(t, tt.wantToken, gotToken)
		})
	}
}

func TestNewsCategoryListData15_UnmarshalBinary(t *testing.T) {
	tests := []struct {
		name     string
		input    []byte
		wantType NewsItemType
		wantName string
		wantErr  bool
	}{
		{
			name: "bundle type with name",
			input: []byte{
				0x00, 0x02, // Type: Bundle
				0x00, 0x01, // Count: 1
				0x03,             // Name length: 3
				0x66, 0x6f, 0x6f, // Name: "foo"
			},
			wantType: 2,
			wantName: "foo",
			wantErr:  false,
		},
		{
			name: "category type, skipping its GUID and serial numbers",
			input: []byte{
				0x00, 0x03, // Type: Category
				0x00, 0x01, // Count: 1
				0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, // GUID part 1
				0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff, 0x00, // GUID part 2
				0x01, 0x02, 0x03, 0x04, // AddSN
				0x05, 0x06, 0x07, 0x08, // DeleteSN
				0x03,             // Name length: 3
				0x62, 0x61, 0x72, // Name: "bar"
			},
			wantType: 3,
			wantName: "bar",
			wantErr:  false,
		},
		{
			name: "empty name",
			input: []byte{
				0x00, 0x02, // Type: Bundle
				0x00, 0x00, // Count: 0
				0x00, // Name length: 0
			},
			wantType: 2,
			wantName: "",
			wantErr:  false,
		},
		{
			name: "long name",
			input: []byte{
				0x00, 0x02, // Type: Bundle
				0x00, 0x05, // Count: 5
				0x0a,                                                       // Name length: 10
				0x4c, 0x6f, 0x6e, 0x67, 0x65, 0x72, 0x4e, 0x61, 0x6d, 0x65, // Name: "LongerName"
			},
			wantType: 2,
			wantName: "LongerName",
			wantErr:  false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newscat := &NewsCategoryListData15{}
			err := newscat.UnmarshalBinary(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalBinary() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			assert.Equal(t, tt.wantType, newscat.Type)
			assert.Equal(t, tt.wantName, newscat.Name)
		})
	}
}

func TestNewsCategoryListData15_RoundTrip(t *testing.T) {
	tests := []struct {
		name    string
		newscat NewsCategoryListData15
		wantErr bool
	}{
		{
			name: "bundle round trip",
			newscat: NewsCategoryListData15{
				Type:  NewsBundle,
				Name:  "Test Bundle",
				Count: 1,
			},
			wantErr: false,
		},
		{
			name: "category round trip",
			newscat: NewsCategoryListData15{
				Type:  NewsCategory,
				Name:  "Test Category",
				Count: 1,
			},
			wantErr: false,
		},
		{
			name: "empty name round trip",
			newscat: NewsCategoryListData15{
				Type: NewsBundle,
				Name: "",
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Encode the struct
			data, err := tt.newscat.MarshalBinary()
			if (err != nil) != tt.wantErr {
				t.Errorf("MarshalBinary() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			// Decode the bytes into a new struct
			result := &NewsCategoryListData15{}
			if err := result.UnmarshalBinary(data); (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalBinary() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			// Verify the round trip
			assert.Equal(t, tt.newscat.Type, result.Type)
			assert.Equal(t, tt.newscat.Name, result.Name)
			assert.Equal(t, tt.newscat.Count, result.Count)
		})
	}
}

func TestNewsCategoryListData15_UnmarshalBinary_Chunks(t *testing.T) {
	tests := []struct {
		name     string
		chunks   [][]byte
		wantType NewsItemType
		wantName string
	}{
		{
			name: "split across type boundary",
			chunks: [][]byte{
				{0x00},             // First byte of type
				{0x02},             // Second byte of type
				{0x00, 0x01},       // Count
				{0x03},             // Name length
				{0x66, 0x6f, 0x6f}, // Name: "foo"
			},
			wantType: 2,
			wantName: "foo",
		},
		{
			name: "split across name",
			chunks: [][]byte{
				{0x00, 0x02, 0x00, 0x01, 0x05}, // Type, count, name length: 5
				{0x68, 0x65},                   // "he"
				{0x6c, 0x6c, 0x6f},             // "llo"
			},
			wantType: 2,
			wantName: "hello",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The decoder takes a whole buffer: the chunks decode once joined.
			newscat := &NewsCategoryListData15{}
			require.NoError(t, newscat.UnmarshalBinary(bytes.Join(tt.chunks, nil)))
			assert.Equal(t, tt.wantType, newscat.Type)
			assert.Equal(t, tt.wantName, newscat.Name)
		})
	}
}

func TestNewsCategoryListData15_bytes(t *testing.T) {
	cat := NewsCategoryListData15{Type: NewsCategory, Count: 1, Name: "bar"}
	want := []byte{
		0x00, 0x03,
		0x00, 0x01,
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, // GUID
		0, 0, 0, 0, // add serial number
		0, 0, 0, 0, // delete serial number
		0x03, 'b', 'a', 'r',
	}
	got, err := cat.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, want, got)

	// A server's GUID and serial numbers are skipped.
	fromServer := bytes.Clone(want)
	for i := 4; i < 4+newsCategorySerialsLen; i++ {
		fromServer[i] = byte(i)
	}
	var back NewsCategoryListData15
	require.NoError(t, back.UnmarshalBinary(fromServer))
	assert.Equal(t, cat, back)
}

func TestNewsCategoryListData15_MarshalBinary_nameLimit(t *testing.T) {
	for _, typ := range []NewsItemType{NewsBundle, NewsCategory} {
		_, err := NewsCategoryListData15{Type: typ, Name: strings.Repeat("n", 255)}.MarshalBinary()
		require.NoError(t, err)
		_, err = NewsCategoryListData15{Type: typ, Name: strings.Repeat("n", 256)}.MarshalBinary()
		require.ErrorContains(t, err, "256 bytes exceeds the 255 byte limit")
	}
}

// A failed decode leaves the value as it was.
func TestNewsCategoryListData15_UnmarshalBinary_atomic(t *testing.T) {
	cat := NewsCategoryListData15{Type: NewsBundle, Count: 3, Name: "kept"}
	require.Error(t, cat.UnmarshalBinary([]byte{0x00, 0x03, 0x00, 0x01, 0x01}))
	assert.Equal(t, NewsCategoryListData15{Type: NewsBundle, Count: 3, Name: "kept"}, cat)
}
