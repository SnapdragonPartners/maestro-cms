package extract

import (
	"errors"
	"fmt"
	"sort"
	"strconv"

	"github.com/SnapdragonPartners/maestro-cms/content"
)

// PageSeparator joins page texts in JoinPages and JoinArtifacts. It is a blank
// line, so every page boundary is also a chunk.Paragraphs boundary.
const PageSeparator = "\n\n"

// PageMapVersion is the current value of PageMap.Version. It changes whenever
// the serialized (JSON) form of PageMap changes.
const PageMapVersion = 1

// ErrInvalidPageMap is returned by PageMap.Validate.
var ErrInvalidPageMap = errors.New("extract: invalid page map")

// PagedText is one page's text, the input to JoinPages.
type PagedText struct {
	// Number is the 1-based page number, or 0 for text that has no page (for
	// example a format without pages).
	Number int
	// Text is the page's text. Empty text contributes nothing.
	Text string
}

// PageRange is the byte range [Start, End) of a joined text that belongs to
// one page.
type PageRange struct {
	Page  int `json:"page"`
	Start int `json:"start"`
	End   int `json:"end"`
}

// PageMap maps byte offsets in a joined text to page numbers. It has JSON tags
// so consumers can persist it beside the text.
//
// Ranges are in text order and contiguous: each range ends where the next
// begins, and the last ends at the end of the text. The first may begin after
// offset 0 when the text starts with unpaged text. A PageMap with no ranges
// (the input had no page numbers) maps every offset to page 0.
type PageMap struct {
	// Version is the serialized form's version, PageMapVersion when produced.
	Version int `json:"version"`
	// Ranges are the pages' byte ranges, in text order. Never nil when produced
	// by JoinPages or JoinArtifacts.
	Ranges []PageRange `json:"ranges"`
}

// JoinPages concatenates the non-empty page texts, in order, separated by
// PageSeparator, and returns the joined text with its PageMap.
//
// The policy:
//   - a page with empty text contributes no text and no range;
//   - each range runs to the next range's start, so a separator (and any
//     unpaged text that follows a page) belongs to the page before it, and the
//     last range runs to the end of the text; every byte from the first page's
//     start onward maps to exactly one page;
//   - text with Number 0 contributes text but no range of its own; unpaged
//     text before the first page maps to page 0.
//
// It returns an error matching ErrNoContent when every text is empty. Page
// numbers are not checked for order or uniqueness; offsets, not numbers, order
// the ranges.
func JoinPages(pages []PagedText) (string, PageMap, error) {
	size, n := 0, 0
	for i := range pages {
		if pages[i].Text != "" {
			size += len(pages[i].Text)
			n++
		}
	}
	if n == 0 {
		return "", PageMap{}, fmt.Errorf("extract: no text in %d page(s): %w", len(pages), ErrNoContent)
	}
	size += (n - 1) * len(PageSeparator)

	buf := make([]byte, 0, size)
	m := PageMap{Version: PageMapVersion, Ranges: []PageRange{}}
	for i := range pages {
		p := &pages[i]
		if p.Text == "" {
			continue
		}
		if len(buf) > 0 {
			buf = append(buf, PageSeparator...)
		}
		if p.Number > 0 {
			if k := len(m.Ranges); k > 0 {
				m.Ranges[k-1].End = len(buf)
			}
			m.Ranges = append(m.Ranges, PageRange{Page: p.Number, Start: len(buf)})
		}
		buf = append(buf, p.Text...)
	}
	if k := len(m.Ranges); k > 0 {
		m.Ranges[k-1].End = len(buf)
	}
	return string(buf), m, nil
}

// JoinArtifacts joins the text of artifacts, in order, as JoinPages does. Each
// artifact's page number is read from its Metadata[pageKey] (for PDF
// artifacts, pdf.MetaPage); a missing, non-numeric or negative value means no
// page. Artifacts with empty Text (blob-only artifacts) are skipped.
//
// It accepts the output of any Extractor, so a consumer can call it on every
// document: formats without page metadata get a PageMap with no ranges.
func JoinArtifacts(artifacts []content.Artifact, pageKey string) (string, PageMap, error) {
	pages := make([]PagedText, 0, len(artifacts))
	for i := range artifacts {
		a := &artifacts[i]
		if a.Text == "" {
			continue
		}
		pages = append(pages, PagedText{Number: metaPage(a.Metadata, pageKey), Text: a.Text})
	}
	text, m, err := JoinPages(pages)
	if err != nil {
		return "", PageMap{}, fmt.Errorf("extract: no text in %d artifact(s): %w", len(artifacts), ErrNoContent)
	}
	return text, m, nil
}

func metaPage(md map[string]string, key string) int {
	v, ok := md[key]
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// PageAt returns the page whose range contains the byte offset, or 0 when no
// range does (no ranges, an offset before the first range or past the end).
// For a chunk, PageAt(chunk.StartByte) is the page its first byte is on.
func (m PageMap) PageAt(offset int) int {
	i := m.search(offset)
	if i < len(m.Ranges) && m.Ranges[i].Start <= offset && offset < m.Ranges[i].End {
		return m.Ranges[i].Page
	}
	return 0
}

// PagesIn returns the ranges that overlap the byte range [start, end), in
// order, for example every page a chunk's [StartByte, EndByte) covers. It
// returns nil when start >= end or nothing overlaps. The result is a copy.
func (m PageMap) PagesIn(start, end int) []PageRange {
	if start >= end {
		return nil
	}
	var out []PageRange
	for i := m.search(start); i < len(m.Ranges) && m.Ranges[i].Start < end; i++ {
		if m.Ranges[i].End > start {
			out = append(out, m.Ranges[i])
		}
	}
	return out
}

// search returns the index of the first range that ends after offset. Ranges
// are sorted by End when the map is valid.
func (m PageMap) search(offset int) int {
	return sort.Search(len(m.Ranges), func(i int) bool { return m.Ranges[i].End > offset })
}

// Validate reports whether m is a well-formed map of a text textLen bytes long:
// the current Version, page numbers of at least 1, non-empty ranges, each
// beginning where the previous ended, and the last ending at textLen. Call it
// on a PageMap read back from storage before trusting PageAt or PagesIn. An
// error matches ErrInvalidPageMap.
func (m PageMap) Validate(textLen int) error {
	if m.Version != PageMapVersion {
		return fmt.Errorf("%w: version %d, want %d", ErrInvalidPageMap, m.Version, PageMapVersion)
	}
	for i, r := range m.Ranges {
		switch {
		case r.Page < 1:
			return fmt.Errorf("%w: range %d: page %d", ErrInvalidPageMap, i, r.Page)
		case r.Start < 0 || r.Start >= r.End:
			return fmt.Errorf("%w: range %d: [%d, %d)", ErrInvalidPageMap, i, r.Start, r.End)
		case i > 0 && r.Start != m.Ranges[i-1].End:
			return fmt.Errorf("%w: range %d starts at %d, previous ends at %d", ErrInvalidPageMap, i, r.Start, m.Ranges[i-1].End)
		}
	}
	if k := len(m.Ranges); k > 0 && m.Ranges[k-1].End != textLen {
		return fmt.Errorf("%w: last range ends at %d, text is %d bytes", ErrInvalidPageMap, m.Ranges[k-1].End, textLen)
	}
	return nil
}
