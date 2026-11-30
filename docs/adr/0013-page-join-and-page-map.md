# ADR 0013: Joining page texts and mapping offsets to pages lives in `extract`

- Status: Accepted (builds on [ADR 0010](0010-pluggable-pdf-engines.md), whose
  per-page artifacts it joins, and keeps open the layout path of
  [ADR 0011](0011-pdf-word-positions-and-layout-assembly.md))
- Date: 2026-11-29

## Context

[#32](https://github.com/SnapdragonPartners/maestro-cms/issues/32): the PDF
extractor emits one artifact per non-empty page, carrying `pdf.MetaPage`.
Retrieval wants one document text to chunk and a page to cite for each chunk.
So Morris joins the artifacts with a blank line, records each page's byte span
in a `pages.json` file next to the text, and cites each chunk to the page its
first byte is on (`internal/ingest/worker.go`, Morris ADR 0047 §5). That code
has nothing Morris-specific in it, and every consumer that cites pages would
have to write it again.

The design doc for #25 left two questions about this
([§9](../pdf-layout-and-rendering.md#9-keeping-morriss-future-cutover-possible)):
where a page join would live, and whether Morris should get page text from the
layout path (`Layout` and `AssemblePage`) instead of from the extractor.

## Decision

- **`extract` gets a format-neutral page join.** `JoinPages([]PagedText)`
  and `JoinArtifacts(artifacts, pageKey)` return the joined text and a
  `PageMap`. Lookups on the map: `PageAt(offset)` (the page a chunk's first
  byte is on) and `PagesIn(start, end)` (every page a chunk covers). Nothing
  in it is PDF-specific. The caller passes the metadata key
  (`pdf.MetaPage`), so `extract` doesn't import `extract/pdf`, and another
  paged format (PPTX slides) could use it later.
- **The policy is Morris's, unchanged:**
  - empty pages contribute nothing;
  - each range runs to the next range's start, so the separator belongs to
    the page before it, and every byte from the first page onward maps to
    exactly one page;
  - text without a page number contributes text but no range (text before
    the first page maps to page 0; text after a page joins that page's range);
  - all-empty input returns `ErrNoContent`.

  A test checks `JoinArtifacts` against a transcription of Morris's function
  on random inputs.
- **The separator is fixed at `"\n\n"`** (`PageSeparator`), with no option.
  So every page boundary is also a `chunk.Paragraphs` boundary, and a stored
  map doesn't need to record which separator it was built with.
- **`PageMap` is the sidecar format.** It has JSON tags and a `Version`, and
  `Validate(textLen)` checks a stored map before it is trusted. `PageRange` uses
  Morris's field names (`page`, `start`, `end`). Morris writes a bare array
  today, so the stored form changes; Morris has said reindexing is acceptable.
- **Morris stays on the text path; the layout path is deferred.** On the
  extractor's text, the join gives Morris parity. The document-level layout
  helper, word boxes per chunk and dehyphenation (#25 open question 6) matter
  only when a consumer wants citations finer than a page. They wait for that
  request, as range rendering does (design doc §7.4). When they are built,
  the layout path's page texts feed `JoinPages` unchanged, so §9 is answered:
  a direct helper, not a new artifact type from the `Extractor`.

## Consequences

- Consumers get page citations with no new dependency and no change to the
  Registry, `extract/preset` or `pdf.Engine`.
- A citation is page-granular, as today. `PagesIn` lets a consumer store a
  page range per chunk instead of one page. Whether to do that is the
  consumer's schema decision.
- Page numbers are not checked for order or uniqueness; offsets order the
  ranges. The extractor emits pages in order, so this only matters to callers
  that build `PagedText` themselves.
- Unpaged text in between pages joins the range of the page before it.
  Extractors emit either all paged or all unpaged artifacts, so this is
  Morris's behavior kept for parity, not something consumers should rely on.
