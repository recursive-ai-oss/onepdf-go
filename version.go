package onepdf

import "strconv"

// Version is a PDF version such as 1.7 or 2.0 (ISO 32000-2 7.2.2). The zero
// Version means "none": a file without a usable header version, or no
// requirement. Versions compare with ==, and Less orders them.
type Version struct {
	Major, Minor int
}

// The versions the standards define.
var (
	PDF14 = Version{1, 4}
	PDF15 = Version{1, 5}
	PDF16 = Version{1, 6}
	PDF17 = Version{1, 7}
	PDF20 = Version{2, 0}
)

// ParseVersion reads "1.7" or "2.0": a single digit, a dot and a single digit,
// the form of a header or of the catalog's /Version name. Anything else is
// ErrArgument.
func ParseVersion(s string) (Version, error) {
	n, ok := parseVersion(s)
	if !ok {
		return Version{}, argErr("%q is not a PDF version such as 1.7", s)
	}
	return Version{n / 10, n % 10}, nil
}

// String returns "1.7", or "" for the zero Version.
func (v Version) String() string {
	if v == (Version{}) {
		return ""
	}
	return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor)
}

// Less reports whether v is an earlier version than w.
func (v Version) Less(w Version) bool {
	return v.Major < w.Major || v.Major == w.Major && v.Minor < w.Minor
}

// valid reports whether v can be written in a header: 0.0 to 9.9.
func (v Version) valid() bool { return v.Major >= 0 && v.Major <= 9 && v.Minor >= 0 && v.Minor <= 9 }

// versionOf reads a version string leniently: "" and malformed strings give the zero Version.
func versionOf(s string) Version {
	v, err := ParseVersion(s)
	if err != nil {
		return Version{}
	}
	return v
}
