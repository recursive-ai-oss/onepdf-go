package layout

// Lengths in points, the unit every size in the package uses. They are plain
// conversions: Mm(210) is the width of an A4 page.

// Mm converts millimetres to points.
func Mm(v float64) float64 { return float64(v * 72 / 25.4) }

// Cm converts centimetres to points.
func Cm(v float64) float64 { return float64(v * 72 / 2.54) }

// Inch converts inches to points.
func Inch(v float64) float64 { return float64(v * 72) }
