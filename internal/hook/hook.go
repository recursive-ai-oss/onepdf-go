// Package hook carries the few calls that the packages built on the root
// package (redact, tag) need into the root's engine, which they cannot import
// directly because the root must not import them.
//
// The root fills each variable in an init function; a package that uses one
// imports the root first, so the variable is always set by the time it runs.
// The document argument is the root's *Document, passed as any because this
// package sits below the root.
package hook

import (
	"context"
	"errors"
	"fmt"

	"recursiveai.org/go/onepdf/device"
)

// RedactRegion is one area to clear.
type RedactRegion struct {
	Page        int
	Rect        device.Rect
	FillColor   []float64
	OverlayText string
}

// RedactOverlay says how cleared areas are painted when a region has no colour of its own.
type RedactOverlay struct {
	Color     []float64
	TextColor []float64
	TextSize  float64
}

// RedactConfig is the settled options of one redaction call.
type RedactConfig struct {
	ClipOut        bool
	FullyContained bool
	KeepAnnots     bool
	Overlay        *RedactOverlay
	Terms          []string
	Embedded       bool
	JavaScript     bool
	Thumbnails     bool
	// Decoders is the root's *ImageDecoders, or nil for the document's own set.
	Decoders any
}

// RedactResult counts what a redaction did.
type RedactResult struct {
	GlyphsRemoved         int
	PathsRemoved          int
	ImagesBlanked         int
	ImagesRemoved         int
	PagesProcessed        int
	AnnotationsApplied    int
	AnnotationsRemoved    int
	FieldsCleared         int
	AlternateTextsRemoved int
	MetadataCleared       int
	SignaturesInvalidated bool
	Warnings              []string
}

// The reasons a redaction refuses, in the order redact.Reason numbers them.
const (
	RedactPageUnreadable uint8 = iota + 1
	RedactPageNotStored
	RedactAnnotationsNotChanged
	RedactAppearanceUnreadable
	RedactMetadataUnreadable
)

// ErrRedaction is matched by every *RedactError.
var ErrRedaction = errors.New("redaction failed")

// RedactError is the engine's refusal; redact turns it into its own error type.
type RedactError struct {
	Page    int
	Reason  uint8
	Message string
}

func (e *RedactError) Error() string {
	if e.Page >= 0 {
		return fmt.Sprintf("redaction failed on page %d: %s", e.Page, e.Message)
	}
	return "redaction failed: " + e.Message
}

// Is reports a match with ErrRedaction.
func (e *RedactError) Is(target error) bool { return target == ErrRedaction }

// Redact is set by the root. With apply false it clears regions; with apply true it
// applies the file's own /Redact annotations and regions is ignored.
var Redact func(ctx context.Context, doc any, regions []RedactRegion, apply bool, cfg *RedactConfig) (*RedactResult, error)
