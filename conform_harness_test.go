package onepdf

import (
	"bytes"
	"context"
	"errors"
	"io"
)

// The tests of the PDF/A and PDF/UA engine drive it directly, without the onepdf/pdfa and onepdf/pdfua
// packages, which import this one. The public packages have their own tests.

type pdfaTestOpt func(*pdfaConfig)

func pdfaTestConfig(opts []pdfaTestOpt) pdfaConfig {
	var c pdfaConfig
	for _, o := range opts {
		o(&c)
	}
	return c
}

func testPDFAPart(p pdfaPart) pdfaTestOpt { return func(c *pdfaConfig) { c.Part = p } }

var errPDFATest = errors.New("pdfa test refusal")

type pdfaTestError struct{ Violations []pdfaViolation }

func (e *pdfaTestError) Error() string        { return "pdfa test refusal" }
func (e *pdfaTestError) Is(target error) bool { return target == errPDFATest }

func pdfaTestMake(vs []pdfaViolation) error { return &pdfaTestError{Violations: vs} }

func (d *Document) checkPDFA(opts ...pdfaTestOpt) []pdfaViolation {
	vs, _ := d.pdfaCheckContext(context.Background(), pdfaTestConfig(opts))
	return vs
}

func (d *Document) checkPDFAContext(ctx context.Context, opts ...pdfaTestOpt) ([]pdfaViolation, error) {
	return d.pdfaCheckContext(ctx, pdfaTestConfig(opts))
}

func (d *Document) preparePDFAContext(ctx context.Context, opts ...pdfaTestOpt) ([]pdfaViolation, error) {
	return d.pdfaPrepareContext(ctx, pdfaTestConfig(opts))
}

func withPDFATest(opts ...pdfaTestOpt) SaveOption {
	return withPDFAConfig(pdfaTestConfig(opts), pdfaTestMake)
}

// testConvert opens src for editing and converts it, as pdfa.Convert does.
func testConvert(ctx context.Context, w io.Writer, src []byte, id []byte) (*pdfaConversion, error) {
	d, err := OpenBytes(src, WithEditing())
	if err != nil {
		return nil, err
	}
	defer d.Close()
	cfg := convertConfig{substitute: true, unknown: true, removeForb: true, id: id, mk: pdfaTestMake}
	return d.convertPDFA(ctx, w, cfg)
}

type uaTestOpt func(*uaConfig)

func uaTestConfig(opts []uaTestOpt) uaConfig {
	var c uaConfig
	for _, o := range opts {
		o(&c)
	}
	c.Part = c.Part.norm()
	return c
}

func testUAPart(p uaPart) uaTestOpt     { return func(c *uaConfig) { c.Part = p } }
func testUALanguage(l string) uaTestOpt { return func(c *uaConfig) { c.Language = l } }
func testUARemoveNotdef() uaTestOpt     { return func(c *uaConfig) { c.RemoveInvisibleNotdef = true } }
func testUANoLibraryFonts() uaTestOpt {
	return func(c *uaConfig) { c.LeaveStandardFontsUnembedded = true }
}

var errUATest = errors.New("pdfua test refusal")

type uaTestError struct{ Violations []uaViolation }

func (e *uaTestError) Error() string {
	msg := "pdfua test refusal:"
	for _, v := range e.Violations {
		msg += " [PDF/UA-" + itoa(v.Part) + " " + v.Clause + ": " + v.Message + "]"
	}
	return msg
}
func (e *uaTestError) Is(target error) bool { return target == errUATest }

func uaTestMake(vs []uaViolation) error { return &uaTestError{Violations: vs} }

func (d *Document) checkPDFUA(part uaPart) []uaViolation {
	v, _ := d.uaCheckContext(context.Background(), part.norm())
	return v
}

func (d *Document) preparePDFUA(opts ...uaTestOpt) ([]uaViolation, error) {
	return d.uaPrepareContext(context.Background(), uaTestConfig(opts))
}

func withPDFUATest(opts ...uaTestOpt) SaveOption { return withUAConfig(uaTestConfig(opts), uaTestMake) }

var _ = bytes.NewReader
