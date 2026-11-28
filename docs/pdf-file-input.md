# Design: file-path input to Poppler

Status: **Proposed.** This is the plan for
[#35](https://github.com/SnapdragonPartners/maestro-cms/issues/35). It records
the review with Morris (decisions on the issue, tracked in Morris as #593 PR 1).
Its decisions will be recorded in ADR 0012, which extends (does not supersede)
[ADR 0010](adr/0010-pluggable-pdf-engines.md) and
[ADR 0011](adr/0011-pdf-word-positions-and-layout-assembly.md). Target release:
v0.10.0, one PR.

## 1. Why

Every PDF path today needs memory proportional to the file's size, several
times over. For a PDF of size S:

1. `pdf.Extractor.Extract` buffers the source with `extract.ReadAll`
   (`extract/pdf/pdf.go`). `Engine.Pages` and `LayoutEngine.Layout` take
   `data []byte`.
2. `popplerexec` pipes those bytes to the child's stdin, with `-` as the input
   argument.
3. Poppler needs random access (the xref table is at the end; objects are
   reached by seeking), so for stdin it caches the whole stream before parsing.

So peak memory is S in the Go heap (plus growth slack) plus S in the child plus
the parse working set. `pdftoppm.Renderer.Render` pipes S to `pdfinfo` and
again to `pdftoppm` for every page.

Streaming stdin would not help: Poppler still buffers its whole input.

### 1.1 Measurements

Peak RSS of the Poppler process alone, Poppler 26.04 on macOS
(`/usr/bin/time -l`), on the 342 MiB (359,075,453-byte) ABBYY-OCR'd scan used
for #25:

| Command | stdin (today) | path |
|---|---|---|
| `pdftotext -q`, text | 912 MB | 15 MB |
| `pdftotext -tsv -cropbox -q`, layout | (not measured) | 15 MB |
| `pdftoppm -f 3 -l 3 -jpeg -r 150`, one page | 991 MB | 135 MB |

On the 29 MiB version of the same scan: 79 MB vs 15 MB for text.

With a path, Poppler's memory tracks page complexity, not file size, and the Go
process never holds the PDF.

### 1.2 The consumer

Morris will raise its PDF upload limit from 50 MiB to about 500 MB (flipbooks).
Its ingest worker has 1 GiB and runs extractions concurrently. Morris's
decision on the issue: the worker gets a **read-only Cloud Storage volume
mount** (file cache disabled) and passes `ExtractFile` a path under it, so
Poppler's seeks become ranged GETs. No `/tmp` stopgap: Cloud Run's `/tmp` is in
memory and concurrent extractions would multiply copies. Mount configuration,
path building, and the concurrency cap are Morris's work, not this library's.

## 2. Scope

In scope:

- `popplerexec` input by path.
- Path methods on the `pdftotext` engine (text and layout) and the `pdftoppm`
  renderer.
- Optional file interfaces in `extract` and `extract/pdf`, and
  `Registry.ExtractFile`.
- A size-scaled timeout option.
- ADR 0012, package docs (including the Cloud Run mount note), tests.

Out of scope:

- A helper that spools an `io.Reader` to a temp file. On Cloud Run `/tmp` is
  memory; the mount is the fix. Callers that want a temp file can write one.
- Passing an open file as an inherited descriptor (`/dev/fd/3` via
  `cmd.ExtraFiles`). See §9.
- Streaming `Pages` output (text output is small next to the input; the layout
  path already streams).
- The `purego` engine stays bytes-only (trusted, small input).
- Range rendering (still deferred, design doc for #25 §7.4).

## 3. `internal/popplerexec`

```go
type Spec struct {
    // ...
    // Stdin is the PDF bytes piped to the child. Exactly one of Stdin and
    // InputPath is set.
    Stdin []byte
    // InputPath is an absolute path to the PDF, passed as a positional
    // argument. The child reads the file itself.
    InputPath string
}

// Input returns the argument that names the input: InputPath, or "-" for stdin.
func (s Spec) Input() string
```

- `run` refuses a Spec with both or neither set, and an `InputPath` that is not
  absolute. These are programming errors inside the module, returned as plain
  errors (no sentinel), and tested.
- With `InputPath`, `cmd.Stdin` stays nil (the child gets `/dev/null`).
- The engines build their arguments with `s.Input()` where they hard-code the
  input `-` today. The output `-` is unchanged:
  - `pdftotext ... <input> -` (output `-` is required, or pdftotext writes
    `<input>.txt` beside a path input);
  - `pdfinfo -f N -l M -box <input>`;
  - `pdftoppm ... <input>` (no output root: the image goes to stdout, verified
    on Poppler 26.04 with a path input).
- Injection: an absolute path starts with `/`, so it can never be read as a
  flag; there is no shell. The `gosec` rationale comment is updated to say so.

## 4. File errors are never malformed sources

Poppler exits 1 when it can't open its input
(`pdftotext /nonexistent.pdf -` → exit 1), which `popplerexec` classifies as a
malformed source. A missing file is an operational condition, not bad input.
Morris has a real case: its importer's rollback can delete a source while an
extraction is running, and must not record that as `corrupt_source`.

A shared internal helper, used by every path method before running anything:

```go
// in extract/pdf/internal/popplerexec (or a sibling internal package)
// CheckFile resolves path with filepath.Abs, opens it for reading, stats the
// open file, and closes it. It returns the absolute path and the size.
func CheckFile(path string) (abs string, size int64, err error)
```

- Missing, unreadable, or not a regular file → the error is returned wrapped,
  keeping the OS error (`errors.Is(err, fs.ErrNotExist)`,
  `errors.Is(err, fs.ErrPermission)` work). Not a regular file (directory,
  FIFO, device) → `extract.ErrNotRegularFile` (new sentinel, §6). None of these
  match `extract.ErrMalformedSource`.
- Symlinks are followed (the check stats the opened file).
- Opening, not just `os.Stat`, so a permission problem is caught here and not
  misreported by Poppler as malformed.

**The window between the check and Poppler's open.** The file can disappear
after the check. So when a path-input run fails with a malformed
classification, the engine checks the file again; if it is now missing,
unreadable, or no longer regular, that file error is returned instead. A file
that changed content (not Morris's case: sources are write-once) is not
detected and may be reported as malformed; the package docs say the file must
not change during a call.

## 5. `extract/pdf`

```go
// FileEngine is an optional interface for engines that can read a PDF from a
// file path themselves, so the caller never buffers it.
type FileEngine interface {
    PagesFile(ctx context.Context, path string) ([]Page, error)
}

// FileLayoutEngine is the file-path counterpart of LayoutEngine.
type FileLayoutEngine interface {
    LayoutFile(ctx context.Context, path string) (*Layout, error)
}
```

`Extractor` implements `extract.FileExtractor`:

```go
func (e Extractor) ExtractFile(ctx context.Context, path, parentID string) ([]content.Artifact, error)
```

- `ErrNoEngine` as today when unconfigured.
- If the engine implements `FileEngine`, call `PagesFile`. Otherwise open the
  file, stat the open file (a non-regular file → `extract.ErrNotRegularFile`;
  OS errors wrapped), read it with `extract.ReadAll`, and call `Pages`. (It
  can't call `popplerexec.CheckFile`: `popplerexec` imports `pdf`.)
- Artifact building is shared with `Extract` (factored into one function), so
  page numbering, normalization, metadata, and `ErrNoContent` are identical.
- Called directly, `ExtractFile` applies no size limit, the same as `Extract`
  called directly. The limit is the Registry's job.

## 6. `extract`

```go
// FileExtractor is an optional interface for extractors that read a source
// from a file path themselves.
type FileExtractor interface {
    ExtractFile(ctx context.Context, path, parentID string) ([]content.Artifact, error)
}

// ErrNotRegularFile is returned when a path names a directory, FIFO, device,
// or anything else that is not a regular file.
var ErrNotRegularFile = errors.New("extract: not a regular file")

func (r *Registry) ExtractFile(ctx context.Context, mediaType content.MediaType,
    path, parentID string, opts ...Option) ([]content.Artifact, error)
```

Order, matching `Extract` where they overlap:

1. `ErrMissingParentID`, media type canonicalization (`ErrInvalidMediaType`),
   lookup (`ErrUnsupportedMediaType`), exactly as `Extract`.
2. Open the file and stat the open file (follows symlinks). Open/stat errors are
   returned wrapped with the OS error; a non-regular file →
   `ErrNotRegularFile`.
3. Size above the effective `MaxBytes` (registry default or per-call option)
   → `SourceTooLargeError`, without reading.
4. If the extractor implements `FileExtractor`: close the file and call
   `ExtractFile(ctx, path, parentID)`. Otherwise call `Extract` on the open file
   through the usual limit reader (so a file that grew after the stat is still
   capped), and close it afterwards.

`extract` stays stdlib-only. `extract/preset` needs no change: the PDF
extractor it registers gains `ExtractFile` automatically.

The size check is against the size at stat time. A file that grows afterwards
can make Poppler read past the limit; with path input that costs disk/GCS
reads, not memory, so this is acceptable and documented.

## 7. Engines

### 7.1 `pdftotext`

```go
var (
    _ pdf.FileEngine       = (*Engine)(nil)
    _ pdf.FileLayoutEngine = (*Engine)(nil)
)
func (e *Engine) PagesFile(ctx context.Context, path string) ([]pdf.Page, error)
func (e *Engine) LayoutFile(ctx context.Context, path string) (*pdf.Layout, error)
```

`Pages`/`PagesFile` and `Layout`/`LayoutFile` each become thin wrappers over
one function that takes an input value (`bytes` or `path+size`), so the two
can't drift. `LayoutFile`'s `pdfinfo` probe uses the path too.

### 7.2 `pdftoppm`

```go
func (r *Renderer) RenderFile(ctx context.Context, path string, o RenderOptions) (*Image, error)
```

Same structure: `Render` and `RenderFile` share one function; option
validation (`ErrInvalidOptions`, `ErrPageOutOfRange` for page < 1) happens
before the file check, as it happens before any subprocess today.

### 7.3 Size-scaled timeout

```go
// pdftotext and pdftoppm
// WithTimeoutPerMiB adds d to each subprocess's timeout for every MiB of input
// (file size, or len(data) for byte input). Default 0: the timeout is the base
// timeout (WithTimeout or DefaultTimeout) regardless of size.
func WithTimeoutPerMiB(d time.Duration) Option
```

- Effective timeout = base + d × ceil(size / MiB).
- Applies to every subprocess of a call (`pdfinfo` too), each separately, as
  the base timeout does today.
- Applies to byte input as well, so the two paths behave the same.
- Overflow: the product saturates at the maximum `time.Duration`; a negative
  `d` is treated as 0.
- Morris asked for this: a single 30 s number is wrong for both 1 MB and
  500 MB files, and the engine's own timeout keeps its classification
  (malformed, "exceeded"), unlike a caller deadline (a context error).

## 8. Documentation

- **ADR 0012**: path input is an additive alternative to stdin (ADR 0010/0011
  chose stdin for simplicity, not as a requirement), with the §1.1 figures; file
  errors are never malformed; the timeout option. Index entry in
  `docs/adr/README.md`.
- **Package docs** (`extract/pdf` and the two engines):
  - When to use the path methods.
  - The file must not change during a call (`pdfinfo` and `pdftotext` each read
    it).
  - **Cloud Run**: `/tmp` is in memory, so a temp copy still counts once
    against the instance. Use a Cloud Storage volume mount, read-only, with the
    file cache disabled (a cache would be in-memory too). Measure the whole
    container: the mount process uses memory of its own. Reads over the mount
    are ranged GETs, so large scans can be slower; use `WithTimeoutPerMiB`.
- The #25 design doc gets a one-line pointer to this one; #32's ADR becomes
  0013 (done on the issue).

## 9. Alternatives considered

- **Stream stdin instead of buffering in Go.** Removes the Go copy only; Poppler
  still buffers its input. Rejected.
- **Inherited descriptor (`/dev/fd/3`).** Would avoid needing a path and close
  the check-then-open window, since every child reads the same open file. But
  it is platform-specific in behaviour (Linux reopens `/dev/fd/N` as a new
  open file description via `/proc`; macOS duplicates the descriptor, sharing
  the offset across concurrent children), and Morris has a path anyway.
  Rejected for now; it can be added later as another input kind.
- **URLs or GCS identifiers.** Poppler's command-line tools read only a local
  file or stdin.
- **Linking Poppler (cgo) with a custom seekable stream.** Gives up the process
  isolation ADR 0010 chose.
- **Spool-to-temp helper in the library.** On Cloud Run it is an in-memory copy
  and invites that mistake; left to callers (§2).

## 10. Testing

Unit (no Poppler needed; fake binaries from `internal/testpdf`):

- `popplerexec`: both/neither input set and a relative `InputPath` are refused;
  with `InputPath` the child receives the path as an argument and no stdin (a
  fake binary that echoes its argv and stdin length).
- `CheckFile` and `Registry.ExtractFile`: missing file (`fs.ErrNotExist`),
  unreadable file (`fs.ErrPermission`, skipped as root), directory and FIFO
  (`ErrNotRegularFile`), symlink followed, relative path resolved; none match
  `ErrMalformedSource`.
- File deleted between the check and the child: a fake binary that deletes the
  file and exits 1 → the file error, not malformed.
- `Registry.ExtractFile`: size above the limit → `SourceTooLargeError` with no
  read (a fake `FileExtractor` that records calls); per-call `WithMaxBytes`;
  fallback for a non-`FileExtractor` (text) extractor gives the same artifacts
  as `Extract`; the limit reader still applies on fallback.
- `Extractor.ExtractFile` with a bytes-only fake engine: falls back to `Pages`.
- Timeout math: base only, per-MiB, rounding up, saturation, negative `d`; and a
  fake binary that sleeps longer than the base but shorter than the scaled
  timeout succeeds.

Integration (skipped without Poppler, as today):

- Path and bytes input give identical results: `Pages`, `Layout` (deep-equal),
  and `Render` (identical image bytes) on the existing `testpdf` fixtures,
  rotations included.
- Heap: a PDF of about 64 MiB built in `t.TempDir()` (testpdf gains a padding
  option: an unreferenced stream object), extracted with `Registry.ExtractFile`.
  Go heap growth (`runtime.ReadMemStats`, after GC, before and after) stays
  under 8 MiB. The same file through `Extract` exceeds 64 MiB, which proves the
  test can fail.

Manual, recorded in ADR 0012: the §1.1 table, plus one run of
`Registry.ExtractFile` on the 342 MiB scan.

Not testable here: Poppler over a Cloud Storage mount. Morris measures that on
its QA worker.

## 11. Delivery

One PR on `feat/pdf-file-input`:

1. `popplerexec` input and the file check.
2. `extract.FileExtractor`, `ErrNotRegularFile`, `Registry.ExtractFile`.
3. `pdf.FileEngine`, `pdf.FileLayoutEngine`, `Extractor.ExtractFile`.
4. `pdftotext` path methods and `pdftoppm.RenderFile`; `WithTimeoutPerMiB`.
5. Tests, ADR 0012, docs.

Release v0.10.0 (additive, no breaking changes).

## 12. Open questions

1. Should `WithTimeoutPerMiB` also exist on `pdf.Extractor` / the Registry, or
   only on the engines? Proposed: engines only (the timeout is an engine
   concern; the Registry knows nothing about subprocesses).
2. Should `CheckFile` live in `popplerexec` or a new `internal/pdffile`?
   Proposed: `popplerexec`, since only the Poppler engines use it, and
   `pdf.Extractor`'s fallback uses `os.Open` directly.
