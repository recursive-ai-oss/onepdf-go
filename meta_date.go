package onepdf

import (
	"errors"
	"time"
)

// ErrDate is returned by ParseDate for text that is not a PDF date.
var ErrDate = errors.New("onepdf: not a PDF date")

// ParseDate reads a PDF date string, "D:YYYYMMDDHHmmSS+HH'mm'" (ISO 32000-2
// 7.9.4), and returns the instant in UTC.
//
// Leniency, in the way readers treat real files: leading white space and a
// missing "D:" prefix are accepted; every field after the year may be
// missing and then takes its lowest value (month and day 1, the rest 0);
// text after a valid date is ignored; a missing zone means UTC. The zone is Z,
// or + or - with hours, optionally followed by an apostrophe and minutes with
// or without a closing apostrophe, or four digits without apostrophes.
// A second of 60 (a leap second) reads as 59. Anything out of range (month 13,
// 30 February, hour 24, minute 60, second 61, an offset beyond 23:59) fails
// with ErrDate.
func ParseDate(s string) (time.Time, error) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	if i+1 < len(s) && s[i] == 'D' && s[i+1] == ':' {
		i += 2
	}
	num := func(n int) (int, bool) {
		if i+n > len(s) {
			return 0, false
		}
		v := 0
		for k := 0; k < n; k++ {
			c := s[i+k]
			if c < '0' || c > '9' {
				return 0, false
			}
			v = v*10 + int(c-'0')
		}
		i += n
		return v, true
	}
	year, ok := num(4)
	if !ok {
		return time.Time{}, ErrDate
	}
	f := [5]int{1, 1, 0, 0, 0} // month, day, hour, minute, second
	widths := [5]int{2, 2, 2, 2, 2}
	for k := range f {
		v, ok := num(widths[k])
		if !ok {
			break
		}
		f[k] = v
	}
	month, day, hour, minute, sec := f[0], f[1], f[2], f[3], f[4]
	if sec == 60 {
		sec = 59
	}
	if month < 1 || month > 12 || day < 1 || day > daysIn(year, month) || hour > 23 || minute > 59 || sec > 59 {
		return time.Time{}, ErrDate
	}
	offset := 0 // seconds east of UTC
	if i < len(s) {
		switch s[i] {
		case 'Z', 'z':
		case '+', '-':
			sign := 1
			if s[i] == '-' {
				sign = -1
			}
			i++
			oh, ok := num(2)
			if !ok || oh > 23 {
				return time.Time{}, ErrDate
			}
			om := 0
			if i < len(s) && s[i] == '\'' {
				i++
			}
			if i < len(s) && s[i] >= '0' && s[i] <= '9' {
				v, ok := num(2)
				if !ok || v > 59 {
					return time.Time{}, ErrDate
				}
				om = v
			}
			offset = sign * (oh*3600 + om*60)
		}
	}
	t := time.Date(year, time.Month(month), day, hour, minute, sec, 0, time.UTC)
	return t.Add(-time.Duration(offset) * time.Second), nil
}

func daysIn(year, month int) int {
	switch month {
	case 2:
		if year%4 == 0 && (year%100 != 0 || year%400 == 0) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}
