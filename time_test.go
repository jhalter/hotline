package hotline

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNewFileTime_RoundTrip(t *testing.T) {
	// Truncate to seconds since the wire format has no sub-second precision.
	want := time.Date(2025, time.October, 27, 18, 11, 34, 0, time.Local)

	got := NewFileTime(want).Time()

	if !got.Equal(want) {
		t.Errorf("round trip = %v, want %v", got, want)
	}
}

// The original clients add the seconds to January 1 of the year field, so the year must be the
// one the seconds count from. With the file's own year, the sum overflows and shows as 2012.
func TestNewFileTime_YearField(t *testing.T) {
	tm := time.Date(2025, time.July, 10, 12, 0, 0, 0, time.Local)

	b := NewFileTime(tm)

	if year := binary.BigEndian.Uint16(b[0:2]); year != 1904 {
		t.Errorf("year field = %d, want 1904", year)
	}
}

// TestNewFileTime_SecondsSinceMacEpoch is the regression test for issue #166.
// Clients like Pitbull Pro ignore the year field and decode the 4-byte seconds
// field as a raw classic Mac OS timestamp (seconds since 1904-01-01). Encoding
// seconds-since-start-of-year instead made the value tiny, so those clients
// always rendered the year as 1904. Verify the seconds field decodes to the
// correct year when read as a Mac-epoch timestamp.
func TestNewFileTime_SecondsSinceMacEpoch(t *testing.T) {
	tm := time.Date(2025, time.July, 10, 12, 0, 0, 0, time.Local)

	b := NewFileTime(tm)
	seconds := binary.BigEndian.Uint32(b[4:8])

	decoded := macEpoch.Add(time.Duration(seconds) * time.Second)
	if decoded.Year() != 2025 {
		t.Errorf("Mac-epoch decode of seconds field = year %d, want 2025 (issue #166)", decoded.Year())
	}
	if !decoded.Equal(tm) {
		t.Errorf("Mac-epoch decode = %v, want %v", decoded, tm)
	}
}

func TestNewNewsTime_UsesSecondsSinceStartOfYear(t *testing.T) {
	want := time.Date(2026, time.August, 22, 18, 9, 55, 0, time.Local)

	encoded := NewNewsTime(want)
	seconds := binary.BigEndian.Uint32(encoded[4:8])
	if seconds >= 366*24*60*60 {
		t.Fatalf("news seconds field = %d, want a year-relative value", seconds)
	}
	if got := encoded.Time(); !got.Equal(want) {
		t.Errorf("news time round trip = %v, want %v", got, want)
	}
}

var sampleDate = time.Date(2026, time.March, 4, 5, 6, 7, 0, time.Local)

// TestFileTimeAndNewsTimeDiffer pins that the two formats encode the same date differently, so
// reading one as the other gives the wrong date.
func TestFileTimeAndNewsTimeDiffer(t *testing.T) {
	file, news := NewFileTime(sampleDate), NewNewsTime(sampleDate)
	assert.NotEqual(t, [8]byte(file), [8]byte(news))
	assert.True(t, file.Time().Equal(sampleDate))
	assert.True(t, news.Time().Equal(sampleDate))
	assert.False(t, FileTime(news).Time().Equal(sampleDate))
}
