package onepdf

import (
	"iter"
	"time"
)

// Info is the document information dictionary (ISO 32000-2 14.3.3): the
// classic title, author and dates. Newer files keep the same facts in XMP
// (see Document.XMP); this reads only /Info.
//
// Every method is safe on a nil *Info and then reports nothing, so
// doc.Info().Title() works for a file with no information dictionary.
type Info struct {
	dict *Dict
}

// Info returns the information dictionary the trailer's /Info names, or nil
// when the file has none (or it is not a dictionary).
func (d *Document) Info() *Info {
	if m := d.trailer.Dict("Info"); m != nil {
		return &Info{dict: m}
	}
	return nil
}

// Dict returns the underlying dictionary, or nil.
func (i *Info) Dict() *Dict {
	if i == nil {
		return nil
	}
	return i.dict
}

// Has reports whether the dictionary has a string or name value under key.
func (i *Info) Has(key string) bool {
	_, ok := i.text(key)
	return ok
}

// text reads an entry as a PDF text string (ISO 32000-2 7.9.2.2). Names read
// as their text too, because /Trapped is a name.
func (i *Info) text(key string) (string, bool) {
	if i == nil {
		return "", false
	}
	switch v := i.dict.Get(key).(type) {
	case String:
		return v.Text(), true
	case Name:
		return string(v), true
	}
	return "", false
}

// Get returns an entry as text, and whether it is present as a string or name.
// The empty string is a value: a title of "" is present.
func (i *Info) Get(key string) (string, bool) { return i.text(key) }

// Title is /Title, or "" when absent.
func (i *Info) Title() string { s, _ := i.text("Title"); return s }

// Author is /Author, or "" when absent.
func (i *Info) Author() string { s, _ := i.text("Author"); return s }

// Subject is /Subject, or "" when absent.
func (i *Info) Subject() string { s, _ := i.text("Subject"); return s }

// Keywords is /Keywords, or "" when absent.
func (i *Info) Keywords() string { s, _ := i.text("Keywords"); return s }

// Creator is /Creator, the program that made the original document, or "" when absent.
func (i *Info) Creator() string { s, _ := i.text("Creator"); return s }

// Producer is /Producer, the program that made the PDF, or "" when absent.
func (i *Info) Producer() string { s, _ := i.text("Producer"); return s }

// Trapped is /Trapped: "True", "False" or "Unknown", or "" when absent.
func (i *Info) Trapped() string { s, _ := i.text("Trapped"); return s }

// CreationDate is /CreationDate as a UTC instant; ok is false when it is
// absent or not a date ParseDate accepts.
func (i *Info) CreationDate() (t time.Time, ok bool) { return i.date("CreationDate") }

// ModDate is /ModDate as a UTC instant; ok is false when it is absent or not a
// date ParseDate accepts.
func (i *Info) ModDate() (t time.Time, ok bool) { return i.date("ModDate") }

func (i *Info) date(key string) (time.Time, bool) {
	if i == nil {
		return time.Time{}, false
	}
	s, ok := i.dict.Get(key).(String)
	if !ok {
		return time.Time{}, false
	}
	t, err := ParseDate(s.Text())
	return t, err == nil
}

// Entries iterates over every entry whose value is a string, in file order,
// with the value read as a PDF text string.
func (i *Info) Entries() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		if i == nil {
			return
		}
		for _, k := range i.dict.Keys() {
			if s, ok := i.dict.Get(k).(String); ok {
				if !yield(k, s.Text()) {
					return
				}
			}
		}
	}
}
