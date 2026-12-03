# onepdf-go

A pure-Go PDF library.

## Fonts

A font the file does not embed is drawn, and a stand-in is embedded on request, from a *font provider*. There are three
sources, asked in this order:

1. the document's own provider (`doc.SetFontProvider`);
2. the providers registered for the process (`onepdf.RegisterFontProvider`, or `fonts.Register()` from the
   `recursiveai.org/go/onepdf/fonts` module, which carries Liberation, Noto Sans Math and Noto Sans Symbols);
3. the fonts installed on the machine, **only if you ask**: `onepdf.OpenFile(path, onepdf.WithSystemFonts())`.

**Installed fonts are off by default**, so the same file gives the same output on every machine. `WithSystemFonts()`
turns them on for one document (`doc.SystemFonts()` reports it); the library then reads the platform's font directories and
the ones listed in `ONEPDF_FONT_DIRS`, and nothing else. `onepdf.SystemFontProvider(dirs...)` gives the same lookup as a
provider you can register or hand to one call.

Licensed under MIT OR Apache-2.0, (c) Recursive AI, LLC.
