package onepdf

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Filling form fields (ISO 32000-2 12.7.4). Values are written to a document opened with
// WithEditing and saved with Save or SaveIncremental. Field scripts (/AA, /JS) are data:
// they never run, and values are stored exactly as given.

// ErrForm is matched by every FormError: a value or name the form cannot take. A FormError
// also matches ErrArgument.
var ErrForm = errors.New("onepdf: form value rejected")

// FormReason says why a form call was refused.
type FormReason int

// The reasons a form call is refused. A refused call changes nothing.
const (
	// FormUnknownField: no field has that fully qualified name.
	FormUnknownField FormReason = iota + 1
	// FormWrongType: the call does not fit the field (a check for a text field, a value for a push button or signature).
	FormWrongType
	// FormReadOnly: the field has the read-only flag; WithFillOverrideReadOnly fills it anyway.
	FormReadOnly
	// FormNotInOptions: the value is not in /Opt (combo and list boxes), or not an on-state of the widgets (check boxes and radio buttons).
	FormNotInOptions
	// FormTooLong: a text value is longer than /MaxLen code points; WithFillTruncate cuts it instead.
	FormTooLong
	// FormNotMultiSelect: several values for a field that is not a multi-select list box.
	FormNotMultiSelect
	// FormNotTerminal: the field has child fields; fill the leaves.
	FormNotTerminal
	// FormInvalidName: a new partial name that is empty or contains a period.
	FormInvalidName
	// FormNameInUse: renaming would give a field the full name of a field outside the renamed subtree.
	FormNameInUse
)

// String returns the reason's name without the Form prefix, such as "NotInOptions".
func (r FormReason) String() string {
	names := [...]string{"", "UnknownField", "WrongType", "ReadOnly", "NotInOptions", "TooLong", "NotMultiSelect", "NotTerminal", "InvalidName", "NameInUse"}
	if r > 0 && int(r) < len(names) {
		return names[r]
	}
	return fmt.Sprintf("FormReason(%d)", int(r))
}

// FormError is the error of every refused form call. It matches ErrForm and ErrArgument.
type FormError struct {
	// Reason says why the call was refused.
	Reason FormReason
	// Field is the fully qualified name the call was about.
	Field string
	// Message describes the refusal.
	Message string
}

// Error returns the failure message, naming the field when one is involved.
func (e *FormError) Error() string {
	return "onepdf: form field " + fmt.Sprintf("%q", e.Field) + ": " + e.Reason.String() + ": " + e.Message
}

// Is reports a match with ErrForm and ErrArgument.
func (e *FormError) Is(target error) bool { return target == ErrForm || target == ErrArgument }

func formErr(r FormReason, field, format string, args ...any) error {
	return &FormError{Reason: r, Field: field, Message: sprintf(format, args...)}
}

type fillConfig struct {
	generate, override, truncate bool
}

// FillOption changes how a fill, reset or clear call behaves.
type FillOption interface {
	applyFill(*fillConfig)
}

type fillOpt func(*fillConfig)

func (f fillOpt) applyFill(c *fillConfig) { f(c) }

// WithFillAppearances says whether the call generates appearance streams for the widgets it
// fills (the default, true). With false it changes only /V and /AS: no appearance streams are
// generated and /NeedAppearances is left as it is.
func WithFillAppearances(on bool) FillOption { return fillOpt(func(c *fillConfig) { c.generate = on }) }

// WithFillOverrideReadOnly fills a field that has the read-only flag.
func WithFillOverrideReadOnly() FillOption { return fillOpt(func(c *fillConfig) { c.override = true }) }

// WithFillTruncate cuts a text value to its first /MaxLen code points instead of refusing it.
func WithFillTruncate() FillOption { return fillOpt(func(c *fillConfig) { c.truncate = true }) }

func newFillConfig(opts []FillOption) *fillConfig {
	c := &fillConfig{generate: true}
	for _, o := range opts {
		if o != nil {
			o.applyFill(c)
		}
	}
	return c
}

// ---- looking up -----------------------------------------------------------------------------------

func (f *AcroForm) formfillEditable() error { return f.doc.editCheck(f.doc.newest) }

// formfillLeaf finds a field by full name for a call that changes its value.
func (f *AcroForm) formfillLeaf(name string) (*Field, error) {
	var fl *Field
	if f != nil {
		fl = f.byName[name]
	}
	if fl == nil {
		return nil, formErr(FormUnknownField, name, "no field has this name")
	}
	return fl, nil
}

