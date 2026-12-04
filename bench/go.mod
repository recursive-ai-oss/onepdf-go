module recursiveai.org/go/onepdf/bench

go 1.26.1

require (
	github.com/digitorus/pdf v0.3.0
	github.com/digitorus/pdfsign v1.0.0-rc1
	github.com/dslipak/pdf v0.0.2
	github.com/go-pdf/fpdf v0.9.0
	github.com/johnfercher/maroto/v2 v2.4.4
	github.com/ledongthuc/pdf v0.0.0-20261125152515-e8918f005efa
	github.com/pdfcpu/pdfcpu v0.16.4
	github.com/signintech/gopdf v0.38.7
	recursiveai.org/go/onepdf v0.0.0
)

require (
	github.com/boombuler/barcode v1.1.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/digitorus/pkcs7 v0.0.0-20250730155240-ffadbf3f398c // indirect
	github.com/digitorus/timestamp v0.0.0-20250524132541-c45532741eea // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/hhrutter/tiff v1.0.7 // indirect
	github.com/johnfercher/go-tree v1.1.0 // indirect
	github.com/mattetti/filebuffer v1.0.1 // indirect
	github.com/mattn/go-runewidth v0.0.31 // indirect
	github.com/phpdave11/gofpdf v1.4.3 // indirect
	github.com/phpdave11/gofpdi v1.0.15 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/xdg-go/stringprep v1.0.4 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/crypto v0.58.0 // indirect
	golang.org/x/image v0.47.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	recursiveai.org/go/onefont v1.2.0 // indirect
)

replace recursiveai.org/go/onepdf => ../

require recursiveai.org/go/onepdf/fonts v0.0.0

replace recursiveai.org/go/onepdf/fonts => ../fonts
