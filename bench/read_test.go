package bench

import (
	"fmt"
	"io"
	"strings"
	"testing"

	ledo "github.com/dslipak/pdf"
	"github.com/ledongthuc/pdf"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/bench/internal/gen"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/text"
)

// ---- open + page count ----

func countWhy(err error, n int) string {
	if err != nil {
		return err.Error()
	}
	return fmt.Sprintf("page count %d", n)
}

func BenchmarkOpen(b *testing.B) {
	for _, c := range []struct {
		name  string
		pages int
	}{{"small", 1}, {"pages1000", 1000}, {"broken", 3}} {
		data := input(b, c.name+".pdf")
		b.Run(c.name+"/onepdf", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				d, err := onepdf.OpenBytes(data)
				must(b, err)
				if n := d.PageCount(); n != c.pages {
					b.Fatalf("%d pages, want %d", n, c.pages)
				}
			}
		})
		b.Run(c.name+"/pdfcpu", func(b *testing.B) {
			n, err := api.PageCount(ctx(), rd(data), pdfcpuConf())
			if err != nil || n != c.pages {
				na(b, "pdfcpu cannot open it or counts differently: "+countWhy(err, n))
			}
			b.ReportAllocs()
			for b.Loop() {
				if n, err := api.PageCount(ctx(), rd(data), pdfcpuConf()); err != nil || n != c.pages {
					b.Fatal(err, n)
				}
			}
		})
		for _, impl := range []struct {
			name string
			open func() (int, error)
		}{
			{"ledongthuc", func() (int, error) {
				r, err := pdf.NewReader(rd(data), int64(len(data)))
				if err != nil {
					return 0, err
				}
				return r.NumPage(), nil
			}},
			{"dslipak", func() (int, error) {
				r, err := ledo.NewReader(rd(data), int64(len(data)))
				if err != nil {
					return 0, err
				}
				return r.NumPage(), nil
			}},
		} {
			b.Run(c.name+"/"+impl.name, func(b *testing.B) {
				if n, err := impl.open(); err != nil || n != c.pages {
					na(b, "cannot open it or counts differently: "+countWhy(err, n))
				}
				b.ReportAllocs()
				for b.Loop() {
					if n, err := impl.open(); err != nil || n != c.pages {
						b.Fatal(err, n)
					}
				}
			})
		}
	}
}

// ---- validate / read every object ----

func onepdfReadAll(data []byte) (objects, streams int, err error) {
	d, err := onepdf.OpenBytes(data)
	if err != nil {
		return 0, 0, err
	}
	for n := 1; n <= d.ObjectCount(); n++ {
		o, err := d.Object(n)
		if err != nil {
			return 0, 0, err
		}
		objects++
		if s, ok := o.(*onepdf.Stream); ok {
			if _, err := s.Decode(); err != nil {
				return 0, 0, err
			}
			streams++
		}
	}
	return objects, streams, nil
}