// formfillCheckField runs the checks every value change shares, in a fixed order: editable,
// terminal, kind, read-only.
func (fl *Field) formfillCheckField(cfg *fillConfig, kinds ...FieldKind) error {
	if err := fl.form.formfillEditable(); err != nil {
		return err
	}
	if len(fl.children) > 0 {
		return formErr(FormNotTerminal, fl.fullName, "the field has child fields")
	}
	if !slices.Contains(kinds, fl.kind) {
		return formErr(FormWrongType, fl.fullName, "the call does not fit a %s field", fl.kindName())
	}
	if fl.IsReadOnly() && !cfg.override {
		return formErr(FormReadOnly, fl.fullName, "the field is read-only")
	}
	return nil
}

func (fl *Field) kindName() string {
	switch fl.kind {
	case FieldText:
		return "text"
	case FieldCheckBox:
		return "check box"
	case FieldRadioButton:
		return "radio button"
	case FieldPushButton:
		return "push button"
	case FieldComboBox:
		return "combo box"
	case FieldListBox:
		return "list box"
	case FieldSignature:
		return "signature"
	}
	return "field of unknown type"
}

var formfillValueKinds = []FieldKind{FieldText, FieldCheckBox, FieldRadioButton, FieldComboBox, FieldListBox}

// ---- form-level entry points ----------------------------------------------------------------------

// SetValue fills the field with the fully qualified name. See Field.SetValue.
func (f *AcroForm) SetValue(name, value string, opts ...FillOption) error {
	fl, err := f.formfillLeaf(name)
	if err != nil {
		return err
	}
	return fl.SetValue(value, opts...)
}

// SetValues fills the field with the fully qualified name. See Field.SetValues.
func (f *AcroForm) SetValues(name string, values []string, opts ...FillOption) error {
	fl, err := f.formfillLeaf(name)
	if err != nil {
		return err
	}
	return fl.SetValues(values, opts...)
}

// SetChecked checks or clears the check box or radio group with the fully qualified name.
func (f *AcroForm) SetChecked(name string, on bool, opts ...FillOption) error {
	fl, err := f.formfillLeaf(name)
	if err != nil {
		return err
	}
	return fl.SetChecked(on, opts...)
}

// Clear removes the value of the field with the fully qualified name. See Field.Clear.
func (f *AcroForm) Clear(name string, opts ...FillOption) error {
	fl, err := f.formfillLeaf(name)
	if err != nil {
		return err
	}
	return fl.Clear(opts...)
}

// Fill sets many fields at once, the happy path of the form API. Each key is a fully qualified
// field name; each value is a string (SetValue), a bool (SetChecked), a []string (SetValues) or
// nil (Clear). Fields are filled in name order, so the result is the same on every run. A field
// that is refused is skipped and its error joined into the result; the others are still filled.
// On the nil form that Document.Form returns for a file without one, every name is refused and
// the result matches ErrForm; an empty map returns nil.
func (f *AcroForm) Fill(values map[string]any, opts ...FillOption) error {
	return f.FillContext(context.Background(), values, opts...)
}

