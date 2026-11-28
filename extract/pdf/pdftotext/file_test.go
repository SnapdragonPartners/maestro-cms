package pdftotext_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/SnapdragonPartners/maestro-cms/extract"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf/internal/testpdf"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf/pdftotext"
)

var (
	_ pdf.FileEngine       = (*pdftotext.Engine)(nil)
	_ pdf.FileLayoutEngine = (*pdftotext.Engine)(nil)
)

// ---- real Poppler: path and bytes agree ---------------------------------

func TestRealPagesFileMatchesPages(t *testing.T) {
	needPoppler(t)
	docs := map[string][]byte{
		"statement": makeStatementPDF(),
		"multipage": makePDF("BT /F1 12 Tf 72 700 Td (first page) Tj ET\n", "", "BT /F1 12 Tf 72 700 Td (third page) Tj ET\n"),
	}
	for name, data := range docs {
		for _, e := range []*pdftotext.Engine{pdftotext.New(), pdftotext.New(pdftotext.WithLayout())} {
			t.Run(name+"/"+e.Mode(), func(t *testing.T) {
				want, err := e.Pages(context.Background(), data)
				if err != nil {
					t.Fatal(err)
				}
				got, err := e.PagesFile(context.Background(), testpdf.WriteFile(t, data))
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("PagesFile = %+v\nPages     = %+v", got, want)
				}
			})
		}
	}
}

func TestRealLayoutFileMatchesLayout(t *testing.T) {
	needPoppler(t)
	for name, data := range map[string][]byte{
		"statement": makeStatementPDF(),
		"rotations": testpdf.Build(testpdf.RotationPages()...),
	} {
		t.Run(name, func(t *testing.T) {
			e := pdftotext.New()
			want, err := e.Layout(context.Background(), data)
			if err != nil {
				t.Fatal(err)
			}
			got, err := e.LayoutFile(context.Background(), testpdf.WriteFile(t, data))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("LayoutFile differs from Layout")
			}
		})
	}
}

// Empty byte input keeps its classification: Poppler rejects it as malformed.
func TestRealEmptyBytesMalformed(t *testing.T) {
	needPoppler(t)
	e := pdftotext.New()
	for _, data := range [][]byte{nil, {}} {
		if _, err := e.Pages(context.Background(), data); !errors.Is(err, extract.ErrMalformedSource) {
			t.Errorf("Pages(%v): %v", data, err)
		}
		if _, err := e.Layout(context.Background(), data); !errors.Is(err, extract.ErrMalformedSource) {
			t.Errorf("Layout(%v): %v", data, err)
		}
	}
	// An empty file is a malformed PDF too, not a file error.
	if _, err := e.PagesFile(context.Background(), testpdf.WriteFile(t, nil)); !errors.Is(err, extract.ErrMalformedSource) {
		t.Errorf("PagesFile(empty file): %v", err)
	}
}

// ---- file errors are never malformed -----------------------------------

func TestPagesFileAndLayoutFileErrors(t *testing.T) {
	e := pdftotext.New(pdftotext.WithBinary(fakeBin(t, "pdftotext", "exit 1")), pdftotext.WithPdfinfoBinary(fakeInfo(t, 1)))
	missing := filepath.Join(t.TempDir(), "missing.pdf")
	calls := map[string]func(string) error{
		"PagesFile":  func(p string) error { _, err := e.PagesFile(context.Background(), p); return err },
		"LayoutFile": func(p string) error { _, err := e.LayoutFile(context.Background(), p); return err },
	}
	for name, call := range calls {
		if err := call(missing); !errors.Is(err, fs.ErrNotExist) || errors.Is(err, extract.ErrMalformedSource) {
			t.Errorf("%s missing: %v", name, err)
		}
		if err := call(t.TempDir()); !errors.Is(err, extract.ErrNotRegularFile) || errors.Is(err, extract.ErrMalformedSource) {
			t.Errorf("%s directory: %v", name, err)
		}
	}
}

