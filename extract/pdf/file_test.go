package pdf_test

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/SnapdragonPartners/maestro-cms/extract"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf/internal/testpdf"
)

var _ extract.FileExtractor = pdf.Extractor{}

// bytesEngine records the bytes Pages received.
type bytesEngine struct{ got *[]byte }

func (bytesEngine) Name() string { return "bytes" }
func (b bytesEngine) Pages(_ context.Context, data []byte) ([]pdf.Page, error) {
	*b.got = data
	return []pdf.Page{{Number: 1, Text: "from bytes"}}, nil
}

// fileEngine implements FileEngine and records the path; its Pages must not be
// used for file input.
type fileEngine struct{ gotPath *string }

func (fileEngine) Name() string { return "file" }
func (fileEngine) Pages(context.Context, []byte) ([]pdf.Page, error) {
	return nil, errors.New("Pages called for file input")
}
func (f fileEngine) PagesFile(_ context.Context, path string) ([]pdf.Page, error) {
	*f.gotPath = path
	return []pdf.Page{{Number: 2, Text: "  from file  "}, {Number: 3, Text: ""}}, nil
}

func TestExtractFileUsesFileEngine(t *testing.T) {
	var got string
	p := testpdf.WriteFile(t, []byte("%PDF"))
	arts, err := pdf.New(pdf.WithEngine(fileEngine{gotPath: &got})).ExtractFile(context.Background(), p, "rev-1")
	if err != nil {
		t.Fatalf("ExtractFile: %v", err)
	}
	if got != p {
		t.Errorf("path %q", got)
	}
	// Same artifact building as Extract: normalized, blank page dropped, metadata.
	if len(arts) != 1 || arts[0].Text != "from file" || arts[0].Metadata[pdf.MetaPage] != "2" ||
		arts[0].Metadata[pdf.MetaEngine] != "file" || arts[0].DerivedFrom != "rev-1" {
		t.Errorf("arts = %+v", arts)
	}
}

func TestExtractFileFallsBackToPages(t *testing.T) {
	var got []byte
	p := testpdf.WriteFile(t, []byte("%PDF-bytes"))
	arts, err := pdf.New(pdf.WithEngine(bytesEngine{got: &got})).ExtractFile(context.Background(), p, "rev-1")
	if err != nil {
		t.Fatalf("ExtractFile: %v", err)
	}
	if string(got) != "%PDF-bytes" || arts[0].Text != "from bytes" {
		t.Errorf("got %q, arts %+v", got, arts)
	}
}

func TestExtractFileErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.pdf")
	if _, err := pdf.New().ExtractFile(context.Background(), missing, "p"); !errors.Is(err, pdf.ErrNoEngine) {
		t.Errorf("no engine: %v", err)
	}
	var got []byte
	_, err := pdf.New(pdf.WithEngine(bytesEngine{got: &got})).ExtractFile(context.Background(), missing, "p")
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, extract.ErrMalformedSource) {
		t.Errorf("missing: %v", err)
	}
	_, err = pdf.New(pdf.WithEngine(bytesEngine{got: &got})).ExtractFile(context.Background(), t.TempDir(), "p")
	if !errors.Is(err, extract.ErrNotRegularFile) {
		t.Errorf("directory: %v", err)
	}
}

func TestExtractFileAllBlankIsNoContent(t *testing.T) {
	p := testpdf.WriteFile(t, []byte("%PDF"))
	e := pdf.New(pdf.WithEngine(fakeEngine{pages: []pdf.Page{{Number: 1, Text: "  "}}}))
	if _, err := e.ExtractFile(context.Background(), p, "p"); !errors.Is(err, extract.ErrNoContent) {
		t.Errorf("err = %v", err)
	}
}
