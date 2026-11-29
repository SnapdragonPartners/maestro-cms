# ADR 0012: Poppler can read a PDF by file path, so memory doesn't scale with file size

- Status: Accepted (extends [ADR 0010](0010-pluggable-pdf-engines.md) and
  [ADR 0011](0011-pdf-word-positions-and-layout-assembly.md); supersedes
  neither)
- Date: 2026-11-28

## Context

[#35](https://github.com/SnapdragonPartners/maestro-cms/issues/35): every PDF
path piped the whole file to Poppler on stdin after buffering it in Go. Poppler
needs random access, so given stdin it buffers its whole input too. Peak memory
was a few times the file's size. Morris is raising its PDF limit from 50 MiB to
about 500 MB on a 1 GiB ingest worker that runs extractions concurrently.

ADR 0010 and 0011 chose stdin for simplicity; neither requires it. The plan,
its review, and Morris's deployment decisions are in
[`docs/pdf-file-input.md`](../pdf-file-input.md).

Measured on a 342 MiB scanned PDF (Poppler 26.04, macOS, peak RSS):

| | stdin | path |
|---|---|---|
| `pdftotext`, text | 912 MB | 15 MB |
| `pdftotext -tsv`, layout | not measured | 15 MB |
| `pdftoppm`, one page as JPEG | 991 MB | 135 MB |
| `Registry.Extract` vs `Registry.ExtractFile`, whole process | 912 MB, 818 MiB allocated in Go, 4.3 s | 15 MB, 2 MiB allocated, 0.8 s |

## Decision

- **Path input is additive.** Engines and the renderer gain path methods
  beside the byte methods, which are unchanged:
  `pdftotext.PagesFile`/`LayoutFile` (optional interfaces `pdf.FileEngine`
  and `pdf.FileLayoutEngine`) and `pdftoppm.RenderFile`. `pdf.Extractor`
  implements the optional `extract.FileExtractor`, and
  `extract.Registry.ExtractFile` dispatches to it, falling back to `Extract` on
  the open file (through the usual limit reader) for extractors without it.
  `purego` stays bytes-only.
- **The size limit is checked from the file's size**, without reading it.
- **The input kind is explicit** in the internal subprocess plumbing (bytes or
  an absolute path), so nil or empty bytes stay byte input and keep their
  malformed classification. An absolute path starts with `/`, so it can't be
  read as a flag; there is still no shell.
- **File errors are never malformed sources.** One exported helper,
  `extract.OpenRegularFile`, resolves the path, rejects anything but a regular
  file (`extract.ErrNotRegularFile`) **before** opening it, opens with
  `O_NONBLOCK`, and checks the open file is the one it stat'ed (a path
  replaced in between also returns `ErrNotRegularFile`, saying the file
  changed). Opening a FIFO
  with no writer would otherwise block in `open(2)`, where no context or
  timeout reaches. Missing or unreadable files return the OS error wrapped.
  Poppler exits 1 for a file it can't open, the same as for a broken PDF, so
  after a malformed failure on a path input the file is checked again and its
  error, if any, wins (a file deleted mid-run).
- **Timeouts can scale with size:** `WithTimeoutPerMiB(d)` on both packages
  makes each subprocess's timeout base + d × ceil(size / MiB), saturating the
  whole sum at the largest duration. Off by default.
- **No spool-to-temp helper.** Callers that hold only a reader write their own
  temp file if they want one.

## Consequences

- The file must not change during a call: `pdfinfo` and `pdftotext` (or
  `pdftoppm`) each read it. A content change is not detected and may be
  reported as malformed. Morris's sources are write-once.
- The size check happens at open. Poppler may read a file that grows
  afterwards past the limit, costing reads, not memory. The PDF extractor's
  fallback for engines without path support (`purego`) does buffer the file,
  so it reads no more than the size it saw when it opened the file and fails
  if the file grew. Only growth between the Registry's check and that open, a
  narrow window the "must not change" rule already covers, can pass the
  limit.
- `O_NONBLOCK` comes from `syscall`; the module is Unix-first (as
  `popplerexec`'s use of `syscall.WaitStatus` already was), though it still
  builds for Windows.
- **Deployment (Cloud Run):** `/tmp` is in memory, so a temp copy still costs
  the file's size once. The intended setup is a Cloud Storage volume mount,
  read-only, with its file cache disabled (the cache would be in memory too);
  Poppler's reads become ranged requests. The mount process uses memory of its
  own, and reads over it can be slower, hence the per-MiB timeout. Not
  measured here; Morris measures it on its QA worker.

## Alternatives considered

- **Stream stdin instead of buffering in Go:** removes the Go copy only;
  Poppler still buffers its input.
- **Inherited descriptor (`/dev/fd/3`):** avoids needing a path, but
  `/dev/fd/N` behaves differently on Linux (a new open file description) and
  macOS (a shared offset across children), and Morris has a path.
- **URLs or GCS identifiers:** Poppler's command-line tools read only a local
  file or stdin.
- **Linking Poppler with a custom seekable stream:** gives up the process
  isolation ADR 0010 chose.
