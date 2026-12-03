package displaylist

import (
	"io"
	"strings"
)

// WriteText writes the list in the display-list text format, version
// [FormatVersion].
func (l *List) WriteText(w io.Writer) error {
	tw := NewTextWriter(w)
	l.Replay(tw, nil)
	return tw.Flush()
}

// Text returns the list in the display-list text format.
func (l *List) Text() string {
	var sb strings.Builder
	_ = l.WriteText(&sb)
	return sb.String()
}
