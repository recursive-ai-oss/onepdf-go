package onepdf

import "testing"

func BenchmarkCheckPDFUA(b *testing.B) {
	for _, name := range []string{"ok-rich", "every-finding"} {
		d := uaOpen(b, name, false)
		if want := len(d.checkPDFUA(uaPart1)); name == "ok-rich" && want != 0 {
			b.Fatalf("%s: %d findings", name, want)
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				d.checkPDFUA(uaPart1)
			}
		})
	}
	d := uaOpen(b, "ok2", false)
	b.Run("part2", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d.checkPDFUA(uaPart2)
		}
	})
}
