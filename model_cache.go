package onepdf

import "sync"

// modelCache holds the catalog-level data the document model reads once and
// keeps: page labels, the named destinations and the like. Each part loads on
// first use.
type modelCache struct {
	mu         sync.Mutex
	labels     *PageLabels
	labelsDone bool
	dests      *destTable
}
