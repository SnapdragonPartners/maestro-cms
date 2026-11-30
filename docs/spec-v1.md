# Maestro CMS Spec v1

Status: Draft (revised 2026-05-30 after grounding the original draft against the
`maestro`, `maestro-llms`, `morris`, and `cooper` repositories)

The load-bearing decisions in this spec are recorded as ADRs under
[`docs/adr/`](adr/README.md) and are referenced inline. Read those for the full
rationale.

## 1. Purpose

Maestro CMS is a shared Go library for document, media, and knowledge engines.

It should extract reusable content primitives from Morris and Maestro, support
Cooper as a new product application, and remain open-source in the same spirit as
`github.com/SnapdragonPartners/maestro-llms`.

The goal is explicitly to **get ahead of duplication**. Embedding contracts have
already been re-implemented independently in Morris; tokenization exists in two
places; content modeling is about to be re-derived per app. This library defines
the boundaries proactively so the apps can be refactored onto it, rather than
codifying the apps as they happen to be today.

## 2. Initial Consumers

A note on maturity, because it shapes how much weight each repo's current code
should carry:

- **`maestro-llms`** is the only stable sibling — freshly extracted and tested. We
  build on it and extend it. (See §8 for a work request we are sending its way.)
- **`maestro`** is a battle-tested app, but its `knowledge`/graph component is its
  least mature and optional part. It is a source of ideas, not proven content code.
- **`morris`** is early in development. Its extraction/chunking/storage code is
  clean and reusable, but its chunker is not yet wired into production, and its
  embedding interface is duplicative (see ADR 0001).
- **`cooper`** is a concept: a README, no code. It cannot yet validate any boundary;
  it informs requirements, not interfaces.

### Morris

High-security document ingestion and retrieval for family offices.

Reusable pieces (verified):

- MIME-aware text extraction (`internal/extract`) — clean, zero Morris coupling.
- A prose chunker (`internal/chunk`) — clean, but **not yet used in production**;
  treat its API as unvalidated.
- An object-store interface over GCS (`internal/storage`) — clean; path
  conventions live in the ingest worker, not the interface.
- An embedding abstraction over `maestro-llms` (`internal/embeddings`) — a
  near-clone of the `maestro-llms` contract plus an adapter. This is the
  duplication we are removing (ADR 0001).

Morris concerns that stay in Morris: family-office group ACLs, admin/system
privilege separation, handling classification, admin confirmation before active
revision swap, audit/citation retention, per-client deployment, the ingestion
worker, and the document/revision schema.

### Cooper

A lightweight multi-tenant CMS with an integrated chatbot. Currently a concept.

The one strong signal in its README: the first content model is a **sports
league/team** shape, generalizing later — *not* a generic tenant/collection
abstraction. So v1 must not bake generic-tenant assumptions into the core.

Cooper-shaped requirements it will eventually impose (all app-owned): tenant
hierarchy, subscription/billing, access models (public/free/member/paid),
content grouping (collections, bundles, teams, seasons), custom-domain
publishing, and product analytics.

### Maestro

Has a project knowledge-graph system: DOT parsing, schema validation, SQLite FTS5
indexing/retrieval, and story-scoped knowledge packs (`pkg/knowledge`, zero
coupling to Maestro internals; `.maestro/knowledge.dot` is optional). It also has
a tiktoken-based token counter (`pkg/utils/tiktoken.go`).

Maestro's graph informs the v2 graph primitive (ADR 0005), not v1. Its token
counter is superseded by the estimator that already exists in `maestro-llms`
(`middleware.TokenEstimator`; ADR 0002), not a `maestro-cms` package. Maestro concerns that stay in Maestro: agent state machines,
story/session lifecycle, workspace layout, toolloop effects, the MCP server, and
the architecture-knowledge ontology itself.

## 3. Core Design Principles

1. The core library is product-neutral and storage-neutral.
2. Applications own authorization, tenancy, subscriptions, audit policy, grouping
   taxonomy, and persistence/schema. The library carries values; apps persist them.
3. **No domain persistence in the library.** No DB schemas, and no tenant,
   content, revision, or job state — each app owns those (Morris on Postgres/sqlc,
   Maestro on SQLite, Cooper TBD). The library returns values; apps persist them.
   The `store` object-store adapters are *not* an exception to this: they are byte
   primitives that read/write opaque bytes (raw sources, derived blobs) behind a
   narrow `Get/Put/Delete/Exists` interface, with no schema or domain knowledge.
