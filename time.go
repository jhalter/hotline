package hotline

import (
	"encoding/binary"
	"time"
)

// A FileTime is a date in the format of a file's creation and modification dates: a year (2
// bytes), milliseconds (2 bytes, unused) and seconds since the classic Mac OS epoch (4 bytes).
//
// The seconds count from midnight, January 1, 1904, in local time, as on a classic Mac, so they
// overflow on 2040-02-06; the original protocol shares this limitation.
//
// The year is the one the seconds count from, always 1904, as Hotline Server 1.2.3 and 1.9.1 send
// it. The original clients add the seconds to January 1 of that year, so any other year gives a
// wrong date. Some clients (e.g. Pitbull Pro) ignore the year and read the seconds as a Mac
// timestamp, which is why file dates use this format rather than NewsTime's (see issue #166).
type FileTime [8]byte

// A NewsTime is a date in the format of a threaded news article: a year (2 bytes), milliseconds
// (2 bytes, unused) and seconds since the start of that year in local time (4 bytes), which is
// how classic Hotline clients read article dates.
type NewsTime [8]byte

// macEpoch is the classic Mac OS time epoch.
var macEpoch = time.Date(1904, time.January, 1, 0, 0, 0, 0, time.Local)

// NewFileTime encodes t as a FileTime.
func NewFileTime(t time.Time) (ft FileTime) {
	binary.BigEndian.PutUint16(ft[0:2], uint16(macEpoch.Year()))
	binary.BigEndian.PutUint32(ft[4:8], uint32(t.Sub(macEpoch).Seconds()))
	return ft
}

// Time decodes the date. It reads the seconds since the Mac epoch and ignores the year.
func (ft FileTime) Time() time.Time {
	seconds := binary.BigEndian.Uint32(ft[4:8])
	return macEpoch.Add(time.Duration(seconds) * time.Second)
}

// NewNewsTime encodes t as a NewsTime.
func NewNewsTime(t time.Time) (nt NewsTime) {
	local := t.In(time.Local)
	startOfYear := time.Date(local.Year(), time.January, 1, 0, 0, 0, 0, time.Local)

	binary.BigEndian.PutUint16(nt[0:2], uint16(local.Year()))
	binary.BigEndian.PutUint32(nt[4:8], uint32(local.Sub(startOfYear).Seconds()))
	return nt
}

// Time decodes the date.
func (nt NewsTime) Time() time.Time {
	year := binary.BigEndian.Uint16(nt[0:2])
	seconds := binary.BigEndian.Uint32(nt[4:8])
	startOfYear := time.Date(int(year), time.January, 1, 0, 0, 0, 0, time.Local)
	return startOfYear.Add(time.Duration(seconds) * time.Second)
}