func BenchmarkValidateAll(b *testing.B) {
	for _, c := range []struct {
		name    string
		streams int
	}{{"text300", 300}, {"pages1000", 1000}} {
		data := input(b, c.name+".pdf")
		b.Run(c.name+"/onepdf", func(b *testing.B) {
			o, s, err := onepdfReadAll(data)
			must(b, err)
			if o < 2*c.streams || s != c.streams {
				b.Fatalf("read %d objects, %d streams", o, s)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := onepdfReadAll(data); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(c.name+"/pdfcpu", func(b *testing.B) {
			if err := api.Validate(ctx(), rd(data), pdfcpuConf(), nil); err != nil {
				na(b, "pdfcpu rejects the file: "+err.Error())
			}
			b.ReportAllocs()
			for b.Loop() {
				if err := api.Validate(ctx(), rd(data), pdfcpuConf(), nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// ---- text extraction ----

func expectedText(name string) string {
	var all []string
	switch name {
	case "text300", "aes256":
		for _, p := range gen.TextDoc(300, 40, 4).Words {
			all = append(all, p...)
		}
	case "cjk":
		_, pages := gen.CJK(100, 40, 5)
		for _, p := range pages {
			all = append(all, p...)
		}
	default:
		panic(name)
	}
	return squashAll(all)
}

func onepdfText(data []byte, parallel int) (string, int, error) {
	d, err := onepdf.OpenBytes(data)
	if err != nil {
		return "", 0, err
	}
	pages, err := text.Extract(d, text.WithParallelism(parallel))
	if err != nil {
		return "", 0, err
	}
	var sb strings.Builder
	for _, p := range pages {
		sb.WriteString(p.Text())
		sb.WriteByte('\n')
	}
	return sb.String(), len(pages), nil
}

// onepdfContentText is the document's plain text in content order, the way a
// caller who wants only text asks for it.
func onepdfContentText(data []byte, parallel int) (string, int, error) {
	d, err := onepdf.OpenBytes(data)
	if err != nil {
		return "", 0, err
	}
	s, err := text.Plain(d, text.WithMode(text.ContentOrder), text.WithParallelism(parallel))
	return s, d.PageCount(), err
}

func ledongthucText(data []byte, pw bool) (string, error) {
	var r *pdf.Reader
	var err error
	if pw {
		r, err = pdf.NewReaderEncrypted(rd(data), int64(len(data)), func() string { return "" })
	} else {
		r, err = pdf.NewReader(rd(data), int64(len(data)))
	}
	if err != nil {
		return "", err
	}
	rr, err := r.GetPlainText()
	if err != nil {
		return "", err
	}
	out, err := io.ReadAll(rr)
	return string(out), err
}

func dslipakText(data []byte, pw bool) (string, error) {
	var r *ledo.Reader
	var err error
	if pw {
		r, err = ledo.NewReaderEncrypted(rd(data), int64(len(data)), func() string { return "" })
	} else {
		r, err = ledo.NewReader(rd(data), int64(len(data)))
	}
	if err != nil {
		return "", err
	}
	rr, err := r.GetPlainText()
	if err != nil {
		return "", err
	}
	out, err := io.ReadAll(rr)
	return string(out), err
}

func BenchmarkText(b *testing.B) {
	// text300-content is the same file read as plain text in content order,
	// which does the work the competitors do (no reading-order analysis).
	for _, name := range []string{"text300", "text300-content", "cjk", "aes256"} {
		file := strings.TrimSuffix(name, "-content")
		data := input(b, file+".pdf")
		want := expectedText(file)
		enc := name == "aes256"
		onepdfFn := onepdfText
		if name != file {
			onepdfFn = onepdfContentText
		}
		b.Run(name+"/onepdf", func(b *testing.B) {
			got, _, err := onepdfFn(data, 1)
			must(b, err)
			if squash(got) != want {
				b.Fatalf("text differs: similarity %.4f", similar(want, squash(got)))
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := onepdfFn(data, 1); err != nil {
					b.Fatal(err)
				}
			}
		})
		for _, impl := range []struct {
			name string
			fn   func([]byte, bool) (string, error)
		}{{"ledongthuc", ledongthucText}, {"dslipak", dslipakText}} {
			b.Run(name+"/"+impl.name, func(b *testing.B) {
				got, err := impl.fn(data, enc)
				if err != nil {
					na(b, "extraction fails: "+err.Error())
				}
				// A competitor is timed only when it produces (nearly) the same characters.
				if s := similar(want, squash(got)); s < 0.99 {
					na(b, fmt.Sprintf("extracted text differs from the truth (similarity %.4f)", s))
				}
				b.ReportAllocs()
				for b.Loop() {
					if _, err := impl.fn(data, enc); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

// ---- words with positions, whole-document parallel extraction ----

func onepdfWords(data []byte) (words int, err error) {
	d, err := onepdf.OpenBytes(data)
	if err != nil {
		return 0, err
	}
	pages, err := text.Extract(d, text.WithParallelism(1))
	if err != nil {
		return 0, err
	}
	for _, p := range pages {
		for w := range p.Words() {
			if w.Bounds.X1 <= w.Bounds.X0 {
				return 0, io.ErrUnexpectedEOF
			}
			words++
		}
	}
	return words, nil
}

func BenchmarkWords(b *testing.B) {
	data := input(b, "text300.pdf")
	var want int
	for _, p := range gen.TextDoc(300, 40, 4).Words {
		want += len(p)
	}
	b.Run("text300/onepdf", func(b *testing.B) {
		w, err := onepdfWords(data)
		must(b, err)
		if w != want {
			b.Fatalf("%d words, want %d", w, want)
		}
		b.ReportAllocs()
		for b.Loop() {
			if _, err := onepdfWords(data); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("text300/ledongthuc", func(b *testing.B) {
		na(b, "no word segmentation: it returns text runs, not words with bounds")
	})
}

func BenchmarkTextParallel(b *testing.B) {
	data := input(b, "text300.pdf")
	want := expectedText("text300")
	p := par()
	b.Run("text300/onepdf", func(b *testing.B) {
		got, n, err := onepdfText(data, p)
		must(b, err)
		if n != 300 || squash(got) != want {
			b.Fatalf("pages %d, similarity %.4f", n, similar(want, squash(got)))
		}
		b.ReportAllocs()
		for b.Loop() {
			if _, _, err := onepdfText(data, p); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(p), "workers")
	})
}

// ---- interpretation into a display list ----

func BenchmarkInterpret(b *testing.B) {
	for _, c := range []struct {
		name string
		min  int
	}{{"vector", 5000}, {"textpage", 70}} {
		data := input(b, c.name+".pdf")
		b.Run(c.name+"/onepdf", func(b *testing.B) {
			d, err := onepdf.OpenBytes(data)
			must(b, err)
			p, err := d.Page(0)
			must(b, err)
			l, err := p.InterpretToList()
			must(b, err)
			if l.Len() < c.min {
				b.Fatalf("display list has %d items, want at least %d", l.Len(), c.min)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := p.InterpretToList(); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(c.name+"/onepdf-nolist", func(b *testing.B) {
			// The interpreter alone, into a device that records nothing.
			d, err := onepdf.OpenBytes(data)
			must(b, err)
			p, err := d.Page(0)
			must(b, err)
			b.ReportAllocs()
			for b.Loop() {
				if err := p.Interpret(device.Base{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// ---- metadata: Info, XMP and the page count ----

// metaRead is what a caller does to show a document's properties: the page
// count, the Info title and author, and the XMP title and first creator.
type metaRead struct {
	pages                         int
	title, author, xmpTitle, xmpC string
}

func onepdfMeta(data []byte) (metaRead, error) {
	d, err := onepdf.OpenBytes(data)
	if err != nil {
		return metaRead{}, err
	}
	m := metaRead{pages: d.PageCount()}
	info := d.Info()
	m.title, m.author = info.Title(), info.Author()
	if x := d.XMP(); x != nil {
		m.xmpTitle = x.Title
		if len(x.Creators) > 0 {
			m.xmpC = x.Creators[0]
		}
	}
	return m, nil
}

// pdfcpuMeta uses pdfcpu's documented information API (PDFInfo: Info
// dictionary and page count) and its metadata extraction, which hands each XMP
// packet to a callback. pdfcpu does not parse the packet, so the title and
// creator are cut out of the XML text.
func pdfcpuMeta(data []byte) (metaRead, error) {
	info, err := api.PDFInfo(ctx(), rd(data), "metadata.pdf", nil, false, pdfcpuConf())
	if err != nil {
		return metaRead{}, err
	}
	m := metaRead{pages: info.PageCount, title: info.Title, author: info.Author}
	err = api.ExtractMetadata(ctx(), rd(data), func(md pdfcpu.Metadata) error {
		bs, err := io.ReadAll(md)
		if err != nil {
			return err
		}
		x := string(bs)
		m.xmpTitle = between(x, `xml:lang="x-default">`, "</rdf:li>")
		m.xmpC = between(x, "<dc:creator><rdf:Seq><rdf:li>", "</rdf:li>")
		return nil
	}, pdfcpuConf())
	return m, err
}

func between(s, a, z string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i+len(a):]
	if j := strings.Index(s, z); j >= 0 {
		return s[:j]
	}
	return ""
}

func BenchmarkMetadata(b *testing.B) {
	data := input(b, "metadata.pdf")
	want := metaRead{300, gen.MetaTitle, gen.MetaAuthor, gen.MetaTitle, gen.MetaAuthor}
	b.Run("text300/onepdf", func(b *testing.B) {
		got, err := onepdfMeta(data)
		must(b, err)
		if got != want {
			b.Fatalf("metadata differs: %+v", got)
		}
		b.ReportAllocs()
		for b.Loop() {
			if _, err := onepdfMeta(data); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("text300/pdfcpu", func(b *testing.B) {
		got, err := pdfcpuMeta(data)
		if err != nil || got != want {
			na(b, fmt.Sprintf("pdfcpu reads %+v (%v)", got, err))
		}
		b.ReportAllocs()
		for b.Loop() {
			if _, err := pdfcpuMeta(data); err != nil {
				b.Fatal(err)
			}
		}
	})
}