4. Model only what we need now, but as a **subset that later work extends, not a
   rewrite**. Multi-modality and the future graph must be reachable additively.
5. "Document" is not the top-level abstraction. "Content" is, so non-text media
   fits naturally (ADR 0003).
6. Interoperate with `maestro-llms` rather than duplicate provider work; consume
   its contracts directly (ADR 0001, ADR 0002).
7. Prefer small interfaces, options, and adapters over widening central types.
8. Fakes are first-class: shared behavior ships with deterministic fakes (e.g. a
   fake embedder) so consumers test offline.

## 4. Core Concepts

### Source and Artifact (the content model)

See ADR 0003. The content model is a **single-parent provenance tree**:

- **Source** — the original: stable opaque ID, media type, content hash, a `store`
  handle for raw bytes.
- **Artifact** — a derived thing: stable opaque ID, media type, a single-parent
  `DerivedFrom` link to a Source or another Artifact, and a payload (inline text
  or a `store` handle).

A PDF Source fans out to a text Artifact today and may fan out to page-image and
OCR-text Artifacts later — same type, no remodel. A neutral `map[string]string`
is the only label carrier; grouping/tag *semantics* are app policy.

### Media type

A first-class field on Source and Artifact from day one. This is the hinge that
keeps the model from collapsing back into "content == text".

### Retrieval handle (deferred to v1.x)

Retrieval results should expose opaque handles rather than raw storage paths, so
apps resolve UI links, permissions, and source details outside the model context.
There is no proven implementation yet (Morris's retrieval is a 37-line stub that
bakes in group ACLs), so the handle/citation contracts are deferred — see §6.

### Provisional type sketches

Illustrative, **not binding** — they exist to keep independent implementers from
diverging on shape. Field names, exact types, and packaging are decided in Phase 1
(see open questions §10). Go-ish pseudocode:

```go
// content
type MediaType string // IANA type, e.g. "application/pdf", "text/plain", "image/png"

// StoreHandle is an opaque reference to bytes in a store. The library never
// interprets Key; only the matching store adapter resolves it.
type StoreHandle struct {
    Backend string // adapter id, e.g. "gcs", "fs"
    Key     string // adapter-defined locator
}

// Source is the original content an application knows about.
type Source struct {
    ID        string            // stable, opaque, app-assigned
    MediaType MediaType
    Hash      string            // content hash of the raw bytes
    Raw       StoreHandle       // where the raw bytes live
    Metadata  map[string]string // neutral carrier; no grouping semantics
}

// Artifact is something derived from a Source or another Artifact (single parent).
type Artifact struct {
    ID          string
    MediaType   MediaType
    DerivedFrom string            // ID of the single parent Source or Artifact
    Text        string            // set for textual artifacts
    Blob        *StoreHandle      // set instead of Text for binary artifacts
    Metadata    map[string]string
}
```

```go
// chunk — pure; estimator injected (llms.EstimateTextTokens, v0.6.0+; char/N default) (ADR 0002)
type Chunk struct {
    Text       string
    Index      int // 0-based position within the source artifact
    StartByte  int // offset into the artifact text (inclusive)
    EndByte    int // exclusive
    TokenCount int // from the injected estimator
}

type Config struct {
    MaxTokens     int
    OverlapTokens int
}

type Estimate func(string) int // standard: llms.EstimateTextTokens (v0.6.0+); default: local char/N

func Split(text string, cfg Config, est Estimate) []Chunk
```

```go
// embed — runner over llms.EmbeddingClient (ADR 0001, ADR 0004)
// Record is one chunk plus its vector, ready for the app to persist.
type Record struct {
    SourceID   string
    ArtifactID string
    ChunkIndex int
    Text       string
    Vector     []float32
    Model      string // from llms.ModelRef
    TokenCount int
}

// RunResult preserves successful records and reports failures per batch.
type RunResult struct {
    Records  []Record
    Failures []BatchFailure
}

type BatchFailure struct {
    ChunkIndexes []int
    Err          error
    Retryable    bool
}
```

## 5. Package Boundaries

