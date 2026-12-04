package onepdf

import (
	"context"
	"math"
	"strings"
)

// Appearance streams for filled fields. The interpreter's generator draws them in memory
// (interp_appearance_widget.go); this file stores them in /AP /N and applies the
// /NeedAppearances rule.

func formfillRound4(v float64) float64 { return math.RoundToEven(v*1e4) / 1e4 }

func (f *AcroForm) formfillInterp() *interp {
	return newInterp(f.doc, nil, nil, newInterpConfig(nil))
}

// formfillStore adds a generated appearance to the document and returns its reference. BBox and
// Matrix are rounded to four decimals like the generated content, and each font the appearance
// names becomes one indirect object (reused across the call through fonts).
func (f *AcroForm) formfillStore(s *Stream, fonts map[string]Ref) (Ref, error) {
	d := s.Dict()
	for _, key := range []string{"BBox", "Matrix"} {
		if a := d.Array(key); a != nil {
			r := NewArray()
			for i := 0; i < a.Len(); i++ {
				r.Append(Real(formfillRound4(a.Real(i, 0))))
			}
			d.set(key, r)
		}
	}
	if fd := d.Dict("Resources").Dict("Font"); fd != nil {
		for _, alias := range fd.Keys() {
			fnt, ok := fd.Raw(alias).(*Dict)
			if !ok {
				continue
			}
			if !fnt.ref.IsZero() {
				fd.set(alias, fnt.ref)
				continue
			}
			base, _ := fnt.Name("BaseFont")
			if r, ok := fonts[string(base)]; ok {
				fd.set(alias, r)
				continue
			}
			r, err := f.doc.AddObject(fnt)
			if err != nil {
				return Ref{}, err
			}
			fonts[string(base)] = r
			fd.set(alias, r)
		}
	}
	return f.doc.AddObject(s)
}

// formfillPutNormal stores ref as the widget's normal appearance, or as the state's stream when state is not "".
func formfillPutNormal(w *Dict, state string, ref Ref) error {
	ap := w.Dict("AP")
	if ap == nil {
		if err := w.Set("AP", NewDict()); err != nil {
			return err
		}
		ap = w.Dict("AP")
	}
	if state == "" {
		return ap.Set("N", ref)
	}
	n := ap.Dict("N")
	if n == nil {
		if err := ap.Set("N", NewDict()); err != nil {
			return err
		}
		n = ap.Dict("N")
	}
	return n.Set(state, ref)
}

func formfillCopyDict(d *Dict) *Dict {
	c := NewDict()
	for _, k := range d.Keys() {
		c.set(k, d.Raw(k))
	}
	return c
}

// formfillBuild draws the widget as a standalone appearance from its current state, with /AS read as state when given.
func (f *AcroForm) formfillBuild(in *interp, w *Dict, state string) *Stream {
	rect, ok := rectOfArray(w.Array("Rect"))
	if !ok {
		return nil
	}
	src := w
	if state != "" {
		src = formfillCopyDict(w)
		src.set("AS", Name(state))
	}
	s, _ := in.widgetAppearance(nil, src, rect)
	return s
}

