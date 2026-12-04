package onepdf

// Keeping the flattened page tree across page operations.
//
// Every edit drops the flattened page tree (editInvalidate), because any object may be a page tree
// node. A loop of page operations then rebuilt the whole tree after each step: rotating the pages of
// a 300-page document read the tree 300 times, and merging 100 files rebuilt the growing target once
// per file. The operations below know exactly what they change, so they hold the tree and leave it
// correct themselves.

// pageopsHold runs fn with edits not dropping the flattened page tree. The caller leaves the tree
// correct: it changes nothing that decides which objects are pages, or installs the new tree itself
// (pageopsInstall). When fn fails the tree is dropped, since fn may have stopped half way.
func (d *Document) pageopsHold(fn func() error) error {
	if d.ed == nil {
		return fn()
	}
	d.mu.Lock()
	d.ed.hold++
	d.mu.Unlock()
	err := fn()
	d.mu.Lock()
	d.ed.hold--
	d.mu.Unlock()
	if err != nil {
		d.editInvalidate()
	}
	return err
}

// pageopsInstall makes pages, in order, the flattened page tree, as buildPages would flatten the tree
// pageopsSetPages has just written. Pages that were part of the old tree keep their *Page when their
// position and inherited values are unchanged, so nothing is rebuilt for them. fresh holds the page
// dictionaries that had inherited values written on them.
func (d *Document) pageopsInstall(pages []*Dict, old []*Page, fresh map[*Dict]bool) {
	byDict := map[*Dict]*Page(nil)
	out := make([]*Page, len(pages))
	byObj := make(map[int]int, len(pages))
	for i, pd := range pages {
		var op *Page
		if i < len(old) && old[i].dict == pd {
			op = old[i]
		} else {
			if byDict == nil {
				byDict = make(map[*Dict]*Page, len(old))
				for _, p := range old {
					byDict[p.dict] = p
				}
			}
			op = byDict[pd]
		}
		switch {
		case op != nil && op.index == i && !fresh[pd]:
			out[i] = op
		default:
			p := &Page{doc: d, index: i, dict: pd}
			if op != nil && !fresh[pd] {
				p.inhMedia, p.inhCrop, p.inhRotate, p.inhRes = op.inhMedia, op.inhCrop, op.inhRotate, op.inhRes
			} else {
				p.inhMedia, p.inhCrop, p.inhRotate, p.inhRes = pageopsInherit(pd, "MediaBox"), pageopsInherit(pd, "CropBox"), pageopsInherit(pd, "Rotate"), pageopsInherit(pd, "Resources")
			}
			out[i] = p
		}
		if r := pd.Ref(); !r.IsZero() {
			if _, dup := byObj[r.Number]; !dup {
				byObj[r.Number] = i
			}
		}
	}
	d.mu.Lock()
	delete(d.pages, d.newest)
	d.pageTab = pageTable{pages: out, byObj: byObj}
	d.pageTab.once.Do(func() {})
	d.pageTab.built.Store(true)
	d.mu.Unlock()
}
