package onepdf

// repairStructure is the seam for repair. It is called when the
// cross-reference data cannot be read (cause says why) and returns nil when it
// rebuilt a usable structure in d, or the error to report. Without repair the
// cause is the answer.
func (d *Document) repairStructure(cause error) error { return cause }

// repairObject is called when an object is not where the cross-reference data
// says. It returns nil to treat the object as missing, or an error to report.
func (d *Document) repairObject(num int, cause error) error { return nil }
