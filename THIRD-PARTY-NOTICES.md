# Third-party notices

The code of this library is `MIT OR Apache-2.0`. The generated tables in `internal/fontdata` are derived from the
following public data.

## Adobe Core 14 font metrics

Advance widths in `internal/fontdata/core14.txt` are converted from Adobe's Core 14 AFM files.

> Copyright (c) 1989, 1990, 1991, 1992, 1993, 1997 Adobe Systems Incorporated. All Rights Reserved.
>
> This file and the 14 PostScript(R) AFM files it accompanies may be used, copied, and distributed for any purpose and
> without charge, with or without modification, provided that all copyright notices are retained; that the AFM files are
> not distributed without this file; that all modifications to this file or any of the AFM files are prominently noted
> in the modified file(s); and that this paragraph is not modified. Adobe Systems has no responsibility or obligation to
> support the use of the AFM files.

The data was converted to generated tables; the AFM files themselves are not distributed.

## Adobe cmap-resources, Adobe Glyph List, CFF predefined data

The predefined CMaps (`cmaps.bin`), the CID to Unicode tables (`cidunicode.bin`) and the glyph list
(`glyphlist.txt`, `zapfdingbats.txt`) are derived from https://github.com/adobe-type-tools/cmap-resources and
https://github.com/adobe-type-tools/agl-aglfn.

> Copyright 1990-2023 Adobe. All rights reserved.
>
> Redistribution and use in source and binary forms, with or without modification, are permitted provided that the
> following conditions are met:
>
> Redistributions of source code must retain the above copyright notice, this list of conditions and the following
> disclaimer.
>
> Redistributions in binary form must reproduce the above copyright notice, this list of conditions and the following
> disclaimer in the documentation and/or other materials provided with the distribution.
>
> Neither the name of Adobe nor the names of its contributors may be used to endorse or promote products derived from
> this software without specific prior written permission.
>
> THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES,
> INCLUDING, BUT NOT LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
> DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
> SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
> SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY,
> WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
> OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

The standard strings, encodings and Expert charsets in `internal/fontdata/cff_gen.go` come from the appendices of
Adobe Technical Note 5176, and the Latin, Expert, Symbol and ZapfDingbats encodings from ISO 32000-1 Annex D.

## Substitute fonts (the `fonts` module)

The nested module `recursiveai.org/go/onepdf/fonts` carries font programs under the SIL Open Font License 1.1. They are
the upstream release files, byte for byte; each licence text is in `fonts/licenses/` and must travel with the fonts. The
root module does not include them. Where they came from, and their hashes, are in `fonts/SOURCE.md`.

- Liberation Sans, Serif and Mono 2.1.5: Digitized data copyright (c) 2010 Google Corporation, with Reserved Font Arimo,
  Tinos and Cousine; copyright (c) 2012 Red Hat, Inc., with Reserved Font Name Liberation.
- Noto Sans Math 3.000: Copyright 2022 The Noto Project Authors (https://github.com/notofonts/math).
- Noto Sans Symbols 2.003 and Noto Sans Symbols 2 2.008: Copyright 2022 The Noto Project Authors
  (https://github.com/notofonts/symbols).

A subset of one of these faces embedded in a document is covered by OFL-FAQ 1.12: the restrictions on modification and
redistribution do not apply to fonts embedded in documents. The subsets carry no `name` table, so no Reserved Font Name
is used. The font programs are never subset, converted or renamed in the module itself.
