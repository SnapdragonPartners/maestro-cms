package extract

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/SnapdragonPartners/maestro-cms/content"
)

func writeTemp(t *testing.T, data string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "src.txt")
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// fileStub implements both Extractor and FileExtractor, recording which was
// called and with what.
type fileStub struct {
	gotPath   string
	extracted bool
}

func (s *fileStub) Extract(context.Context, io.Reader, string) ([]content.Artifact, error) {
	s.extracted = true
	return []content.Artifact{TextArtifact("p", "via reader")}, nil
}

func (s *fileStub) ExtractFile(_ context.Context, path, parentID string) ([]content.Artifact, error) {
	s.gotPath = path
	return []content.Artifact{TextArtifact(parentID, "via file")}, nil
}

// readStub is a plain Extractor that returns what it read.
type readStub struct{}

func (readStub) Extract(_ context.Context, r io.Reader, parentID string) ([]content.Artifact, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return []content.Artifact{TextArtifact(parentID, string(b))}, nil
}

func TestOpenRegularFile(t *testing.T) {
	p := writeTemp(t, "hello")
	f, abs, fi, err := OpenRegularFile(p)
	if err != nil {
		t.Fatalf("OpenRegularFile: %v", err)
	}
	defer func() { _ = f.Close() }()
	if abs != p || fi.Size() != 5 {
		t.Errorf("abs %q size %d", abs, fi.Size())
	}
}

func TestOpenRegularFileRelativeAndSymlink(t *testing.T) {
	p := writeTemp(t, "hello")
	link := filepath.Join(t.TempDir(), "link.txt")
	if err := os.Symlink(p, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	f, abs, fi, err := OpenRegularFile(link)
	if err != nil {
		t.Fatalf("symlink: %v", err)
	}
	_ = f.Close()
	if abs != link || fi.Size() != 5 {
		t.Errorf("symlink abs %q size %d", abs, fi.Size())
	}

	t.Chdir(filepath.Dir(p))
	f, abs, _, err = OpenRegularFile(filepath.Base(p))
	if err != nil {
		t.Fatalf("relative: %v", err)
	}
	_ = f.Close()
	if !filepath.IsAbs(abs) || filepath.Base(abs) != filepath.Base(p) {
		t.Errorf("relative resolved to %q", abs)
	}
}

func TestOpenRegularFileErrors(t *testing.T) {
	_, _, _, err := OpenRegularFile(filepath.Join(t.TempDir(), "missing.pdf"))
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrMalformedSource) {
		t.Errorf("missing: %v", err)
	}
	_, _, _, err = OpenRegularFile(t.TempDir())
	if !errors.Is(err, ErrNotRegularFile) || errors.Is(err, ErrMalformedSource) {
		t.Errorf("directory: %v", err)
	}
	if !strings.Contains(err.Error(), "directory") {
		t.Errorf("directory message: %v", err)
	}
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return // no permission bits to test, or root reads everything
	}
	p := writeTemp(t, "secret")
	if cerr := os.Chmod(p, 0); cerr != nil {
		t.Fatal(cerr)
	}
	_, _, _, err = OpenRegularFile(p)
	if !errors.Is(err, fs.ErrPermission) || errors.Is(err, ErrMalformedSource) {
		t.Errorf("unreadable: %v", err)
	}
}

func TestRegistryExtractFileDispatchesToFileExtractor(t *testing.T) {
	stub := &fileStub{}
	r := NewRegistry()
	r.Register("application/pdf", stub)
	p := writeTemp(t, "%PDF")
	arts, err := r.ExtractFile(context.Background(), "application/pdf; charset=binary", p, "rev-1")
	if err != nil {
		t.Fatalf("ExtractFile: %v", err)
	}
	if stub.extracted || stub.gotPath != p || arts[0].Text != "via file" || arts[0].DerivedFrom != "rev-1" {
		t.Errorf("dispatch: extracted=%v path=%q arts=%+v", stub.extracted, stub.gotPath, arts)
	}
}

func TestRegistryExtractFileFallsBackToReader(t *testing.T) {
	r := NewRegistry()
	r.Register(MediaTypeText, readStub{})
	p := writeTemp(t, "plain text")
	got, err := r.ExtractFile(context.Background(), MediaTypeText, p, "rev-1")
	if err != nil {
		t.Fatalf("ExtractFile: %v", err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	want, err := r.Extract(context.Background(), MediaTypeText, f, "rev-1")
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Text != want[0].Text || got[0].Text != "plain text" {
		t.Errorf("fallback %q, Extract %q", got[0].Text, want[0].Text)
	}
}

func TestRegistryExtractFileSizeLimit(t *testing.T) {
	stub := &fileStub{}
	r := NewRegistry(WithMaxBytes(4))
	r.Register("application/pdf", stub)
	p := writeTemp(t, "12345")

	_, err := r.ExtractFile(context.Background(), "application/pdf", p, "rev-1")
	var tooLarge *SourceTooLargeError
	if !errors.Is(err, ErrSourceTooLarge) || !errors.As(err, &tooLarge) || tooLarge.Limit != 4 {
		t.Fatalf("over limit: %v", err)
	}
	if stub.gotPath != "" || stub.extracted {
		t.Error("extractor was called for an oversized file")
	}
	// Per-call override, and exactly at the limit is allowed.
	if _, err := r.ExtractFile(context.Background(), "application/pdf", p, "rev-1", WithMaxBytes(5)); err != nil {
		t.Errorf("at limit: %v", err)
	}
}

// growStub appends to its file before reading it, standing in for a file that
// grows after Registry.ExtractFile checked its size.
type growStub struct{ path string }

func (g growStub) Extract(ctx context.Context, r io.Reader, parentID string) ([]content.Artifact, error) {
	f, err := os.OpenFile(g.path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	_, _ = f.WriteString("grown past the limit")
	_ = f.Close()
	return readStub{}.Extract(ctx, r, parentID)
}

func TestRegistryExtractFileFallbackStillLimitsReads(t *testing.T) {
	p := writeTemp(t, "abc")
	r := NewRegistry(WithMaxBytes(3))
	r.Register(MediaTypeText, growStub{path: p})
	_, err := r.ExtractFile(context.Background(), MediaTypeText, p, "rev-1")
	if !errors.Is(err, ErrSourceTooLarge) {
		t.Fatalf("grown file: %v", err)
	}
}

func TestRegistryExtractFileErrors(t *testing.T) {
	r := NewRegistry()
	r.Register(MediaTypeText, readStub{})
	missing := filepath.Join(t.TempDir(), "missing.txt")

	if _, err := r.ExtractFile(context.Background(), MediaTypeText, missing, ""); !errors.Is(err, ErrMissingParentID) {
		t.Errorf("parent: %v", err)
	}
	if _, err := r.ExtractFile(context.Background(), "not a type", missing, "p"); !errors.Is(err, ErrInvalidMediaType) {
		t.Errorf("invalid type: %v", err)
	}
	if _, err := r.ExtractFile(context.Background(), "image/png", missing, "p"); !errors.Is(err, ErrUnsupportedMediaType) {
		t.Errorf("unsupported: %v", err)
	}
	_, err := r.ExtractFile(context.Background(), MediaTypeText, missing, "p")
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrMalformedSource) {
		t.Errorf("missing: %v", err)
	}
	_, err = r.ExtractFile(context.Background(), MediaTypeText, t.TempDir(), "p")
	if !errors.Is(err, ErrNotRegularFile) {
		t.Errorf("directory: %v", err)
	}
}
