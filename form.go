package onepdf

import "iter"

// FieldKind is the type of an AcroForm field (ISO 32000-2 12.7.4).
type FieldKind int

// Field kinds. A field with no usable /FT, such as a node that only groups children, is FieldUnknown.
const (
	FieldUnknown FieldKind = iota
	FieldText
	FieldCheckBox
	FieldRadioButton
	FieldPushButton
	FieldComboBox
	FieldListBox
	FieldSignature
)

// Field flag bits (/Ff, ISO 32000-2 12.7.4.1 and the type tables).
const (
	FieldReadOnly    = 1 << 0
	FieldRequired    = 1 << 1
	FieldNoExport    = 1 << 2
	FieldMultiline   = 1 << 12
	FieldPassword    = 1 << 13
	FieldRadio       = 1 << 15 // a button that is a radio button
	FieldPushButtonF = 1 << 16 // a button that is a push button
	FieldCombo       = 1 << 17 // a choice that is a combo box
	FieldMultiSelect = 1 << 21
)

// FieldOption is one entry of a choice field's /Opt: the value stored and the text shown.
type FieldOption struct {
	// Export is the value written to /V when the option is chosen.
	Export string
	// Display is the text shown; it equals Export for a plain string entry.
	Display string
}

// AcroForm is the interactive form (ISO 32000-2 12.7.3) read as data. Filling
// is the editor's job; scripts in the form (/AA, /JS) are never run.
type AcroForm struct {
	doc    *Document
	dict   *Dict
	fields []*Field
	all    []*Field
	byName map[string]*Field
}

// Field is one node of the form's field tree. Attributes the specification
// makes inheritable (/FT, /Ff, /V, /DV, /Opt, /MaxLen) are already resolved
// through the ancestors.
type Field struct {
	dict     *Dict
	parent   *Field
	children []*Field
	widgets  []*Dict
	partial  string
	fullName string

	kind   FieldKind
	flags  int64
	v, dv  Object
	opt    *Array
	maxLen Opt[int]

	ftNameStore Name
	form        *AcroForm
}

// Dict returns the field dictionary.
func (f *Field) Dict() *Dict { return f.dict }

// Parent returns the enclosing field, or nil for a top-level field.
func (f *Field) Parent() *Field { return f.parent }

// Children returns the sub-fields: kid dictionaries that have a partial name. The slice is the
// field's own; do not modify it.
func (f *Field) Children() []*Field { return f.children }

// Widgets returns the widget annotations of the field: the unnamed kids, or the field's own
// dictionary when it is merged with its widget. The slice is the field's own; do not modify it.
func (f *Field) Widgets() []*Dict { return f.widgets }

// Name returns the partial name, /T as text; "" when the field has none.
func (f *Field) Name() string { return f.partial }

// FullName joins the partial names from the top with dots (ISO 32000-2 12.7.4.2).
func (f *Field) FullName() string { return f.fullName }

// Form returns the document's AcroForm, or nil when the catalog has none. A nil *AcroForm is safe
// to use: Fields, All, Terminal and Find report nothing, and every call that names a field, Fill
// included, returns an error that matches ErrForm (FormUnknownField) and changes nothing. So a
// program can write doc.Form().Fill(values) without checking for a form first and still learn
// that there was none.
// The field tree is read with an explicit stack; a /Kids loop or a node
// reached twice is read once, and at most Limits.MaxObjects fields are read.
func (d *Document) Form() *AcroForm {
	fd := d.Catalog().Dict("AcroForm")
	if fd == nil {
		return nil
	}
	f := &AcroForm{doc: d, dict: fd, byName: map[string]*Field{}}
	f.read()
	return f
}

