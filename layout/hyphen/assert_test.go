package hyphen_test

import (
	"recursiveai.org/go/onepdf/layout"
	"recursiveai.org/go/onepdf/layout/hyphen"
)

// The package satisfies the layout engine's hook without importing layout.
var (
	_ layout.Hyphenator = (*hyphen.Hyphenator)(nil)
	_ layout.Hyphenator = (*hyphen.Auto)(nil)
)
