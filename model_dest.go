package onepdf

import "iter"

// Opt is a value that may be absent: a destination's null parameters, a viewer
// preference the file does not set.
type Opt[T any] struct {
	// Value is the value; meaningful only when Valid.
	Value T
	// Valid is false for a null or missing value.
	Valid bool
}

// Get returns the value and whether it is present.
func (o Opt[T]) Get() (T, bool) { return o.Value, o.Valid }

// Destination is where a link, outline item or action leads (ISO 32000-2
// 12.3.2): a page and a view of it.
type Destination struct {
	// Fit is the view type: "XYZ", "Fit", "FitH", "FitV", "FitR", "FitB", "FitBH"
	// or "FitBV"; "" when the destination names none.
	Fit string
	// Name is the named destination this was looked up by, or "".
	Name string
	// Page is the zero-based index of the target page. It is -1 when the
	// destination names no page of this document, for instance a reference to
	// an object that is not a page. For a Remote destination it is the page
	// number in the other file, as stored.
	Page int
	// Remote reports that the destination is in another file (a GoToR action);
	// Page is then that file's page number, or Name says which named
	// destination to use there.
	Remote bool
	// Structure reports a structure destination (ISO 32000-2 12.3.2.3): it
	// names a structure element instead of a page.
	Structure bool
	// StructElem is the structure element of a structure destination.
	StructElem *Dict
	// Left, Bottom, Right and Top are the view's edges, and Zoom the
	// magnification, for the fits that use them; the rest stay invalid.
	// A null parameter is invalid too.
	Left, Bottom, Right, Top, Zoom Opt[float64]
}

type destTable struct {
	names []string
	vals  map[string]Object
}

// namedDests reads the catalog's old-style /Dests dictionary and the /Names
// /Dests name tree once. Where both define a name, the name tree wins.
func (d *Document) namedDests() *destTable {
	d.model.mu.Lock()
	defer d.model.mu.Unlock()
	if d.model.dests != nil {
		return d.model.dests
	}
	t := &destTable{vals: map[string]Object{}}
	add := func(k string, v Object) {
		if _, dup := t.vals[k]; dup {
			return
		}
		t.names = append(t.names, k)
		t.vals[k] = v
	}
	cat := d.Catalog()
	for k, v := range nameTree(cat.Dict("Names").Dict("Dests")) {
		add(k.Text(), v)
	}
	if old := cat.Dict("Dests"); old != nil {
		for _, k := range old.Keys() {
			add(k, old.Raw(k))
		}
	}
	d.model.dests = t
	return t
}

// NamedDestinations iterates over the names of every named destination: the
// name tree in tree order, then entries only the old catalog /Dests
// dictionary has.
func (d *Document) NamedDestinations() iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, n := range d.namedDests().names {
			if !yield(n) {
				return
			}
		}
	}
}

// NamedDestination resolves a named destination (ISO 32000-2 12.3.2.3). A
// name is compared as text, so a name stored as a UTF-16 string is found by
// its text. ok is false when no such name exists or its value is not a destination.
func (d *Document) NamedDestination(name string) (*Destination, bool) {
	v, ok := d.namedDests().vals[name]
	if !ok {
		return nil, false
	}
	dest := d.destFrom(v, false)
	if dest == nil {
		return nil, false
	}
	dest.Name = name
	return dest, true
}

// Destination reads a destination object: an explicit array, a dictionary
// with /D, or a name or string looked up among the named destinations. It
// returns nil when o is none of these or names nothing known.
func (d *Document) Destination(o Object) *Destination { return d.destFrom(o, false) }

// destFrom reads a destination. remote is true inside a GoToR action, where the
// page is a number in another file and a name cannot be looked up here.
func (d *Document) destFrom(o Object, remote bool) *Destination {
	name := ""
	o = d.Resolve(o)
	for hops := 0; hops < 8; hops++ {
		switch v := o.(type) {
		case String, Name:
			n, _ := textOf(v)
			if remote {
				return &Destination{Name: n, Remote: true, Page: -1}
			}
			t, ok := d.namedDests().vals[n]
			if !ok {
				return nil
			}
			name = n
			o = d.Resolve(t)
			continue
		case *Dict:
			if !v.Has("D") {
				return nil
			}
			o = v.Get("D")
			continue
		case *Array:
			dest := d.destArray(v, remote)
			if dest != nil && name != "" {
				dest.Name = name
			}
			return dest
		}
		return nil
	}
	return nil
}

func (d *Document) destArray(a *Array, remote bool) *Destination {
	if a.Len() == 0 {
		return nil
	}
	dest := &Destination{Page: -1, Remote: remote}
	switch first := a.Get(0).(type) {
	case Int:
		if remote {
			dest.Page = int(first)
		}
	case *Dict:
		if isStructElem(first) {
			dest.Structure, dest.StructElem = true, first
		} else if r, ok := a.Raw(0).(Ref); ok {
			dest.Page = d.PageIndex(r.Number)
		}
	}
	if n, ok := a.Name(1); ok {
		dest.Fit = string(n)
	}
	opt := func(i int) Opt[float64] {
		switch n := a.Get(i).(type) {
		case Int:
			return Opt[float64]{float64(n), true}
		case Real:
			return Opt[float64]{float64(n), true}
		}
		return Opt[float64]{}
	}
	switch dest.Fit {
	case "XYZ":
		dest.Left, dest.Top, dest.Zoom = opt(2), opt(3), opt(4)
	case "FitH", "FitBH":
		dest.Top = opt(2)
	case "FitV", "FitBV":
		dest.Left = opt(2)
	case "FitR":
		dest.Left, dest.Bottom, dest.Right, dest.Top = opt(2), opt(3), opt(4), opt(5)
	}
	return dest
}

