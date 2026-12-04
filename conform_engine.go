package onepdf

import (
	"context"
	"io"

	"recursiveai.org/go/onepdf/internal/conform"
)

// The onepdf/pdfa and onepdf/pdfua packages work on the checks, repairs and converter in this package through
// conform.Engine. Each function takes the document as any and gives a nil document the argument error every
// other entry point gives.

func init() {
	conform.Engine = conform.Hooks{
		CheckPDFA: func(ctx context.Context, doc any, o conform.PDFA) ([]conform.Violation, error) {
			d, err := conformDoc(doc)
			if err != nil {
				return nil, err
			}
			return d.pdfaCheckContext(ctx, pdfaFromConform(o))
		},
		PreparePDFA: func(ctx context.Context, doc any, o conform.PDFA) ([]conform.Violation, error) {
			d, err := conformDoc(doc)
			if err != nil {
				return nil, err
			}
			return d.pdfaPrepareContext(ctx, pdfaFromConform(o))
		},
		SavePDFA: func(o conform.PDFA, mk func([]conform.Violation) error) any {
			return withPDFAConfig(pdfaFromConform(o), mk)
		},
		CheckUA: func(ctx context.Context, doc any, part int) ([]conform.UAViolation, error) {
			d, err := conformDoc(doc)
			if err != nil {
				return nil, err
			}
			return d.uaCheckContext(ctx, uaPart(part))
		},
		PrepareUA: func(ctx context.Context, doc any, o conform.UA) ([]conform.UAViolation, error) {
			d, err := conformDoc(doc)
			if err != nil {
				return nil, err
			}
			return d.uaPrepareContext(ctx, uaFromConform(o))
		},
		SaveUA: func(o conform.UA, mk func([]conform.UAViolation) error) any {
			return withUAConfig(uaFromConform(o), mk)
		},
		ConvertCheck: convertCheck,
		ConvertDoc: func(ctx context.Context, doc any, w io.Writer, o conform.Convert, mk func([]conform.Violation) error) (*conform.Conversion, error) {
			d, err := conformDoc(doc)
			if err != nil {
				return nil, err
			}
			if err := convertCheck(o); err != nil {
				return nil, err
			}
			return d.convertPDFA(ctx, w, convertFromConform(o, mk))
		},
	}
}

func conformDoc(doc any) (*Document, error) {
	if d, ok := doc.(*Document); ok && d != nil {
		return d, nil
	}
	return nil, argErr("the document is nil")
}
