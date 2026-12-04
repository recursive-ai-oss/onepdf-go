package onepdf

import (
	"context"

	"recursiveai.org/go/onepdf/internal/hook"
)

// The redact package drives the engine through the internal hook; these
// shims let the engine's own tests call it the way they always have.

type (
	RedactRegion  = hook.RedactRegion
	RedactOverlay = hook.RedactOverlay
	RedactResult  = hook.RedactResult
	RedactError   = hook.RedactError
)

var ErrRedaction = hook.ErrRedaction

type RedactOption func(*hook.RedactConfig)

func WithRedactClipOut() RedactOption { return func(c *hook.RedactConfig) { c.ClipOut = true } }
func WithRedactFullyContainedOnly() RedactOption {
	return func(c *hook.RedactConfig) { c.FullyContained = true }
}
func WithRedactKeepAnnotations() RedactOption {
	return func(c *hook.RedactConfig) { c.KeepAnnots = true }
}
func WithRedactOverlay(o RedactOverlay) RedactOption {
	return func(c *hook.RedactConfig) { c.Overlay = &o }
}
func WithRedactMetadataTerms(t ...string) RedactOption {
	return func(c *hook.RedactConfig) { c.Terms = append(c.Terms, t...) }
}
func WithRedactRemoveEmbeddedFiles() RedactOption {
	return func(c *hook.RedactConfig) { c.Embedded = true }
}
func WithRedactRemoveJavaScript() RedactOption {
	return func(c *hook.RedactConfig) { c.JavaScript = true }
}
func WithRedactRemoveThumbnails() RedactOption {
	return func(c *hook.RedactConfig) { c.Thumbnails = true }
}
func WithRedactDecoders(s *ImageDecoders) RedactOption {
	return func(c *hook.RedactConfig) { c.Decoders = s }
}

func redactCfg(opts []RedactOption) *hook.RedactConfig {
	c := &hook.RedactConfig{}
	for _, o := range opts {
		o(c)
	}
	return c
}

func (d *Document) Redact(regions []RedactRegion, opts ...RedactOption) (*RedactResult, error) {
	return d.redactEntry(context.Background(), regions, false, redactCfg(opts))
}

func (d *Document) ApplyRedactAnnotations(opts ...RedactOption) (*RedactResult, error) {
	return d.redactEntry(context.Background(), nil, true, redactCfg(opts))
}