// FillContext is Fill that stops with ctx.Err() when ctx is done, between fields; fields filled
// before then stay filled.
func (f *AcroForm) FillContext(ctx context.Context, values map[string]any, opts ...FillOption) error {
	if ctx == nil {
		ctx = context.Background()
	}
	names := make([]string, 0, len(values))
	for k := range values {
		names = append(names, k)
	}
	sort.Strings(names)
	var errs []error
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		var err error
		switch v := values[name].(type) {
		case nil:
			err = f.Clear(name, opts...)
		case string:
			err = f.SetValue(name, v, opts...)
		case bool:
			err = f.SetChecked(name, v, opts...)
		case []string:
			err = f.SetValues(name, v, opts...)
		default:
			err = formErr(FormWrongType, name, "a %T is not a field value", v)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Reset sets the field with the fully qualified name back to its default. See Field.Reset.
func (f *AcroForm) Reset(name string, opts ...FillOption) error {
	fl, err := f.formfillLeaf(name)
	if err != nil {
		return err
	}
	return fl.Reset(opts...)
}

// ResetAll resets every terminal field and returns how many it reset. Read-only fields are
// skipped unless WithFillOverrideReadOnly is given; push buttons and signature fields are always skipped.
func (f *AcroForm) ResetAll(opts ...FillOption) (int, error) {
	return f.ResetAllContext(context.Background(), opts...)
}

// ResetAllContext is ResetAll that stops with ctx.Err() when ctx is done, between
// fields, returning how many it had reset.
func (f *AcroForm) ResetAllContext(ctx context.Context, opts ...FillOption) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if f == nil {
		return 0, nil
	}
	if err := f.formfillEditable(); err != nil {
		return 0, err
	}
	n := 0
	for _, fl := range f.all {
		if len(fl.children) > 0 || !slices.Contains(formfillValueKinds, fl.kind) {
			continue
		}
		if fl.IsReadOnly() && !newFillConfig(opts).override {
			continue
		}
		if err := ctx.Err(); err != nil {
			return n, err
		}
		if err := fl.Reset(opts...); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ---- Field.SetValue and friends --------------------------------------------------------------------

// SetValue stores value in the field and, unless WithFillAppearances is given, regenerates
// the field's widget appearances; the generator draws /DA, /Q, comb cells and multi-line text from the field's flags.
//
//   - Text: /V becomes a text string (PDFDocEncoding when possible, else UTF-16BE) and a stale /RV is
//     removed. /MaxLen counts code points: a longer value is FormTooLong, or cut with WithFillTruncate.
//   - Combo and list boxes: value is matched against the export values in /Opt, then the display
//     texts; /V stores the export value. An editable combo box takes any text.
//   - Check boxes and radio buttons: value is an on-state name (a key of a widget's /AP /N other than
//     Off), "Off", or, for a radio group with /Opt, an option text. /V and every widget's /AS are set.
//
// A refused call returns a *FormError and changes nothing; a document that was not opened with
// WithEditing returns ErrNotEditable. Push buttons and signature fields are FormWrongType.
func (fl *Field) SetValue(value string, opts ...FillOption) error {
	cfg := newFillConfig(opts)
	if err := fl.formfillCheckField(cfg, formfillValueKinds...); err != nil {
		return err
	}
	if lim := fl.form.doc.limits.MaxMetadata; lim > 0 && int64(len(value)) > lim {
		return limitErr("MaxMetadata", lim)
	}
	switch fl.kind {
	case FieldText:
		return fl.formfillSetText(value, cfg)
	case FieldComboBox, FieldListBox:
		return fl.formfillSetChoice([]string{value}, cfg)
	}
	return fl.formfillSetButton(value, cfg)
}

// SetValues stores several values, for a multi-select list box: /V is an array of export values and
// /I the selected indices, both in option order with duplicates dropped. Any other field takes
// zero values (as Clear) or one (as SetValue); more is FormNotMultiSelect.
func (fl *Field) SetValues(values []string, opts ...FillOption) error {
	cfg := newFillConfig(opts)
	if err := fl.formfillCheckField(cfg, formfillValueKinds...); err != nil {
		return err
	}
	if lim := fl.form.doc.limits.MaxObjects; lim > 0 && len(values) > lim {
		return limitErr("MaxObjects", int64(lim))
	}
	if fl.kind == FieldListBox && fl.IsMultiSelect() {
		return fl.formfillSetChoice(values, cfg)
	}
	switch len(values) {
	case 0:
		return fl.Clear(opts...)
	case 1:
		return fl.SetValue(values[0], opts...)
	}
	return formErr(FormNotMultiSelect, fl.fullName, "the field is not a multi-select list box")
}

// SetChecked checks (true) or clears (false) a check box or a radio group. Checking uses the first
// widget's on-state, or "Yes" when no widget has an appearance that names one.
func (fl *Field) SetChecked(on bool, opts ...FillOption) error {
	cfg := newFillConfig(opts)
	if err := fl.formfillCheckField(cfg, FieldCheckBox, FieldRadioButton); err != nil {
		return err
	}
	state := "Off"
	if on {
		state = "Yes"
		if states := fl.formfillStates(); len(states) > 0 {
			state = states[0]
		}
	}
	return fl.formfillSetButton(state, cfg)
}

// Clear removes the value of a text or choice field, or turns a check box or radio group off.
func (fl *Field) Clear(opts ...FillOption) error {
	cfg := newFillConfig(opts)
	if err := fl.formfillCheckField(cfg, formfillValueKinds...); err != nil {
		return err
	}
	switch fl.kind {
	case FieldCheckBox, FieldRadioButton:
		return fl.formfillSetButton("Off", cfg)
	}
	return fl.formfillWriteValue(nil, nil, cfg)
}

func (fl *Field) formfillSetText(v string, cfg *fillConfig) error {
	if n, ok := fl.MaxLength(); ok && n > 0 && utf8.RuneCountInString(v) > n {
		if !cfg.truncate {
			return formErr(FormTooLong, fl.fullName, "%d code points do not fit /MaxLen %d", utf8.RuneCountInString(v), n)
		}
		cut := 0
		for i := 0; i < n; i++ {
			_, w := utf8.DecodeRuneInString(v[cut:])
			cut += w
		}
		v = v[:cut]
	}
	return fl.formfillWriteValue(TextString(v), nil, cfg)
}

// formfillWriteValue stores /V (nil removes it) and /I (nil removes it), drops /RV and rebuilds the appearances.
func (fl *Field) formfillWriteValue(v Object, indices *Array, cfg *fillConfig) error {
	if err := fl.dict.Set("V", v); err != nil {
		return err
	}
	if err := fl.dict.Set("I", indices); err != nil {
		return err
	}
	if err := fl.dict.Delete("RV"); err != nil {
		return err
	}
	fl.v = fl.dict.Get("V")
	return fl.form.formfillAfterFill(fl, cfg)
}

func (fl *Field) formfillSetChoice(values []string, cfg *fillConfig) error {
	opts := fl.Options()
	if len(values) == 0 {
		return fl.formfillWriteValue(nil, nil, cfg)
	}
	multi := fl.kind == FieldListBox && fl.IsMultiSelect()
	editable := fl.kind == FieldComboBox && fl.flags&(1<<18) != 0
	picked := map[int]bool{}
	var exports []string
	for _, v := range values {
		idx := slices.IndexFunc(opts, func(o FieldOption) bool { return o.Export == v })
		if idx < 0 {
			idx = slices.IndexFunc(opts, func(o FieldOption) bool { return o.Display == v })
		}
		if idx < 0 {
			if !editable {
				return formErr(FormNotInOptions, fl.fullName, "%q is not one of the options", v)
			}
			exports = append(exports, v)
			continue
		}
		picked[idx] = true
		if !multi {
			exports = append(exports, opts[idx].Export)
		}
	}
	if multi {
		exports = exports[:0]
		var idxs []int
		for i := range opts {
			if picked[i] {
				idxs = append(idxs, i)
				exports = append(exports, opts[i].Export)
			}
		}
		arr := NewArray()
		for _, e := range exports {
			arr.Append(TextString(e))
		}
		ia := NewArray()
		for _, i := range idxs {
			ia.Append(Int(i))
		}
		if len(exports) == 0 {
			return fl.formfillWriteValue(nil, nil, cfg)
		}
		return fl.formfillWriteValue(arr, ia, cfg)
	}
	var ia *Array
	if fl.kind == FieldListBox {
		for i := range opts {
			if picked[i] {
				ia = NewArray(Int(i))
				break
			}
		}
	}
	return fl.formfillWriteValue(TextString(exports[0]), ia, cfg)
}

// ---- buttons --------------------------------------------------------------------------------------

// formfillWidgetStates returns the on-states a widget's normal appearance names.
func formfillWidgetStates(w *Dict) []string {
	n := w.Dict("AP").Dict("N")
	if n == nil {
		return nil
	}
	var out []string
	for _, k := range n.Keys() {
		if k != "Off" {
			out = append(out, k)
		}
	}
	return out
}

// formfillStates returns the on-states of the field's widgets, first seen first.
func (fl *Field) formfillStates() []string {
	var out []string
	for _, w := range fl.widgets {
		for _, s := range formfillWidgetStates(w) {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

func (fl *Field) formfillSetButton(value string, cfg *fillConfig) error {
	states := fl.formfillStates()
	state := value
	if state != "Off" {
		if fl.kind == FieldRadioButton && fl.opt != nil {
			// ISO 32000-2 12.7.4.2.4: with /Opt the state names are indices into it.
			for i, o := range fl.Options() {
				if (o.Display == value || o.Export == value) && slices.Contains(states, itoa(i)) {
					state = itoa(i)
					break
				}
			}
		}
		if !slices.Contains(states, state) && !(len(states) == 0 && state == "Yes") {
			return formErr(FormNotInOptions, fl.fullName, "%q is not an on-state of the widgets", value)
		}
	}
	unison := fl.kind == FieldRadioButton && fl.flags&(1<<25) != 0
	if err := fl.dict.Set("V", Name(state)); err != nil {
		return err
	}
	fl.v = Name(state)
	taken := false
	for _, w := range fl.widgets {
		as := "Off"
		if state != "Off" && (slices.Contains(formfillWidgetStates(w), state) || len(states) == 0) {
			if fl.kind != FieldRadioButton || unison || !taken {
				as = state
				taken = true
			}
		}
		if err := w.Set("AS", Name(as)); err != nil {
			return err
		}
	}
	return fl.form.formfillAfterFill(fl, cfg)
}

// ---- reset ----------------------------------------------------------------------------------------

// Reset sets the field back to its default (ISO 32000-2 12.7.4.1 /DV, inherited): the value becomes
// the default as stored (a default outside the options is kept), or is removed when there is none; a
// check box turns off; a radio group takes the default state when a widget has it, else turns off.
// Push buttons and signature fields are FormWrongType; a read-only field is FormReadOnly unless WithFillOverrideReadOnly is given.
func (fl *Field) Reset(opts ...FillOption) error {
	cfg := newFillConfig(opts)
	if err := fl.formfillCheckField(cfg, formfillValueKinds...); err != nil {
		return err
	}
	switch fl.kind {
	case FieldCheckBox:
		return fl.formfillSetButton("Off", cfg)
	case FieldRadioButton:
		state := "Off"
		switch dv := fl.dv.(type) {
		case Name:
			state = string(dv)
		case String:
			state = dv.Text()
		}
		if state != "Off" && !slices.Contains(fl.formfillStates(), state) {
			state = "Off"
		}
		return fl.formfillSetButton(state, cfg)
	}
	var v Object
	switch dv := fl.dv.(type) {
	case String, *Array:
		v = dv
	case Name:
		v = TextString(string(dv))
	}
	if err := fl.dict.Set("V", v); err != nil {
		return err
	}
	if err := fl.dict.Delete("I"); err != nil {
		return err
	}
	if err := fl.dict.Delete("RV"); err != nil {
		return err
	}
	fl.v = fl.dict.Get("V")
	return fl.form.formfillAfterFill(fl, cfg)
}

// ---- renaming -------------------------------------------------------------------------------------

// RenameField changes the partial name (/T) of the field with the fully qualified name. See Field.Rename.
func (f *AcroForm) RenameField(name, newName string) error {
	fl, err := f.formfillLeaf(name)
	if err != nil {
		return err
	}
	return fl.Rename(newName)
}

// Rename changes the field's partial name /T (ISO 32000-2 12.7.4.2). newName is the last part only: the
// field stays under its parent and its widgets stay attached. A parent keeps its children, whose full
// names change with it. Renaming to the current name does nothing. It returns a *FormError and
// changes nothing when the name is empty or has a period (FormInvalidName), or when the field or a
// descendant would take the full name of a field outside the renamed subtree (FormNameInUse).
func (fl *Field) Rename(newName string) error {
	f := fl.form
	if err := f.formfillEditable(); err != nil {
		return err
	}
	if newName == "" || strings.Contains(newName, ".") {
		return formErr(FormInvalidName, fl.fullName, "a partial name is not empty and has no period")
	}
	if newName == fl.partial {
		return nil
	}
	subtree := fl.formfillSubtree()
	inSub := make(map[*Field]bool, len(subtree))
	for _, s := range subtree {
		inSub[s] = true
	}
	taken := map[string]bool{}
	for _, o := range f.all {
		if !inSub[o] {
			taken[o.fullName] = true
		}
	}
	oldPrefix := fl.fullName
	newPrefix := newName
	if fl.parent != nil && fl.parent.fullName != "" {
		newPrefix = fl.parent.fullName + "." + newName
	}
	for _, s := range subtree {
		if taken[newPrefix+strings.TrimPrefix(s.fullName, oldPrefix)] {
			return formErr(FormNameInUse, oldPrefix, "the name %q is in use", newPrefix+strings.TrimPrefix(s.fullName, oldPrefix))
		}
	}
	if err := fl.dict.Set("T", TextString(newName)); err != nil {
		return err
	}
	for _, s := range subtree {
		s.fullName = newPrefix + strings.TrimPrefix(s.fullName, oldPrefix)
	}
	fl.partial = newName
	f.byName = make(map[string]*Field, len(f.all))
	for _, o := range f.all {
		if _, dup := f.byName[o.fullName]; !dup {
			f.byName[o.fullName] = o
		}
	}
	return nil
}

// formfillSubtree lists the field and every descendant, parents first.
func (fl *Field) formfillSubtree() []*Field {
	out := []*Field{fl}
	for i := 0; i < len(out); i++ {
		out = append(out, out[i].children...)
	}
	return out
}
