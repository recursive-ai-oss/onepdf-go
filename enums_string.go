package onepdf

import (
	"strconv"
	"strings"
)

// enumName returns names[v] for v in range, and "Type(v)" for a value that is not one of them.
func enumName(names []string, v int, typ string) string {
	if v >= 0 && v < len(names) && names[v] != "" {
		return names[v]
	}
	return typ + "(" + strconv.Itoa(v) + ")"
}

// String returns the decimal form, as the object is written.
func (n Int) String() string { return strconv.FormatInt(int64(n), 10) }

var softMaskKindNames = []string{"Alpha", "Luminosity"}

// String returns "Alpha" or "Luminosity".
func (k SoftMaskKind) String() string { return enumName(softMaskKindNames, int(k), "SoftMaskKind") }

var imageColorNames = []string{"Gray", "RGB", "CMYK"}

// String returns "Gray", "RGB" or "CMYK".
func (c ImageColor) String() string { return enumName(imageColorNames, int(c), "ImageColor") }

// String returns "2" or "3", the part's number.
func (p PDFAPart) String() string {
	if p == PDFAPart2 || p == PDFAPart3 {
		return strconv.Itoa(int(p))
	}
	return "PDFAPart(" + strconv.Itoa(int(p)) + ")"
}

// String returns "1" or "2", the part's number.
func (p PDFUAPart) String() string {
	if p == PDFUA1 || p == PDFUA2 {
		return strconv.Itoa(int(p))
	}
	return "PDFUAPart(" + strconv.Itoa(int(p)) + ")"
}

var structRemovalNames = []string{"Unwrap", "ToArtifacts"}

// String returns "Unwrap" or "ToArtifacts".
func (r StructRemoval) String() string { return enumName(structRemovalNames, int(r), "StructRemoval") }

// String returns the subtype's PDF name, or "None".
func (s ArtifactSubtype) String() string {
	if s == ArtifactSubtypeNone {
		return "None"
	}
	return enumName(artifactSubtypeNames[:], int(s), "ArtifactSubtype")
}

// String returns the type's PDF name, or "None".
func (t ArtifactType) String() string {
	if t == ArtifactNone {
		return "None"
	}
	return enumName(artifactTypeNames[:], int(t), "ArtifactType")
}

var permissionNames = []struct {
	bit  Permissions
	name string
}{{PermPrint, "Print"}, {PermModify, "Modify"}, {PermCopy, "Copy"}, {PermAnnotate, "Annotate"},
	{PermFillForms, "FillForms"}, {PermAccessibility, "Accessibility"}, {PermAssemble, "Assemble"},
	{PermPrintHighQuality, "PrintHighQuality"}}

// String lists the permissions set, joined with "|", such as "Print|Copy"; "none" when no named bit is set.
func (p Permissions) String() string {
	var parts []string
	for _, n := range permissionNames {
		if p&n.bit != 0 {
			parts = append(parts, n.name)
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "|")
}

var widthPolicyNames = []string{"AdjustProgram", "KeepProgram", "Refuse"}

// String returns the policy's name.
func (p WidthPolicy) String() string { return enumName(widthPolicyNames, int(p), "WidthPolicy") }

var notdefScopeNames = []string{"Invisible", "All"}

// String returns "Invisible" or "All".
func (s NotdefScope) String() string { return enumName(notdefScopeNames, int(s), "NotdefScope") }

var tagArtifactKindNames = []string{"Plain", "Header", "Footer", "Watermark", "Layout", "Page"}

// String returns the kind's name.
func (k TagArtifactKind) String() string {
	return enumName(tagArtifactKindNames, int(k), "TagArtifactKind")
}

var xrefFormatNames = []string{"Auto", "Table", "Stream"}

// String returns "Auto", "Table" or "Stream".
func (f XRefFormat) String() string { return enumName(xrefFormatNames, int(f), "XRefFormat") }

var markedContentRemovalNames = []string{"RemoveSequences", "ConvertSequencesToBMC"}

// String returns the mode's name.
func (m MarkedContentRemoval) String() string {
	return enumName(markedContentRemovalNames, int(m), "MarkedContentRemoval")
}

var textRenderModeNames = []string{"Fill", "Stroke", "FillStroke", "Invisible", "FillClip", "StrokeClip", "FillStrokeClip", "Clip"}

// String returns the mode's name.
func (m TextRenderMode) String() string {
	return enumName(textRenderModeNames, int(m), "TextRenderMode")
}

var textAlignmentNames = []string{"Left", "Center", "Right", "Justify"}

// String returns the alignment's name.
func (a TextAlignment) String() string { return enumName(textAlignmentNames, int(a), "TextAlignment") }

var contentPlacementNames = []string{"Over", "Under"}

// String returns "Over" or "Under".
func (p ContentPlacement) String() string {
	return enumName(contentPlacementNames, int(p), "ContentPlacement")
}

var structChildKindNames = []string{"Element", "Content", "Object"}

// String returns "Element", "Content" or "Object".
func (k StructChildKind) String() string {
	return enumName(structChildKindNames, int(k), "StructChildKind")
}

var textModeNames = []string{"ReadingOrder", "ContentOrder", "Layout"}

// String returns the mode's name.
func (m TextMode) String() string { return enumName(textModeNames, int(m), "TextMode") }

var textRoleNames = []string{"Body", "Header", "Footer"}

// String returns "Body", "Header" or "Footer".
func (r TextRole) String() string { return enumName(textRoleNames, int(r), "TextRole") }

var appearanceKindNames = []string{"Normal", "Rollover", "Down"}

// String returns "Normal", "Rollover" or "Down".
func (k AppearanceKind) String() string {
	return enumName(appearanceKindNames, int(k), "AppearanceKind")
}

var missingGlyphPolicyNames = []string{"UseNotdef", "Refuse"}

// String returns "UseNotdef" or "Refuse".
func (p MissingGlyphPolicy) String() string {
	return enumName(missingGlyphPolicyNames, int(p), "MissingGlyphPolicy")
}

var boxStyleNames = []string{"Solid", "Dashed"}

// String returns "Solid" or "Dashed".
func (s BoxStyle) String() string { return enumName(boxStyleNames, int(s), "BoxStyle") }

var fieldKindNames = []string{"Unknown", "Text", "CheckBox", "RadioButton", "PushButton", "ComboBox", "ListBox", "Signature"}

// String returns the kind's name.
func (k FieldKind) String() string { return enumName(fieldKindNames, int(k), "FieldKind") }

var entryKindNames = []string{"Free", "InUse", "Compressed"}

// String returns "Free", "InUse" or "Compressed".
func (k EntryKind) String() string { return enumName(entryKindNames, int(k), "EntryKind") }
