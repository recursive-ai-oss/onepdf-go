# Where the fonts came from

Every file in `data/` is a font program from the upstream release below, unchanged. The SHA-256 of each archive is the
value the fonts were taken from; the SHA-256 of each font file is in the table that follows, and the tests compare the
module's copies with it.

| Fonts | Release | SHA-256 of the archive |
|---|---|---|
| Liberation Sans, Serif and Mono 2.1.5 (`Liberation*-*.ttf`) | https://github.com/liberationfonts/liberation-fonts/files/7261482/liberation-fonts-ttf-2.1.5.tar.gz | `7191c669bf38899f73a2094ed00f7b800553364f90e2637010a69c0e268f25d0` |
| Noto Sans Math 3.000 (`NotoSansMath-Regular.ttf`) | https://github.com/notofonts/math/releases/download/NotoSansMath-v3.000/NotoSansMath-v3.000.zip | `ac351837b41f8a897f020b97fb0f075ad574c1e9669fb5839ada1f92fd748356` |
| Noto Sans Symbols 2 2.008 (`NotoSansSymbols2-Regular.ttf`) | https://github.com/notofonts/symbols/releases/download/NotoSansSymbols2-v2.008/NotoSansSymbols2-v2.008.zip | `346c930bbe8eb946701a05c54e9c11a2094dee1d93c387bf1771c0a3e335688f` |
| Noto Sans Symbols 2.003 (`NotoSansSymbols-Regular.ttf`) | https://github.com/notofonts/symbols/releases/download/NotoSansSymbols-v2.003/NotoSansSymbols-v2.003.zip | `0c113cdcf6c31d050b80dac39fba2d804a6985281012e76e9220c0a00da007f3` |

| File | SHA-256 |
|---|---|
| `LiberationMono-BoldItalic.ttf` | `79451f3c09fe25116098853b7a2ca6e2436220ccc11af022979adbcf195be130` |
| `LiberationMono-Bold.ttf` | `bd62a0672d0b9b6710b01df434c80ad54fa5f0835207eb7b17b7a761463067bb` |
| `LiberationMono-Italic.ttf` | `605c01c711b44480a7508d349dfbf3264e81fa43d69e61cfa7d10b86e764c4d1` |
| `LiberationMono-Regular.ttf` | `f2b83c763e8afd21709333370bed4774337fae82267937e2b5aea7e2fbd922c1` |
| `LiberationSans-BoldItalic.ttf` | `698da70fc191cc5f33ad4d6d3fe830fe4624b898ea2e3169955928b7c491f1ee` |
| `LiberationSans-Bold.ttf` | `788abee4c806d660e8aee46689dd8540cd4bb98da03dcc9d171ce3efd99a9173` |
| `LiberationSans-Italic.ttf` | `e5bae5c4cde31f22142753855f4f8fb86da6ff39955ed3c0a11248b0d16948b0` |
| `LiberationSans-Regular.ttf` | `76d04c18ea243f426b7de1f3ad208e927008f961dc5945e5aad352d0dfde8ee8` |
| `LiberationSerif-BoldItalic.ttf` | `f17db8af71e24d2066b587546021d4f0b296be389512b658dec3c09affeb11a7` |
| `LiberationSerif-Bold.ttf` | `d754ba427cfe0bca54ae052384baa8f842da5bd6550ad4da024ac441e7a7d5ce` |
| `LiberationSerif-Italic.ttf` | `0e3dea9f8d613e006ccfa62201f33e265d19167bd0907725c3e145368b04fc2e` |
| `LiberationSerif-Regular.ttf` | `058ea80864aef09a23f45cbec2bb5400bc3dfbdea01c3f10538a21fcb497fb74` |
| `NotoSansMath-Regular.ttf` | `b127e84699212b6b2ef50aff58e0ebebeec04ffe6db1b9eb9e209c8c3d97b4aa` |
| `NotoSansSymbols2-Regular.ttf` | `c4a0a80f0041ce4be81e2478faad22776d23edb98ae3f0d19bd37044820ecf9d` |
| `NotoSansSymbols-Regular.ttf` | `6eea9cb4cd39269ea9f95ba5c2735f80ae74049dfc9e1a7c932a5cfc8f0c3030` |

The licence of each family is in `licenses/`: Liberation (`Liberation-OFL.txt`), Noto Sans Math, Noto Sans Symbols and
Noto Sans Symbols 2. All are the SIL Open Font License 1.1.
