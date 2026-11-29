package extract

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/SnapdragonPartners/maestro-cms/content"
)

// ErrNotRegularFile is returned when a path names a directory, FIFO, device,
// socket or anything else that is not a regular file. File inputs must be
// regular files: a pipe or device has no size to check and can't be read with
// random access. It is also returned when the path was replaced by a different
// file between OpenRegularFile's check and its open; the message says
// "changed while it was opened" in that case. Either way the input can't be
// trusted to be the regular file that was checked.
var ErrNotRegularFile = errors.New("extract: not a regular file")

// FileExtractor is an optional interface for extractors that can read a source
// from a file path themselves, so the caller never buffers it (the PDF
// extractor hands the path to Poppler, which reads only what it needs).
// Registry.ExtractFile uses it when the registered extractor implements it.
//
// path is absolute and names a regular file. Called directly, ExtractFile
// applies no size limit, the same as Extract called directly.
type FileExtractor interface {
	ExtractFile(ctx context.Context, path, parentID string) ([]content.Artifact, error)
}

// OpenRegularFile opens path for reading and returns the open file, its
// absolute path and its info. path is resolved with filepath.Abs, and symlinks
// are followed.
//
// It never blocks: anything that is not a regular file is rejected with
// ErrNotRegularFile before it is opened (opening a FIFO that has no writer
// would block in open(2), which no context or timeout can interrupt), and the
// open itself is non-blocking in case the path is swapped for a FIFO after the
// check. The open file must be the file that was checked; if the path was
// replaced in between, it returns ErrNotRegularFile saying the file changed.
//
// A missing or unreadable file returns the OS error wrapped, so errors.Is with
// fs.ErrNotExist or fs.ErrPermission works. No error it returns matches
// ErrMalformedSource: a file that can't be opened says nothing about its
// contents.
func OpenRegularFile(path string) (f *os.File, abs string, fi fs.FileInfo, err error) {
	abs, err = filepath.Abs(path)
	if err != nil {
		return nil, "", nil, fmt.Errorf("extract: resolve path: %w", err)
	}
	before, err := os.Stat(abs)
	if err != nil {
		return nil, "", nil, fmt.Errorf("extract: %w", err)
	}
	if !before.Mode().IsRegular() {
		return nil, "", nil, notRegular(abs, before)
	}
	// O_NONBLOCK has no effect on a regular file's reads; it only stops an open
	// of a FIFO (swapped in after the Stat) from waiting for a writer.
	f, err = os.OpenFile(abs, os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // opening the caller's path is the point
	if err != nil {
		return nil, "", nil, fmt.Errorf("extract: %w", err)
	}
	fi, err = f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, "", nil, fmt.Errorf("extract: %w", err)
	}
	if !fi.Mode().IsRegular() || !os.SameFile(before, fi) {
		_ = f.Close()
		return nil, "", nil, fmt.Errorf("%w: %s changed while it was opened", ErrNotRegularFile, abs)
	}
	return f, abs, fi, nil
}

func notRegular(abs string, fi fs.FileInfo) error {
	return fmt.Errorf("%w: %s is %s", ErrNotRegularFile, abs, describeMode(fi.Mode()))
}

func describeMode(m fs.FileMode) string {
	switch {
	case m.IsDir():
		return "a directory"
	case m&fs.ModeNamedPipe != 0:
		return "a named pipe"
	case m&fs.ModeSocket != 0:
		return "a socket"
	case m&fs.ModeDevice != 0:
		return "a device"
	default:
		return "not a regular file (" + m.Type().String() + ")"
	}
}

// ExtractFile extracts the file at path, which must be a regular file
// (symlinks are followed; a relative path is resolved against the working
// directory). It is Extract for sources that are already on disk or on a
// mounted bucket.
//
// The checks match Extract's (ErrMissingParentID, ErrInvalidMediaType,
// ErrUnsupportedMediaType), and then:
//
//   - The file is opened with OpenRegularFile: a missing or unreadable file
//     returns the OS error wrapped; anything but a regular file returns
//     ErrNotRegularFile. It never blocks.
//   - A file larger than the size limit (WithMaxBytes, per call or on the
//     Registry) returns ErrSourceTooLarge without being read.
//   - An extractor that implements FileExtractor gets the absolute path and
//     reads the file itself. Any other extractor gets the open file through
//     Extract's usual limit reader, so a file that grew after the size check is
//     still capped.
//
// The size is checked when the file is opened. A FileExtractor may read a file
// that grows afterwards past the limit; for path input that costs reads, not
// memory. The file must not change during the call.
func (r *Registry) ExtractFile(ctx context.Context, mediaType content.MediaType, path, parentID string, opts ...Option) ([]content.Artifact, error) {
	if parentID == "" {
		return nil, ErrMissingParentID
	}
	cfg := options{maxBytes: r.maxBytes}
	for _, fn := range opts {
		fn(&cfg)
	}
	key, err := canonicalMediaType(mediaType)
	if err != nil {
		return nil, err
	}
	e, ok := r.extractors[key]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedMediaType, key)
	}
	f, abs, fi, err := OpenRegularFile(path)
	if err != nil {
		return nil, err
	}
	if fi.Size() > cfg.maxBytes {
		_ = f.Close()
		return nil, &SourceTooLargeError{Limit: cfg.maxBytes}
	}
	if fe, ok := e.(FileExtractor); ok {
		_ = f.Close()
		return fe.ExtractFile(ctx, abs, parentID) //nolint:wrapcheck // pure dispatch, as in Extract
	}
	defer func() { _ = f.Close() }()
	return e.Extract(ctx, &limitReader{r: f, remaining: cfg.maxBytes, limit: cfg.maxBytes}, parentID) //nolint:wrapcheck // pure dispatch, as in Extract
}