| Package    | In v1? | Shape |
|------------|:------:|-------|
| `extract`  | ✅ | Media-type-aware extraction: `Extractor` interface + registry + stdlib `text/plain` extractor in core. Registry canonicalizes media types, bounds input size (`WithMaxBytes`), and rejects empty `parentID`. `Registry.ExtractFile` takes a file path instead of a reader (size checked from the file's size; extractors that implement the optional `FileExtractor` read the file themselves, the rest fall back to `Extract`), ADR 0012. `JoinPages`/`JoinArtifacts` join per-page text into one document with a persistable `PageMap` for page citations, ADR 0013. Returns `[]content.Artifact` (multi-modal; text-only today; `DerivedFrom`=parentID, ID left for the caller). Every non-plain-text format is an opt-in subpackage (ADR 0006), enforced by a depguard rule: `extract/html` (golang.org/x/net/html), `extract/pdf` (pluggable engines, no unsafe default — `extract/pdf/pdftotext` out-of-process Poppler [recommended, per-page artifacts; also implements the optional `pdf.LayoutEngine` for per-page word boxes, with `pdf.AssemblePage` building page text with word spans, ADR 0011], `extract/pdf/pdftoppm` (out-of-process Poppler page rendering to PNG/JPEG via `Renderer.Render`, page geometry from the same `pdfinfo` probe as `Layout` so pixels and word boxes agree, ADR 0011 step 3; `RenderFile`, `PagesFile` and `LayoutFile` take a file path so Poppler reads only what it needs, ADR 0012) and `extract/pdf/purego` dslipak trusted-only fallback, ADR 0010), `extract/docx` (stdlib zip/xml), `extract/pptx` (stdlib zip/xml; slide text + speaker notes, in presentation order via presentation.xml with a filename-order fallback), and `extract/markdown` (stdlib; verbatim, preserves structure for the chunker, ADR 0008) have landed. An `extract/preset` bundle wires them all up in one call. Lifted from Morris. |
| `chunk`    | ✅ | **Pure, boundary-aware**: segments at semantic boundaries (`Paragraphs` default; `Headings` for Markdown — fence-aware ATX/setext, ADR 0008; pluggable `Boundaries` for pages/sections/code/transcripts/caller units), packs units to a token budget, and hard-splits an oversize unit only as a last resort (code-aware for fenced spans: line-boundary cuts, ADR 0008). Token estimation is a budget *constraint*, not the strategy: injected `func(string) int` — standard injection `llms.EstimateTextTokens` (v0.6.0+), local rune-counted char/4 default. Imports no `maestro-llms`. |
| `content`  | ✅ | `Source` + `Artifact` + media type + single-parent provenance + stable IDs + optional neutral metadata map. New, minimal code. |
| `embed`    | ✅ | **Runner**, not a contract: `Run` takes `[]Input` (a chunk + its source/artifact provenance, so batches span documents), packs them by input-count and token budget, and embeds over `llms.EmbeddingClient`, returning persist-ready `Record`s in input order. Defensive ID matching (opaque per-input IDs, dup/missing/unknown → batch failure); retry is delegated to `llms` middleware (the runner does not retry); a failed batch is bisected by default to isolate a poison input (`DisableBisect` to opt out). Invalid inputs are reported as failures, never panics. The optional `extract→chunk→embed` `Pipeline` is deferred until a real consumer (Morris) shapes its ergonomics. (Failure semantics: ADR 0004; vocabulary: ADR 0001.) |
| `store`    | ✅ | `Get/Put/Delete/Exists(key)` object-store interface — opaque, adapter-defined keys, **no path conventions**. The optional `store/gcs` adapter (over `cloud.google.com/go/storage`, an opt-in subpackage per ADR 0006) has landed: keys are GCS object names verbatim, `storage.ErrObjectNotExist` maps to `store.ErrObjectNotFound`, and `Delete` reports not-found per this interface (not Morris's idempotent delete). Integration-tested against a Dockerized fake-gcs-server (`make test-integration`). A `content.StoreHandle{Backend, Key}` names which adapter resolves a given key. |
| `testcms`  | ✅ | Deterministic fakes, including a fake embedder. |
| `retrieval`| v1.x | Search request/response, context-window, source-handle, citation contracts. Deferred until a consumer is ready (§6). |
| `graph`    | v2 | Generic directed-graph primitive with caller-defined schema (ADR 0005). |
| `index/*`  | later | Optional adapters (`pgvector`, `sqlitefts`, `alloydb`) once a consumer adopts. |

Removed from the original draft:

- **`tokens`** — moved to `maestro-llms` (ADR 0002).
- **`embed` as a contract package** — redefined as a runner; the contract is
  `llms.EmbeddingClient` (ADR 0001, ADR 0004).

Core packages stay provider- and storage-neutral; only optional adapters
(`store/gcs`, `index/*`) may import cloud SDKs or DB drivers.

## 6. Sequencing (ordered by confidence, not just risk)

### Phase 1 — High-confidence content pipeline

The pieces that are clean, real, and have a consumer (Morris) ready to adopt:

- Repo scaffolding mirrored from `maestro-llms`: `go.mod`
  (`github.com/SnapdragonPartners/maestro-cms`, matching Go version), Makefile
  (`build`/`test`/`lint`/`fix`/`tidy`), the strict `.golangci.yaml` (including the
  depguard core-cannot-import-adapters rule), CI (build-lint-test + weekly
  `govulncheck`), and pre-push hooks.
- `extract`, `chunk` (pure), `content` (minimal), `store`, `embed` runner,
  `testcms` fakes.
- Refactor Morris to consume these back, and to drop its duplicate embedding
  interface (pending the team-Morris review in §8).

### Phase 2 — Retrieval contracts

`retrieval` handle, citation, search request/response, and context-window types,
designed once a Phase-1 consumer is persisting embedded records and a second
consumer's needs are concrete. Do not copy Morris's group-ACL-shaped stub.

### Phase 3 (v2) — Graph primitive

Generic directed graph with caller-defined node/edge schema (ADR 0005). v1
content already carries the stable IDs it will index.

### Phase 4 — Index adapters

`index/pgvector` and `index/sqlitefts` once at least one app is ready to consume
them. Cooper signals pgvector + GCS as the likely first targets.

### Phase 5 — Media artifacts

OCR, audio/video transcription, keyframes — populated as new `Artifact` variants
the `extract` return type already admits. No content remodel required.

## 7. What Not To Extract

Stays in the apps (may inspire interfaces, never becomes core):

- Morris: ingestion worker, document/revision schema, handling classification,
  audit repository, group ACLs.
- Cooper: tenant/subscription/grouping model.
- Maestro: agent/session/story persistence, MCP server, architecture-knowledge
  ontology.

Note on Morris's `internal/classify`: it is a clean, dependency-free rule engine,
but it encodes handling *policy*. It stays in Morris by design — flagged here so
its omission is deliberate, not an oversight.

## 8. Cross-Repo Work Requests

- **maestro-llms** — *delivered.* `llms.EstimateTextTokens` shipped in
  **v0.6.0** (their ADR-0013): a `func(string) int`, neutral ~4 chars/token,
  rune-counted, with `llms` as the smallest possible import. It is the standard
  injection for `chunk` (a local char/N estimate remains the zero-dependency
  default); `chunk` itself does not import `maestro-llms`. See ADR 0002. A
  tokenizer-backed, model-aware variant is deferred on their roadmap.
- **Morris** — review the bespoke embedding interface + Vertex adapter and either
  justify the duplication or replace it with a thin use of `llms` plus the
  `maestro-cms` embed runner (ADR 0001).

## 9. Recorded Decisions

See [`docs/adr/`](adr/README.md):

- ADR 0001 — Consume the maestro-llms embedding interface directly.
- ADR 0002 — Token estimation belongs in maestro-llms; no `tokens` package here.
- ADR 0003 — Content is a single-parent provenance tree of Source + Artifacts.
- ADR 0004 — `embed` is an orchestration runner over a pure `chunk`.
- ADR 0005 — Defer the graph engine to v2; v1 content needs only stable IDs.
- ADR 0006 — Optional adapters live in subpackages; core stays dependency-free.
- ADR 0007 — PDF watchdog stopgap (superseded by ADR 0010).
- ADR 0008 — Markdown is extracted verbatim and chunked by heading; ancestry deferred to the graph.
- ADR 0009 — Spreadsheet (XLSX) ingestion: faithful extraction in the library, semantics in the app (deferred).
- ADR 0010 — Pluggable PDF engines; out-of-process pdftotext recommended, no unsafe default.
- ADR 0011 — PDF word positions come from pdftotext -tsv plus pdfinfo; page text is assembled by a pure function; pages render via pdftoppm sized from the same pdfinfo geometry (extends 0010).
- ADR 0012 — Poppler can read a PDF by file path (`Registry.ExtractFile`, `PagesFile`, `LayoutFile`, `RenderFile`), so memory doesn't scale with file size; file errors are never malformed sources (extends 0010, 0011).
- ADR 0013 — Page texts join in `extract` (`JoinPages`, `JoinArtifacts`) with a fixed `"\n\n"` and a versioned `PageMap` (`PageAt`, `PagesIn`, `Validate`) using Morris's span policy; the layout path for Morris is deferred (builds on 0010).

## 10. Resolved Phase 1 Contracts

Decisions taken before cutting Phase 1 code, recorded so they are not
re-litigated:

- **Adapter isolation** (was open Q1/Q2) — optional adapters live in
  subpackages and the core stays dependency-free: `store/gcs`, and per-format
  `extract/pdf` / `extract/docx`. `import store` / `import extract` pull only
  stdlib. See ADR 0006.
- **IDs** — `Source`/`Artifact` IDs are app-assigned and opaque. The library
  validates their presence (`Validate`) but never mints them.
- **Content hash** — the caller owns `Source.Hash`. `extract` never computes or
  mutates source identity; a `content.HashBytes` helper may be added later.
- **`extract` signature** — *implemented.* `Registry.Extract(ctx, mediaType,
  reader, parentID, ...Option) -> ([]content.Artifact, error)`; per-format
  extractors implement `Extract(ctx, r, parentID)`. Media type is an explicit
  input. Returned artifacts set `DerivedFrom`=parentID and the produced
  `MediaType`, and leave `ID` empty — the caller assigns IDs (the library never
  mints them) before validating or persisting. Only the `text/plain` extractor
  ships in core; every other format is an opt-in subpackage, including the now-
  landed `extract/markdown` (verbatim, because Markdown whitespace is semantic;
  ADR 0008).
- **`extract` is MIME-aware and bounded** — the Registry canonicalizes media
  types via stdlib `mime.ParseMediaType` (lowercased base type, parameters
  dropped), so `text/plain`, `Text/Plain`, and `text/plain; charset=utf-8` all
  dispatch alike; and it bounds input at `DefaultMaxBytes` (32 MiB), returning
  `ErrSourceTooLarge` rather than truncating. Both the default and per-call limit
  are set via `WithMaxBytes`. `Register(nil)` panics at wiring time. Extractors
  honor `ctx` cancellation; size bounding is the Registry's responsibility, not
  each extractor's.
- **File input** — `Registry.ExtractFile(ctx, mediaType, path, parentID,
  ...Option)` is `Extract` for a source already on disk or a mounted bucket
  (ADR 0012). The size limit is checked from the file's size without reading
  it; `extract.OpenRegularFile` rejects anything but a regular file
  (`ErrNotRegularFile`, also returned if the path is replaced mid-open)
  without ever blocking, and file errors (missing,
  unreadable) never match `ErrMalformedSource`. The PDF extractor implements
  the optional `FileExtractor`, so Poppler reads the file by path and the
  process never holds it.
- **First migration target** — Morris extraction + storage first, then chunk +
  embed, for the fastest real feedback.

## 11. Still Open

1. **`embed` record shape** — *resolved.* `embed.Record` carries source ID,
   artifact ID, chunk index, text, vector, model ref, token count, and a neutral
   metadata map. Byte offsets were deliberately omitted (the anticipated
   "offsets" field): the caller holds the chunk with its offsets at `Run` time
   and can persist them alongside, and they can be added additively if a
   retrieval/citation consumer needs them on the record itself. `BatchFailure`
   carries the failed `[]Input` (not chunk indexes, which are ambiguous across
   documents).
2. **Chunker API** — implemented boundary-first (paragraphs + pluggable
   `Boundaries`, token budget as a constraint). Still treat as unvalidated: the
   set of built-in segmenters (`Paragraphs` and `Headings` today) and the
   overlap model may revise as code/transcript/section consumers exercise it.
   Keep it pure.