// formfillRegenerate redraws every widget of a text, choice or push button field, and adds the missing
// on-state stream of a check box or radio widget. It returns how many widgets were stored.
func (f *AcroForm) formfillRegenerate(in *interp, fl *Field, fonts map[string]Ref) (int, error) {
	n := 0
	for _, w := range fl.widgets {
		switch fl.kind {
		case FieldText, FieldComboBox, FieldListBox, FieldPushButton:
			s := f.formfillBuild(in, w, "")
			if s == nil {
				continue
			}
			ref, err := f.formfillStore(s, fonts)
			if err != nil {
				return n, err
			}
			if err := formfillPutNormal(w, "", ref); err != nil {
				return n, err
			}
			n++
		case FieldCheckBox, FieldRadioButton:
			as, _ := w.Name("AS")
			if as == "" || as == "Off" || w.Dict("AP").Dict("N").Stream(string(as)) != nil {
				continue
			}
			s := f.formfillBuild(in, w, "")
			if s == nil {
				continue
			}
			ref, err := f.formfillStore(s, fonts)
			if err != nil {
				return n, err
			}
			if err := formfillPutNormal(w, string(as), ref); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// formfillAfterFill rebuilds the filled field's appearances and settles /NeedAppearances.
func (f *AcroForm) formfillAfterFill(fl *Field, cfg *fillConfig) error {
	if !cfg.generate {
		return nil
	}
	in := f.formfillInterp()
	fonts := map[string]Ref{}
	if _, err := f.formfillRegenerate(in, fl, fonts); err != nil {
		return err
	}
	return f.formfillSettle(in, fl, fonts)
}

// formfillWidgetHasAppearance reports whether the widget shows something without regeneration: a
// stream, or the stream of the state /AS names. A button that is off needs none, and a signature
// field has no generated appearance to wait for.
func formfillWidgetHasAppearance(fl *Field, w *Dict) bool {
	if fl.kind == FieldSignature {
		return true
	}
	n := w.Dict("AP").Get("N")
	switch v := n.(type) {
	case *Stream:
		return true
	case *Dict:
		as, _ := w.Name("AS")
		if v.Stream(string(as)) != nil {
			return true
		}
	}
	if fl.kind == FieldCheckBox || fl.kind == FieldRadioButton {
		as, _ := w.Name("AS")
		return as == "" || as == "Off"
	}
	return false
}

// formfillSettle clears /NeedAppearances once every widget has a normal appearance (ISO 32000-2
// 12.7.3). Text and choice fields other than skip are rebuilt first, so clearing the flag never makes
// an old appearance authoritative.
func (f *AcroForm) formfillSettle(in *interp, skip *Field, fonts map[string]Ref) error {
	if !f.NeedAppearances() {
		return nil
	}
	for _, fl := range f.all {
		if len(fl.children) > 0 {
			continue
		}
		for _, w := range fl.widgets {
			if !formfillWidgetHasAppearance(fl, w) {
				return nil
			}
		}
	}
	for _, fl := range f.all {
		if len(fl.children) > 0 || fl == skip || (fl.kind != FieldText && fl.kind != FieldComboBox && fl.kind != FieldListBox) {
			continue
		}
		if _, err := f.formfillRegenerate(in, fl, fonts); err != nil {
			return err
		}
	}
	return f.dict.Delete("NeedAppearances")
}

// GenerateMissingAppearances stores a generated normal appearance for every widget that has none
// and returns how many it stored. A check box or radio widget that is off needs none; signature
// fields get none. When every widget has an appearance afterwards, /NeedAppearances is cleared by
// the rule that fills follow. It needs a document opened with WithEditing.
func (f *AcroForm) GenerateMissingAppearances() (int, error) {
	return f.GenerateMissingAppearancesContext(context.Background())
}

// GenerateMissingAppearancesContext is GenerateMissingAppearances that stops
// with ctx.Err() when ctx is done, between widgets, returning how many it had stored.
func (f *AcroForm) GenerateMissingAppearancesContext(ctx context.Context) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := f.formfillEditable(); err != nil {
		return 0, err
	}
	in := f.formfillInterp()
	fonts := map[string]Ref{}
	count := 0
	for _, fl := range f.all {
		if len(fl.children) > 0 || fl.kind == FieldSignature || fl.kind == FieldUnknown {
			continue
		}
		for _, w := range fl.widgets {
			if formfillWidgetHasAppearance(fl, w) {
				continue
			}
			if err := ctx.Err(); err != nil {
				return count, err
			}
			state := ""
			if fl.kind == FieldCheckBox || fl.kind == FieldRadioButton {
				as, _ := w.Name("AS")
				state = string(as)
			}
			s := f.formfillBuild(in, w, state)
			if s == nil {
				continue
			}
			ref, err := f.formfillStore(s, fonts)
			if err != nil {
				return count, err
			}
			if err := formfillPutNormal(w, state, ref); err != nil {
				return count, err
			}
			count++
		}
	}
	return count, f.formfillSettle(in, nil, fonts)
}

// ---- styling --------------------------------------------------------------------------------------

// FieldColor is a colour for a field's background, border or text: gray, RGB or CMYK
// components in 0..1, or transparent.
type FieldColor struct {
	comps       []float64
	transparent bool
}

// FieldTransparent removes a background or border (/MK /BG, /BC). It is not a valid text colour.
func FieldTransparent() FieldColor { return FieldColor{transparent: true} }

// FieldGray is a DeviceGray colour.
func FieldGray(g float64) FieldColor { return FieldColor{comps: []float64{g}} }

// FieldRGB is a DeviceRGB colour.
func FieldRGB(r, g, b float64) FieldColor { return FieldColor{comps: []float64{r, g, b}} }

// FieldCMYK is a DeviceCMYK colour.
func FieldCMYK(c, m, y, k float64) FieldColor { return FieldColor{comps: []float64{c, m, y, k}} }

func (c FieldColor) array() *Array {
	a := NewArray()
	for _, v := range c.comps {
		a.Append(Real(formfillRound4(clampF(v, 0, 1))))
	}
	return a
}

// FieldStyle lists the appearance settings to change; a nil setting is left alone.
type FieldStyle struct {
	// Background is /MK /BG; FieldTransparent removes it.
	Background *FieldColor
	// BorderColor is /MK /BC; FieldTransparent removes it.
	BorderColor *FieldColor
	// TextColor replaces the colour operator of /DA. It must not be transparent.
	TextColor *FieldColor
	// FontSize is the /DA font size in points: 0 is automatic, at most 1000.
	FontSize *float64
}

// SetFieldAppearance restyles the field with the fully qualified name. See Field.SetAppearance.
func (f *AcroForm) SetFieldAppearance(name string, style FieldStyle) (int, error) {
	fl, err := f.formfillLeaf(name)
	if err != nil {
		return 0, err
	}
	return fl.SetAppearance(style)
}

// SetAppearance changes the settings given in style and rebuilds the stored normal appearance of
// every widget, so viewers show the change without /NeedAppearances. It returns how many widgets
// were rebuilt.
//
// Background and BorderColor write /MK /BG and /BC on each widget (a shared indirect /MK is copied
// first). FontSize and TextColor change the /DA string and keep its font; /DA is inheritable, so each
// terminal field in scope gets its own, built from the string it inherits. For a parent field every
// terminal field below it is changed, signature fields skipped; a signature field named directly is
// FormWrongType. Text, choice and push button widgets are redrawn; for check boxes and radio buttons
// every state in /AP /N is redrawn, replacing authored art. A font size outside 0..1000, or a
// transparent text colour, is ErrArgument and changes nothing.
func (fl *Field) SetAppearance(style FieldStyle) (int, error) {
	f := fl.form
	if err := f.formfillEditable(); err != nil {
		return 0, err
	}
	if style.FontSize != nil && (math.IsNaN(*style.FontSize) || *style.FontSize < 0 || *style.FontSize > 1000) {
		return 0, argErr("font size %v is outside 0..1000", *style.FontSize)
	}
	if style.TextColor != nil && (style.TextColor.transparent || len(style.TextColor.comps) == 0) {
		return 0, argErr("a text colour cannot be transparent")
	}
	for _, c := range []*FieldColor{style.Background, style.BorderColor, style.TextColor} {
		if c != nil && !c.transparent && len(c.comps) == 0 {
			return 0, argErr("empty colour")
		}
	}
	if fl.kind == FieldSignature && len(fl.children) == 0 {
		return 0, formErr(FormWrongType, fl.fullName, "a signature field has no styled appearance")
	}
	in := f.formfillInterp()
	fonts := map[string]Ref{}
	count := 0
	for _, t := range fl.formfillSubtree() {
		if len(t.children) > 0 || t.kind == FieldSignature || t.kind == FieldUnknown {
			continue
		}
		if err := t.formfillRestyle(style); err != nil {
			return count, err
		}
		for _, w := range t.widgets {
			ok, err := f.formfillRedraw(in, t, w, fonts)
			if err != nil {
				return count, err
			}
			if ok {
				count++
			}
		}
	}
	return count, nil
}

func (fl *Field) formfillRestyle(style FieldStyle) error {
	if style.FontSize != nil || style.TextColor != nil {
		da := fl.formfillInheritedDA()
		if err := fl.dict.Set("DA", String(formfillEditDA(da, style.FontSize, style.TextColor))); err != nil {
			return err
		}
		for _, w := range fl.widgets {
			if w != fl.dict && w.Has("DA") {
				own, _ := w.Text("DA")
				if err := w.Set("DA", String(formfillEditDA(string(own), style.FontSize, style.TextColor))); err != nil {
					return err
				}
			}
		}
	}
	if style.Background == nil && style.BorderColor == nil {
		return nil
	}
	for _, w := range fl.widgets {
		mk := w.Dict("MK")
		if mk == nil || w.Raw("MK") != Object(mk) {
			// absent, or shared (indirect): give this widget its own /MK
			own := NewDict()
			if mk != nil {
				own = formfillCopyDict(mk)
			}
			if err := w.Set("MK", own); err != nil {
				return err
			}
			mk = w.Dict("MK")
		}
		for _, e := range []struct {
			key string
			c   *FieldColor
		}{{"BG", style.Background}, {"BC", style.BorderColor}} {
			switch {
			case e.c == nil:
			case e.c.transparent:
				if err := mk.Delete(e.key); err != nil {
					return err
				}
			default:
				if err := mk.Set(e.key, e.c.array()); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// formfillInheritedDA reads /DA up the field chain, then the form's, as 12.7.4.3 makes it inheritable.
func (fl *Field) formfillInheritedDA() string {
	for n := fl; n != nil; n = n.parent {
		if s, ok := n.dict.Text("DA"); ok {
			return string(s)
		}
	}
	if s, ok := fl.form.dict.Text("DA"); ok {
		return string(s)
	}
	return ""
}

// formfillEditDA rewrites a default appearance string: the size operand of Tf and the colour
// operator change, everything else stays. A string with no font gets /Helv.
func formfillEditDA(da string, size *float64, color *FieldColor) string {
	var out []string
	var operands []string
	hasFont := false
	for _, tok := range strings.Fields(da) {
		switch tok {
		case "Tf":
			hasFont = true
			if size != nil && len(operands) >= 2 {
				operands[len(operands)-1] = canonNumber(*size)
			}
			out = append(append(out, operands...), tok)
			operands = nil
		case "g", "rg", "k":
			if color == nil {
				out = append(append(out, operands...), tok)
			}
			operands = nil
		default:
			if len(tok) > 0 && (tok[0] == '/' || tok[0] == '-' || tok[0] == '.' || (tok[0] >= '0' && tok[0] <= '9')) {
				operands = append(operands, tok)
			} else {
				out = append(append(out, operands...), tok)
				operands = nil
			}
		}
	}
	out = append(out, operands...)
	if !hasFont {
		sz := 0.0
		if size != nil {
			sz = *size
		}
		out = append([]string{"/Helv", canonNumber(sz), "Tf"}, out...)
	}
	if color != nil {
		for _, v := range color.comps {
			out = append(out, canonNumber(formfillRound4(clampF(v, 0, 1))))
		}
		out = append(out, map[int]string{1: "g", 3: "rg", 4: "k"}[len(color.comps)])
	}
	return strings.Join(out, " ")
}

// formfillRedraw rebuilds one widget after a restyle. Text, choice and push button widgets get a
// new /N stream; check box and radio widgets get every state of /N redrawn.
func (f *AcroForm) formfillRedraw(in *interp, fl *Field, w *Dict, fonts map[string]Ref) (bool, error) {
	switch fl.kind {
	case FieldCheckBox, FieldRadioButton:
		n := w.Dict("AP").Dict("N")
		if n == nil {
			return false, nil
		}
		did := false
		for _, st := range n.Keys() {
			s := f.formfillBuild(in, w, st)
			if s == nil {
				continue
			}
			ref, err := f.formfillStore(s, fonts)
			if err != nil {
				return did, err
			}
			if err := formfillPutNormal(w, st, ref); err != nil {
				return did, err
			}
			did = true
		}
		return did, nil
	}
	s := f.formfillBuild(in, w, "")
	if s == nil {
		return false, nil
	}
	ref, err := f.formfillStore(s, fonts)
	if err != nil {
		return false, err
	}
	return true, formfillPutNormal(w, "", ref)
}
