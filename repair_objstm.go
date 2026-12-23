package onepdf

import "recursiveai.org/go/onepdf/internal/lex"

// readObjStmHeader reads the "number offset" pairs at the start of a decoded
// object stream (ISO 32000-2 7.5.7). /N and /First are trusted when they fit
// the data and the header; otherwise the header is salvaged: the leading run
// of integer pairs is the header (at most /N pairs when /N is sane) and
// /First is where that run ends. A header that holds fewer pairs than /N
// keeps the pairs it has, and the stream's other objects read as null.
func (d *Document) readObjStmHeader(container int, data []byte, n, first int64) (*objStream, error) {
	nOK := n >= 0 && n <= int64(len(data))/3+1
	fOK := first >= 0 && first <= int64(len(data))
	if nOK {
		if lim := d.limits.MaxObjects; lim > 0 && n > int64(lim) {
			return nil, limitErr("MaxObjects", int64(lim))
		}
	}
	maxPairs := int64(len(data))/3 + 1
	if nOK {
		maxPairs = n
	}
	if lim := int64(d.limits.MaxObjects); lim > 0 && maxPairs > lim {
		maxPairs = lim
	}
	if d.meter().Spent() {
		return nil, errSpent
	}
	os := &objStream{data: data}
	lx := lex.New(data)
	end := 0
	for int64(len(os.nums)) < maxPairs {
		a, b := lx.Next(), lx.Next()
		if a.Kind != lex.Int || b.Kind != lex.Int || a.Int < 0 || b.Int < 0 || a.Int > 1<<31-1 || b.Int > int64(len(data)) {
			break
		}
		os.nums = append(os.nums, int(a.Int))
		os.offs = append(os.offs, int(b.Int))
		end = lx.Pos()
	}
	// The header is read again each time the stream is not held.
	if err := d.charge(parseSteps*len(os.nums) + end>>stepShift); err != nil {
		return nil, err
	}
	if nOK && fOK && first >= int64(end) {
		os.first = int(first)
		if int64(len(os.nums)) < n {
			if err := d.warn(container, -1, "the header of object stream %d holds %d of its %d entries", container, len(os.nums), n); err != nil {
				return nil, err
			}
		}
		return os, nil
	}
	if err := d.warn(container, -1, "object stream %d has an invalid /N or /First; the header was salvaged", container); err != nil {
		return nil, err
	}
	os.first = end
	return os, nil
}