func (f *AcroForm) read() {
	top := f.dict.Array("Fields")
	if top == nil {
		return
	}
	d := f.doc
	limit := d.limits.MaxObjects
	if limit <= 0 {
		limit = 1 << 30
	}
	visited := map[any]bool{}
	type frame struct {
		parent *Field
		kids   []*Dict
		i      int
	}
	collect := func(arr *Array, onlyNamed bool) (named []*Dict) {
		// Fields may share one list, so it is paid for each time it is gone
		// through, under a work budget.
		if d.charge(arr.Len()>>2) != nil {
			return nil
		}
		for i := 0; i < arr.Len(); i++ {
			if k, ok := arr.Get(i).(*Dict); ok && (!onlyNamed || k.Has("T")) {
				named = append(named, k)
			}
		}
		return named
	}
	stack := []frame{{nil, collect(top, false), 0}}
	count := 0
	for len(stack) > 0 {
		fr := &stack[len(stack)-1]
		if fr.i >= len(fr.kids) {
			stack = stack[:len(stack)-1]
			continue
		}
		dict := fr.kids[fr.i]
		fr.i++
		if visited[nodeID(dict)] {
			continue
		}
		visited[nodeID(dict)] = true
		if count++; count > limit {
			d.note(DiagError, -1, -1, "form has more fields than MaxObjects; the rest is ignored")
			return
		}
		fld := f.newField(dict, fr.parent)
		// A full name grows with the depth of its field.
		if d.charge(len(fld.fullName)>>6) != nil {
			return
		}
		if fr.parent == nil {
			f.fields = append(f.fields, fld)
		} else {
			fr.parent.children = append(fr.parent.children, fld)
		}
		f.all = append(f.all, fld)
		if _, dup := f.byName[fld.fullName]; !dup {
			f.byName[fld.fullName] = fld
		}
		var kidDicts []*Dict
		if kids := dict.Array("Kids"); kids != nil {
			kidDicts = collect(kids, true)
			if d.charge(kids.Len()>>2) != nil {
				return
			}
			for i := 0; i < kids.Len(); i++ {
				if k, ok := kids.Get(i).(*Dict); ok && !k.Has("T") {
					fld.widgets = append(fld.widgets, k)
				}
			}
		} else if t, _ := dict.Name("Subtype"); t == "Widget" {
			fld.widgets = []*Dict{dict}
		}
		if len(kidDicts) > 0 {
			stack = append(stack, frame{fld, kidDicts, 0})
		}
	}
}

func (f *AcroForm) newField(dict *Dict, parent *Field) *Field {
	fl := &Field{dict: dict, parent: parent, form: f}
	if s, ok := textOf(dict.Get("T")); ok {
		fl.partial = s
	}
	switch {
	case parent == nil || parent.fullName == "":
		fl.fullName = fl.partial
	case fl.partial == "":
		fl.fullName = parent.fullName
	default:
		fl.fullName = parent.fullName + "." + fl.partial
	}
	ft := FieldUnknown
	var ftName Name
	if parent != nil {
		fl.flags, fl.v, fl.dv, fl.opt, fl.maxLen = parent.flags, parent.v, parent.dv, parent.opt, parent.maxLen
		ftName = parent.ftName()
	}
	if n, ok := dict.Name("FT"); ok {
		ftName = n
	}
	if dict.Has("Ff") {
		fl.flags = dict.IntOr("Ff", 0)
	}
	if dict.Has("V") {
		fl.v = dict.Get("V")
	}
	if dict.Has("DV") {
		fl.dv = dict.Get("DV")
	}
	if a := dict.Array("Opt"); a != nil {
		fl.opt = a
	}
	if n, ok := dict.Get("MaxLen").(Int); ok && n >= 0 && n <= 1<<31-1 {
		fl.maxLen = Opt[int]{int(n), true}
	}
	switch ftName {
	case "Tx":
		ft = FieldText
	case "Btn":
		switch {
		case fl.flags&FieldPushButtonF != 0:
			ft = FieldPushButton
		case fl.flags&FieldRadio != 0:
			ft = FieldRadioButton
		default:
			ft = FieldCheckBox
		}
	case "Ch":
		if fl.flags&FieldCombo != 0 {
			ft = FieldComboBox
		} else {
			ft = FieldListBox
		}
	case "Sig":
		ft = FieldSignature
	}
	fl.kind = ft
	fl.ftNameStore = ftName
	return fl
}

func (fl *Field) ftName() Name { return fl.ftNameStore }

// Dict returns the /AcroForm dictionary.
func (f *AcroForm) Dict() *Dict { return f.dict }

// NeedAppearances reports /NeedAppearances: the file asks readers to rebuild field appearances.
func (f *AcroForm) NeedAppearances() bool { return f.dict.BoolOr("NeedAppearances", false) }

// SignatureFlags returns /SigFlags: bit 1 says the file has signatures, bit 2 that it is append-only.
func (f *AcroForm) SignatureFlags() int { return int(f.dict.IntOr("SigFlags", 0)) }

// HasXFA reports whether the form has an /XFA entry. The XFA data is never rendered or run.
func (f *AcroForm) HasXFA() bool {
	switch f.dict.Get("XFA").(type) {
	case *Stream, *Array:
		return true
	}
	return false
}

// XFA returns the XFA XML packets, concatenated in order when /XFA is an
// array of name and stream pairs; nil when the form has none. It is raw XML.
func (f *AcroForm) XFA() ([]byte, error) {
	switch v := f.dict.Get("XFA").(type) {
	case *Stream:
		return v.Decode()
	case *Array:
		var out []byte
		for i := 0; i < v.Len(); i++ {
			if s, ok := v.Get(i).(*Stream); ok {
				b, err := s.Decode()
				if err != nil {
					return out, err
				}
				if f.doc.limits.MaxDecodedStream > 0 && int64(len(out)+len(b)) > f.doc.limits.MaxDecodedStream {
					return out, limitErr("MaxDecodedStream", f.doc.limits.MaxDecodedStream)
				}
				out = append(out, b...)
			}
		}
		return out, nil
	}
	return nil, nil
}

