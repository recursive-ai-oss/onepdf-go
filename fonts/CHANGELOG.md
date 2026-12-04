# Changelog

All notable changes to this module are documented in this file. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this module adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.0.1]

### Fixed
- The module now requires `recursiveai.org/go/onepdf` v1.0.0, so `go get recursiveai.org/go/onepdf/fonts` works on its own;
  1.0.0 named a version of onepdf that does not exist and resolved only when onepdf v1.0.0 was required beside it.

## [1.0.0]

First release of `recursiveai.org/go/onepdf/fonts`, the substitute fonts for onepdf.

- Liberation Sans, Serif and Mono 2.1.5 stand in for Helvetica and Arial, Times and Courier, in regular, bold, italic and
  bold italic. Noto Sans Math, Noto Sans Symbols and Noto Sans Symbols 2 stand in for Symbol and ZapfDingbats.
- The font programs are the upstream release files, byte for byte, under the SIL Open Font License 1.1; the licence texts,
  sources and SHA-256 sums are in `licenses/`, `SOURCE.md` and `THIRD-PARTY-NOTICES.md`.
- `Register` installs the faces as the default font provider, and `Provider` returns it for one document or one call. An
  unknown font name gets the face its descriptor flags ask for.
- `EmbedSubstituteFonts` on a document can embed subsets of these faces, keeping the document's own widths.
- The root module does not include the fonts, so a program that never imports this module carries none of them.
