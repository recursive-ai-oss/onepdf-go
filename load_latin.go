package onepdf

// markLatinName records that object num holds a name whose bytes were not valid UTF-8 and were read as
// Latin-1. The object keeps the decoded name; the record is what lets a PDF/A check report ISO 19005-2 6.1.8.
func (d *Document) markLatinName(num int) {
	d.mu.Lock()
	if d.latinNames == nil {
		d.latinNames = map[int]bool{}
	}
	if len(d.latinNames) < 1<<16 {
		d.latinNames[num] = true
	}
	d.mu.Unlock()
}

// hasLatinName reports whether object num, once loaded, held a name that was not valid UTF-8.
func (d *Document) hasLatinName(num int) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.latinNames[num]
}