// Fields returns the top-level fields; each holds its Children.
func (f *AcroForm) Fields() []*Field {
	if f == nil {
		return nil
	}
	return f.fields
}

// All iterates over every field, parents before their children, in tree order.
func (f *AcroForm) All() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if f == nil {
			return
		}
		for _, fl := range f.all {
			if !yield(fl) {
				return
			}
		}
	}
}

// Terminal iterates over the fields that have no sub-fields: the ones that hold values.
func (f *AcroForm) Terminal() iter.Seq[*Field] {
	return func(yield func(*Field) bool) {
		if f == nil {
			return
		}
		for _, fl := range f.all {
			if len(fl.children) == 0 && !yield(fl) {
				return
			}
		}
	}
}

// Find returns the field with the fully qualified name, or nil.
func (f *AcroForm) Find(fullName string) *Field {
	if f == nil {
		return nil
	}
	return f.byName[fullName]
}

// Kind returns the field's type.
func (fl *Field) Kind() FieldKind { return fl.kind }

// Flags returns the field flags (/Ff, inherited) as written.
func (fl *Field) Flags() int64 { return fl.flags }

// IsReadOnly reports whether the FieldReadOnly flag bit is set.
func (fl *Field) IsReadOnly() bool { return fl.flags&FieldReadOnly != 0 }

// IsRequired reports whether the FieldRequired flag bit is set.
func (fl *Field) IsRequired() bool { return fl.flags&FieldRequired != 0 }

// IsMultiline reports whether the FieldMultiline flag bit is set.
func (fl *Field) IsMultiline() bool { return fl.flags&FieldMultiline != 0 }

// IsPassword reports whether the FieldPassword flag bit is set.
func (fl *Field) IsPassword() bool { return fl.flags&FieldPassword != 0 }

// IsMultiSelect reports whether the FieldMultiSelect flag bit is set.
func (fl *Field) IsMultiSelect() bool { return fl.flags&FieldMultiSelect != 0 }

// IsSigned reports whether a signature field holds a signature (its /V is a dictionary).
func (fl *Field) IsSigned() bool {
	_, ok := fl.v.(*Dict)
	return fl.kind == FieldSignature && ok
}

// RawValue returns /V (inherited) as an object, references followed; nil when absent.
func (fl *Field) RawValue() Object { return fl.v }

// Value returns the field's value as text: a string, a name (a check box
// state), the text of a stream, or the first element of an array. ok is false
// when the field has no text value, as for a signature or a field with no /V.
func (fl *Field) Value() (string, bool) {
	vs := fl.Values()
	if len(vs) == 0 {
		return "", false
	}
	return vs[0], true
}

// Values returns every value of the field as text: one for a single value,
// all of them for a multi-select list box's array; none when there is no text value.
func (fl *Field) Values() []string { return fieldTexts(fl.v) }

// DefaultValue returns /DV (inherited) as text; ok is false when absent.
func (fl *Field) DefaultValue() (string, bool) {
	vs := fieldTexts(fl.dv)
	if len(vs) == 0 {
		return "", false
	}
	return vs[0], true
}

func fieldTexts(o Object) []string {
	switch v := o.(type) {
	case String:
		return []string{v.Text()}
	case Name:
		return []string{string(v)}
	case *Stream:
		b, _ := v.Decode()
		return []string{String(b).Text()}
	case *Array:
		var out []string
		for i := 0; i < v.Len() && i < 1<<16; i++ {
			if s, ok := textOf(v.Get(i)); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Options returns a choice field's /Opt entries (inherited). An entry is a
// string, or a two-string array of export value and display text; others are skipped.
func (fl *Field) Options() []FieldOption {
	if fl.opt == nil {
		return nil
	}
	var out []FieldOption
	for i := 0; i < fl.opt.Len() && i < 1<<16; i++ {
		switch e := fl.opt.Get(i).(type) {
		case String:
			out = append(out, FieldOption{e.Text(), e.Text()})
		case *Array:
			ex, ok1 := e.Get(0).(String)
			di, ok2 := e.Get(1).(String)
			if ok1 && ok2 {
				out = append(out, FieldOption{ex.Text(), di.Text()})
			}
		}
	}
	return out
}

// MaxLength returns /MaxLen (inherited); ok is false when absent.
func (fl *Field) MaxLength() (n int, ok bool) { return fl.maxLen.Value, fl.maxLen.Valid }
