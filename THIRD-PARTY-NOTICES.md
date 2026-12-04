# Third-party notices

The code of this library is `MIT OR Apache-2.0`. The generated tables in `internal/fontdata` and `internal/textlayout`,
and the data files under `layout/hyphen/data`, are derived from the following public data.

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

## Unicode Character Database

The bidirectional classes and paired brackets (UAX #9) and the presentation-form decompositions in
`internal/textlayout/bidi_data.go` and `internal/textlayout/fold_data.go` are generated from `DerivedBidiClass.txt`,
`BidiBrackets.txt` and `UnicodeData.txt` of Unicode 17.0.0 (https://www.unicode.org/Public/17.0.0/ucd/), under the
Unicode License v3:

> UNICODE LICENSE V3
>
> COPYRIGHT AND PERMISSION NOTICE
>
> Copyright © 1991-2026 Unicode, Inc.
>
> NOTICE TO USER: Carefully read the following legal agreement. BY DOWNLOADING, INSTALLING, COPYING OR OTHERWISE USING DATA FILES, AND/OR SOFTWARE, YOU UNEQUIVOCALLY ACCEPT, AND AGREE TO BE BOUND BY, ALL OF THE TERMS AND CONDITIONS OF THIS AGREEMENT. IF YOU DO NOT AGREE, DO NOT DOWNLOAD, INSTALL, COPY, DISTRIBUTE OR USE THE DATA FILES OR SOFTWARE.
>
> Permission is hereby granted, free of charge, to any person obtaining a copy of data files and any associated documentation (the "Data Files") or software and any associated documentation (the "Software") to deal in the Data Files or Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, and/or sell copies of the Data Files or Software, and to permit persons to whom the Data Files or Software are furnished to do so, provided that either (a) this copyright and permission notice appear with all copies of the Data Files or Software, or (b) this copyright and permission notice appear in associated Documentation.
>
> THE DATA FILES AND SOFTWARE ARE PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT OF THIRD PARTY RIGHTS.
>
> IN NO EVENT SHALL THE COPYRIGHT HOLDER OR HOLDERS INCLUDED IN THIS NOTICE BE LIABLE FOR ANY CLAIM, OR ANY SPECIAL INDIRECT OR CONSEQUENTIAL DAMAGES, OR ANY DAMAGES WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THE DATA FILES OR SOFTWARE.
>
> Except as contained in this notice, the name of a copyright holder shall not be used in advertising or otherwise to promote the sale, use or other dealings in these Data Files or Software without prior written authorization of the copyright holder.

## Hyphenation patterns

The `layout/hyphen` package embeds the TeX hyphenation patterns of the hyph-utf8 project
(https://github.com/hyphenation/tex-hyphen), 26 language files, each under its own permissive licence. The copyright
holders and licence text of every file, verbatim from the file's own header, are in
`layout/hyphen/data/NOTICES.txt`, which travels with the patterns.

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
