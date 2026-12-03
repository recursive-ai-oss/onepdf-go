# Test fonts

Tiny font programs written byte by byte by a generator, so every glyph, width and
outline is known by construction. Released under CC0.

- `kit-type1.pfa`: Type 1 with eexec, three glyphs, a hex-encoded private section.
- `kit-cff.otf`: OpenType with a CFF table.
- `kit-tt*.ttf`: TrueType with different cmap subtables.
- `kit-tricky-*.ttf`: TrueType fonts whose names (or lack of names and programs) decide
  whether glyph programs run; each holds one composite glyph placed by its own instructions.
