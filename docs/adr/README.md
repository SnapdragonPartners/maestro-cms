# Architecture Decision Records

Load-bearing decisions for `maestro-cms`. Do not "fix" a deliberate limitation
described in an ADR without superseding it.

- [0001](0001-consume-maestro-llms-embedding-interface.md) — Consume the
  maestro-llms embedding interface directly; do not define our own.
- [0002](0002-token-estimation-belongs-in-maestro-llms.md) — Token estimation
  lives in maestro-llms; no `tokens` package here.
- [0003](0003-content-as-single-parent-provenance-tree.md) — Content is a
  single-parent provenance tree of Source + Artifacts.
- [0004](0004-embed-is-a-runner-over-a-pure-chunker.md) — `embed` is an
  orchestration runner over a pure `chunk`.
- [0005](0005-defer-graph-engine-to-v2.md) — Defer the graph engine to v2; v1
  content needs only stable IDs.
- [0006](0006-optional-adapters-as-subpackages.md) — Optional adapters live in
  subpackages; core stays dependency-free.
- [0007](0007-pdf-extraction-watchdog-stopgap.md) — PDF extraction watchdog
  stopgap (superseded by ADR 0010).
- [0008](0008-markdown-verbatim-and-heading-chunking.md) — Markdown is extracted
  verbatim and chunked by heading (ancestry deferred to the graph).
- [0009](0009-spreadsheet-xlsx-ingestion.md) — Spreadsheet (XLSX) ingestion:
  faithful extraction in the library, semantics in the app (deferred).
- [0010](0010-pluggable-pdf-engines.md) — PDF extraction uses pluggable engines;
  out-of-process pdftotext recommended, pure-Go fallback, no unsafe default.
- [0011](0011-pdf-word-positions-and-layout-assembly.md) — PDF word positions
  come from pdftotext -tsv plus pdfinfo; page text is assembled by a pure
  function; pages render via pdftoppm sized from the same pdfinfo geometry
  (extends 0010).
- [0012](0012-pdf-file-path-input.md) — Poppler can read a PDF by file path
  (`Registry.ExtractFile`, `PagesFile`, `LayoutFile`, `RenderFile`), so memory
  doesn't scale with file size; file errors are never malformed (extends 0010,
  0011).
- [0013](0013-page-join-and-page-map.md) — page texts join in `extract`
  (`JoinPages`, `JoinArtifacts`) with a fixed `"\n\n"` and a versioned
  `PageMap` (`PageAt`, `PagesIn`) using Morris's span policy; the layout path
  for Morris is deferred (builds on 0010).
