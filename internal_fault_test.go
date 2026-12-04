package onepdf

// The tests of this package treat a fault while loading an object as a failure.
func init() { panicOnInternalError = true }
