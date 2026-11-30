# Morris: moving from maestro-cms v0.9.0 to v0.11.0

For the Morris team. Morris pins v0.9.0. This note covers what v0.10.0 and
v0.11.0 change for Morris, and how to replace Morris's own page bookkeeping
with the library's ([#32](https://github.com/SnapdragonPartners/maestro-cms/issues/32),
[ADR 0013](adr/0013-page-join-and-page-map.md)). maestro-cms writes this plan;
the Morris PRs are Morris's.

## What changed

The Go API is additive in both releases; no existing call changes. One stored
format does change: the `pages.json` sidecar (see below).

- **v0.10.0, file-path input
  ([#35](https://github.com/SnapdragonPartners/maestro-cms/issues/35),
  [ADR 0012](adr/0012-pdf-file-path-input.md)):** `Registry.ExtractFile`,
  `pdftotext.WithTimeoutPerMiB`, `extract.ErrNotRegularFile`. Morris already
  tracks adopting it (Morris #593). It is independent of this note.
- **v0.11.0, page join (#32):** in package `extract`, `JoinPages`,
  `JoinArtifacts`, `PageMap` (`PageAt`, `PagesIn`, `Validate`), `PageRange`
  and `PageSeparator`.

maestro-cms requires Go 1.26.6 or later; Morris is on 1.26.11.

## Replacing the page bookkeeping

In `internal/ingest/worker.go`:

| Morris today | v0.11.0 |
|---|---|
| `joinExtractedTextWithPages(artifacts)` | `extract.JoinArtifacts(artifacts, pdf.MetaPage)` |
| `artifactPage` | not needed (it's inside `JoinArtifacts`) |
| `[]pageSpan` | `extract.PageMap` (`.Ranges` is `[]extract.PageRange`) |
| `pageForOffset(spans, chunk.StartByte)` | `pages.PageAt(chunk.StartByte)` |
| `len(pageSpans) > 0` (write the sidecar?) | `len(pages.Ranges) > 0` |

The behavior is the same: the same text, the same ranges and the same page for
every offset. maestro-cms tests this against a copy of Morris's functions on
random inputs (`TestJoinArtifactsMatchesMorris`). Error handling is unchanged:
input with no text still returns an error matching `extract.ErrNoContent`.
Morris's join tests can go, or stay as a check on the wiring.

### The `pages.json` sidecar

The stored form changes from a bare array to an object with a version:

```json
{"version":1,"ranges":[{"page":1,"start":0,"end":22},{"page":3,"start":22,"end":40}]}
```

The range fields (`page`, `start`, `end`) are the same as Morris's `pageSpan`.
So existing sidecars can be read without reindexing:

```go
func decodePageMap(data []byte) (extract.PageMap, error) {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '[' { // written before v0.11.0
		var ranges []extract.PageRange
		if err := json.Unmarshal(data, &ranges); err != nil {
			return extract.PageMap{}, err
		}
		return extract.PageMap{Version: extract.PageMapVersion, Ranges: ranges}, nil
	}
	var m extract.PageMap
	err := json.Unmarshal(data, &m)
	return m, err
}
```

The compatibility goes one way only. New code reads old sidecars, but
Morris's v0.9 code can't read the new object form: its `json.Unmarshal` into
`[]pageSpan` fails, and it falls back to page 0 for that revision. During a
rolling deploy, an old worker embedding a revision that a new worker
extracted would cite every chunk to page 0. To avoid that, finish the rollout
before new workers write sidecars (all readers at v0.11.0 first), or reindex
the affected revisions afterwards.

Then call `m.Validate(len(text))` before using the map, and degrade to page 0
on any error, as `readPageSpans` does today. `Validate` also catches a sidecar
that doesn't match its `extracted.txt`. Reindexing everything is also fine,
and then the compatibility branch isn't needed.

### Optional: a page range per chunk

`pages.PagesIn(chunk.StartByte, chunk.EndByte)` returns every page a chunk
covers, so a citation can say "pages 3–4" instead of "page 3". Storing that
means a schema change (a range in place of the single `page` column). It's
Morris's call and isn't needed for parity.

## Error categories

`errorCategory` needs no change. Two optional refinements:

- `pdf.ErrEngineCrashed` (since v0.8.0): Poppler died from a signal. It also
  matches `extract.ErrMalformedSource`, so today it is binned as
  `corrupt_source`. Check it first if operators should see crashes separately.
- `extract.ErrNotRegularFile` and OS errors such as `fs.ErrNotExist`: only once
  Morris uses `ExtractFile`. They are never malformed, so they fall through to
  `internal` unless Morris bins them.

## Not in v0.11.0

Morris stays on the text path (`extract/preset`, pdftotext's default mode).
The layout path (`pdftotext.Layout`, `pdf.AssemblePage`) would allow citations
finer than a page and highlighting. For it, the document-level helper, word
boxes per chunk and dehyphenation are deferred until Morris asks. If it does,
the layout path's page texts go through the same `JoinPages`, so the sidecar
and lookups above don't change.

Page previews (`extract/pdf/pdftoppm`, v0.9.0) also need more in the runtime
image than `pdftotext`: `pdfinfo`, fonts with a fontconfig configuration, and
`poppler-data`. An `ldd`-derived distroless closure doesn't carry them. See
[design doc §12](pdf-layout-and-rendering.md#12-deployment-notes-for-consumers-images)
for the list and a smoke test.