// A file deleted while Poppler runs is reported as gone, not as a broken PDF.
func TestPagesFileDeletedDuringRun(t *testing.T) {
	p := testpdf.WriteFile(t, []byte("%PDF"))
	// pdftotext's input is the second-to-last argument (the last is "-").
	bin := fakeBin(t, "pdftotext", `for a; do prev=$last; last=$a; done; rm -f "$prev"; exit 1`)
	_, err := pdftotext.New(pdftotext.WithBinary(bin)).PagesFile(context.Background(), p)
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, extract.ErrMalformedSource) {
		t.Errorf("err = %v", err)
	}
}

// ---- size-scaled timeout -----------------------------------------------

func TestTimeoutPerMiB(t *testing.T) {
	p := testpdf.WriteFile(t, []byte("%PDF"))
	bin := fakeBin(t, "pdftotext", `sleep 1; printf 'slow\f'`)

	base := pdftotext.New(pdftotext.WithBinary(bin), pdftotext.WithTimeout(200*time.Millisecond))
	if _, err := base.PagesFile(context.Background(), p); !errors.Is(err, extract.ErrMalformedSource) {
		t.Fatalf("base timeout should fire: %v", err)
	}
	scaled := pdftotext.New(pdftotext.WithBinary(bin), pdftotext.WithTimeout(200*time.Millisecond),
		pdftotext.WithTimeoutPerMiB(5*time.Second))
	pages, err := scaled.PagesFile(context.Background(), p)
	if err != nil || len(pages) != 1 || pages[0].Text != "slow" {
		t.Fatalf("scaled timeout: %v %+v", err, pages)
	}
	// Byte input scales the same way.
	if _, err := scaled.Pages(context.Background(), []byte("%PDF")); err != nil {
		t.Errorf("scaled timeout, bytes: %v", err)
	}
}

// ---- memory: path input doesn't allocate the file ------------------------

// TestRegistryExtractFileDoesNotBufferPDF checks the point of file input: the
// Go process doesn't allocate the PDF. It measures TotalAlloc (cumulative
// bytes allocated) during the call, so a transient buffer counts even though
// it is garbage by the time the call returns. The positive control runs the
// same file through the buffered path to show the measurement catches it.
func TestRegistryExtractFileDoesNotBufferPDF(t *testing.T) {
	needPoppler(t)
	const pad = 64 << 20
	p := filepath.Join(t.TempDir(), "big.pdf")
	data := testpdf.BuildPadded(pad, testpdf.Page{Content: "BT /F1 12 Tf 72 700 Td (padded) Tj ET\n"})
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	data = nil //nolint:ineffassign,wastedassign // drop the builder's buffer before measuring
	_ = data

	r := extract.NewRegistry(extract.WithMaxBytes(1 << 30))
	r.Register(pdf.MediaType, pdf.New(pdf.WithEngine(pdftotext.New())))

	alloc := func(fn func() error) uint64 {
		t.Helper()
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if err := fn(); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}

	byPath := alloc(func() error {
		arts, err := r.ExtractFile(context.Background(), pdf.MediaType, p, "rev")
		if err == nil && (len(arts) != 1 || arts[0].Text != "padded") {
			t.Errorf("arts = %+v", arts)
		}
		return err
	})
	if byPath > 16<<20 {
		t.Errorf("ExtractFile allocated %d MiB; want under 16 MiB", byPath>>20)
	}

	buffered := alloc(func() error {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		_, err = r.Extract(context.Background(), pdf.MediaType, f, "rev")
		return err
	})
	if buffered <= pad {
		t.Errorf("control: buffered Extract allocated only %d MiB; the measurement can't detect buffering", buffered>>20)
	}
	t.Logf("allocated: ExtractFile %d KiB, Extract %d MiB", byPath>>10, buffered>>20)
}