func isStructElem(d *Dict) bool {
	if t, ok := d.Name("Type"); ok {
		return t == "StructElem"
	}
	return d.Has("S") && d.Has("P")
}

// Action is an interactive action (ISO 32000-2 12.6) read as data. Nothing in
// this library runs an action: a JavaScript action's script is text, a URI
// action's address is text, and none is ever followed.
type Action struct {
	// Type is the action's /S name, such as "GoTo", "URI" or "JavaScript".
	Type string
	// URI is the address of a URI action (decoded as stored, normally ASCII).
	URI string
	// File is the file of a GoToR, Launch, ImportData or SubmitForm action.
	File string
	// Named is the /N name of a Named action such as "NextPage".
	Named string
	// JavaScript is the script of a JavaScript action.
	JavaScript string
	// Destination is where a GoTo or GoToR action leads.
	Destination *Destination
	// Next lists every action that follows this one, flattened in order: the
	// /Next entries and, after each, what it leads to. An action appears once,
	// never in its own list, and an action never lists one that comes before
	// it, so a chain that loops back ends there. Each listed action carries its
	// own list of those after it.
	Next []*Action
	// Dict is the action dictionary.
	Dict *Dict
}

// actionLimit bounds how many actions one ReadAction reads: every action holds
// the list of those after it, so the lists grow with the square of the chain.
const actionLimit = 1024

// ReadAction reads an action dictionary and the chain its /Next entries start
// (ISO 32000-2 12.6.2) as described on Action.Next. At most 1024 actions are
// read. It returns nil for a nil dictionary.
func (d *Document) ReadAction(a *Dict) *Action {
	if a == nil {
		return nil
	}
	nodes := map[any]*Action{}
	adj := map[any][]*Dict{}
	rootID := nodeID(a)
	root := d.newAction(a)
	nodes[rootID] = root
	order := []any{rootID}
	adj[rootID] = nextActions(a)
	for i := 0; i < len(order); i++ {
		for _, nd := range adj[order[i]] {
			id := nodeID(nd)
			if _, seen := nodes[id]; seen || len(nodes) >= actionLimit {
				continue
			}
			nodes[id] = d.newAction(nd)
			adj[id] = nextActions(nd)
			order = append(order, id)
		}
	}
	// flatten lists, depth first in /Next order, every action reachable from id
	// that comes later than from in the first pass (root = -1), each once. The
	// restriction keeps the lists acyclic: a loop back to an earlier action is dropped.
	pos := map[any]int{}
	flatten := func(id any, from int, keep func(any) bool) []*Action {
		seen := map[any]bool{id: true}
		type frame struct {
			kids []*Dict
			i    int
		}
		var out []*Action
		stack := []frame{{adj[id], 0}}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if f.i >= len(f.kids) {
				stack = stack[:len(stack)-1]
				continue
			}
			kid := nodeID(f.kids[f.i])
			f.i++
			n, ok := nodes[kid]
			if !ok || seen[kid] || !keep(kid) {
				continue
			}
			seen[kid] = true
			out = append(out, n)
			stack = append(stack, frame{adj[kid], 0})
		}
		return out
	}
	root.Next = flatten(rootID, -1, func(any) bool { return true })
	for i, n := range root.Next {
		pos[nodeID(n.Dict)] = i
	}
	for i, n := range root.Next {
		id := nodeID(n.Dict)
		n.Next = flatten(id, i, func(k any) bool { p, ok := pos[k]; return ok && p > i })
	}
	return root
}

func nextActions(a *Dict) []*Dict {
	switch n := a.Get("Next").(type) {
	case *Dict:
		return []*Dict{n}
	case *Array:
		var out []*Dict
		for i := 0; i < n.Len(); i++ {
			if x, ok := n.Get(i).(*Dict); ok {
				out = append(out, x)
			}
		}
		return out
	}
	return nil
}

func (d *Document) newAction(a *Dict) *Action {
	act := &Action{Dict: a}
	if n, ok := a.Name("S"); ok {
		act.Type = string(n)
	}
	switch act.Type {
	case "URI":
		if s, ok := a.Text("URI"); ok {
			act.URI = string(s)
		}
	case "Named":
		if n, ok := a.Name("N"); ok {
			act.Named = string(n)
		}
	case "JavaScript":
		act.JavaScript = d.scriptText(a.Get("JS"))
	case "GoTo":
		if a.Has("D") {
			act.Destination = d.destFrom(a.Raw("D"), false)
		} else {
			// PDF 2.0 12.6.4.2: /SD names a structure destination.
			act.Destination = d.destFrom(a.Raw("SD"), false)
		}
	case "GoToR":
		act.File = fileSpecName(a.Get("F"))
		act.Destination = d.destFrom(a.Raw("D"), true)
	case "Launch", "ImportData", "SubmitForm":
		act.File = fileSpecName(a.Get("F"))
	}
	return act
}

// scriptText reads a /JS value: a text string or a stream of text.
func (d *Document) scriptText(o Object) string {
	switch v := o.(type) {
	case String:
		return v.Text()
	case *Stream:
		if max := d.limits.MaxMetadata; max > 0 && v.StoredLength() > max {
			return ""
		}
		b, _ := v.Decode()
		return String(b).Text()
	}
	return ""
}

// fileSpecName reads a file specification (ISO 32000-2 7.11): a string, or a
// dictionary whose /UF or /F names the file.
func fileSpecName(o Object) string {
	switch v := o.(type) {
	case String:
		return v.Text()
	case *Dict:
		for _, k := range [...]string{"UF", "F", "Unix", "DOS", "Mac"} {
			if s, ok := v.Text(k); ok {
				return s.Text()
			}
		}
	}
	return ""
}
