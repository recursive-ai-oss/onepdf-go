package onepdf

// Script is a document-level JavaScript script (ISO 32000-2 12.6.4.17), data only:
// this library never runs it.
type Script struct {
	// Name is the key in the /Names /JavaScript name tree; "" for the script of an open action.
	Name string
	// Script is the source text.
	Script string
}

// Scripts returns the document's JavaScript as data: the entries of the
// /Names /JavaScript name tree in tree order, then the catalog's /OpenAction
// when it is a JavaScript action. Entries that are not JavaScript actions are
// skipped. Nothing is executed.
func (d *Document) Scripts() []Script {
	var out []Script
	cat := d.Catalog()
	for k, v := range nameTree(cat.Dict("Names").Dict("JavaScript")) {
		a, ok := d.Resolve(v).(*Dict)
		if !ok {
			continue
		}
		if t, _ := a.Name("S"); t != "JavaScript" {
			continue
		}
		out = append(out, Script{Name: k.Text(), Script: d.scriptText(a.Get("JS"))})
	}
	if a, ok := cat.Get("OpenAction").(*Dict); ok {
		if t, _ := a.Name("S"); t == "JavaScript" {
			out = append(out, Script{Script: d.scriptText(a.Get("JS"))})
		}
	}
	return out
}
