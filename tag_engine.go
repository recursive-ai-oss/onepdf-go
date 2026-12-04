package onepdf

import "recursiveai.org/go/onepdf/internal/hook"

// The artifact kinds a plan can ask for, numbered as tag.ArtifactKind numbers them. An artifact's
// owner in a claim is the negated kind.
const (
	tagArtPlain = iota
	tagArtHeader
	tagArtFooter
	tagArtWatermark
	tagArtLayout
	tagArtPage
)

func tagErr(r uint8, page int, format string, a ...any) error {
	return &hook.TagError{Reason: r, Page: page, Message: sprintf(format, a...)}
}
