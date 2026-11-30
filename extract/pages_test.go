package extract_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/SnapdragonPartners/maestro-cms/content"
	"github.com/SnapdragonPartners/maestro-cms/extract"
)

const metaPage = "pdf.page" // pdf.MetaPage; extract can't import pdf

func pageArtifact(page int, text string) content.Artifact {
	a := extract.TextArtifact("rev", text)
	if page != 0 {
		a.Metadata = map[string]string{metaPage: strconv.Itoa(page)}
	}
	return a
}

func TestJoinPages(t *testing.T) {
	tests := []struct {
		name   string
		pages  []extract.PagedText
		text   string
		ranges []extract.PageRange
	}{
		{
			name:   "one page",
			pages:  []extract.PagedText{{Number: 1, Text: "abc"}},
			text:   "abc",
			ranges: []extract.PageRange{{Page: 1, Start: 0, End: 3}},
		},
		{
			name:  "separator belongs to the page before it",
			pages: []extract.PagedText{{Number: 1, Text: "ab"}, {Number: 2, Text: "cd"}},
			text:  "ab\n\ncd",
			ranges: []extract.PageRange{
				{Page: 1, Start: 0, End: 4},
				{Page: 2, Start: 4, End: 6},
			},
		},
		{
			name:  "empty pages contribute nothing",
			pages: []extract.PagedText{{Number: 1, Text: ""}, {Number: 2, Text: "x"}, {Number: 3, Text: ""}, {Number: 4, Text: "y"}, {Number: 5, Text: ""}},
			text:  "x\n\ny",
			ranges: []extract.PageRange{
				{Page: 2, Start: 0, End: 3},
				{Page: 4, Start: 3, End: 4},
			},
		},
		{
			name:   "no page numbers, no ranges",
			pages:  []extract.PagedText{{Text: "a"}, {Text: "b"}},
			text:   "a\n\nb",
			ranges: []extract.PageRange{},
		},
		{
			name:  "unpaged text before the first page maps to no page; after a page, to that page",
			pages: []extract.PagedText{{Text: "lead"}, {Number: 1, Text: "p1"}, {Text: "mid"}, {Number: 2, Text: "p2"}, {Text: "tail"}},
			text:  "lead\n\np1\n\nmid\n\np2\n\ntail",
			ranges: []extract.PageRange{
				{Page: 1, Start: 6, End: 15},
				{Page: 2, Start: 15, End: 23},
			},
		},
		{
			name:  "page text keeps its own whitespace",
			pages: []extract.PagedText{{Number: 1, Text: "a\n"}, {Number: 2, Text: " b"}},
			text:  "a\n\n\n b",
			ranges: []extract.PageRange{
				{Page: 1, Start: 0, End: 4},
				{Page: 2, Start: 4, End: 6},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, m, err := extract.JoinPages(tt.pages)
			if err != nil {
				t.Fatalf("JoinPages: %v", err)
			}
			if text != tt.text {
				t.Errorf("text = %q, want %q", text, tt.text)
			}
			if m.Version != extract.PageMapVersion {
				t.Errorf("Version = %d, want %d", m.Version, extract.PageMapVersion)
			}
			if !reflect.DeepEqual(m.Ranges, tt.ranges) {
				t.Errorf("Ranges = %+v, want %+v", m.Ranges, tt.ranges)
			}
			if err := m.Validate(len(text)); err != nil {
				t.Errorf("Validate: %v", err)
			}
		})
	}
}

func TestJoinPagesNoContent(t *testing.T) {
	for _, pages := range [][]extract.PagedText{nil, {}, {{Number: 1}, {Number: 2}}} {
		if _, _, err := extract.JoinPages(pages); !errors.Is(err, extract.ErrNoContent) {
			t.Errorf("JoinPages(%v) err = %v, want ErrNoContent", pages, err)
		}
	}
}

func TestJoinArtifacts(t *testing.T) {
	blob := content.Artifact{ID: "b", MediaType: "image/png", DerivedFrom: "rev", Blob: &content.StoreHandle{Key: "k"}}
	arts := []content.Artifact{
		pageArtifact(1, "one"),
		blob,
		pageArtifact(3, "three"),
		{ID: "bad", MediaType: extract.MediaTypeText, DerivedFrom: "rev", Text: "bad", Metadata: map[string]string{metaPage: "x"}},
		{ID: "neg", MediaType: extract.MediaTypeText, DerivedFrom: "rev", Text: "neg", Metadata: map[string]string{metaPage: "-2"}},
	}
	text, m, err := extract.JoinArtifacts(arts, metaPage)
	if err != nil {
		t.Fatalf("JoinArtifacts: %v", err)
	}
	if want := "one\n\nthree\n\nbad\n\nneg"; text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
	want := []extract.PageRange{{Page: 1, Start: 0, End: 5}, {Page: 3, Start: 5, End: len(text)}}
	if !reflect.DeepEqual(m.Ranges, want) {
		t.Errorf("Ranges = %+v, want %+v", m.Ranges, want)
	}

	if _, _, err := extract.JoinArtifacts([]content.Artifact{blob}, metaPage); !errors.Is(err, extract.ErrNoContent) {
		t.Errorf("blob-only err = %v, want ErrNoContent", err)
	}
}

func TestPageAtAndPagesIn(t *testing.T) {
	// "lead\n\np1\n\nmid\n\np2": lead [0,6) no page, page 1 [6,15), page 2 [15,17).
	text, m, err := extract.JoinPages([]extract.PagedText{{Text: "lead"}, {Number: 1, Text: "p1"}, {Text: "mid"}, {Number: 2, Text: "p2"}})
	if err != nil {
		t.Fatal(err)
	}
	for off, want := range map[int]int{-1: 0, 0: 0, 5: 0, 6: 1, 14: 1, 15: 2, len(text) - 1: 2, len(text): 0, 1000: 0} {
		if got := m.PageAt(off); got != want {
			t.Errorf("PageAt(%d) = %d, want %d", off, got, want)
		}
	}

	pages := func(rs []extract.PageRange) []int {
		var out []int
		for _, r := range rs {
			out = append(out, r.Page)
		}
		return out
	}
	tests := []struct {
		start, end int
		want       []int
	}{
		{0, 6, nil},
		{0, 7, []int{1}},
		{6, 15, []int{1}},
		{14, 16, []int{1, 2}},
		{0, len(text), []int{1, 2}},
		{15, 1000, []int{2}},
		{len(text), len(text) + 5, nil},
		{8, 8, nil},
		{9, 3, nil},
	}
	for _, tt := range tests {
		if got := pages(m.PagesIn(tt.start, tt.end)); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("PagesIn(%d, %d) = %v, want %v", tt.start, tt.end, got, tt.want)
		}
	}

	var empty extract.PageMap
	if empty.PageAt(0) != 0 || empty.PagesIn(0, 10) != nil {
		t.Error("zero PageMap should map nothing")
	}
}

func TestPagesInReturnsCopy(t *testing.T) {
	_, m, err := extract.JoinPages([]extract.PagedText{{Number: 1, Text: "a"}, {Number: 2, Text: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	got := m.PagesIn(0, 10)
	got[0].Page = 99
	if m.Ranges[0].Page != 1 {
		t.Error("PagesIn result aliases the map's ranges")
	}
}

func TestPageMapJSON(t *testing.T) {
	text, m, err := extract.JoinPages([]extract.PagedText{{Number: 1, Text: "a"}, {Number: 2, Text: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"version":1,"ranges":[{"page":1,"start":0,"end":3},{"page":2,"start":3,"end":4}]}`; string(data) != want {
		t.Errorf("JSON = %s, want %s", data, want)
	}
	var back extract.PageMap
	if err = json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, m) {
		t.Errorf("round trip = %+v, want %+v", back, m)
	}
	if err = back.Validate(len(text)); err != nil {
		t.Errorf("Validate: %v", err)
	}

	_, unpaged, err := extract.JoinPages([]extract.PagedText{{Text: "a"}})
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := json.Marshal(unpaged); string(data) != `{"version":1,"ranges":[]}` {
		t.Errorf("unpaged JSON = %s", data)
	}
}

func TestPageMapValidate(t *testing.T) {
	r := func(p, s, e int) extract.PageRange { return extract.PageRange{Page: p, Start: s, End: e} }
	v := extract.PageMapVersion
	tests := []struct {
		name string
		m    extract.PageMap
		len  int
		ok   bool
	}{
		{"valid", extract.PageMap{Version: v, Ranges: []extract.PageRange{r(1, 0, 4), r(2, 4, 6)}}, 6, true},
		{"valid leading unpaged", extract.PageMap{Version: v, Ranges: []extract.PageRange{r(1, 3, 6)}}, 6, true},
		{"valid no ranges", extract.PageMap{Version: v}, 6, true},
		{"wrong version", extract.PageMap{Version: 0, Ranges: []extract.PageRange{r(1, 0, 6)}}, 6, false},
		{"page zero", extract.PageMap{Version: v, Ranges: []extract.PageRange{r(0, 0, 6)}}, 6, false},
		{"empty range", extract.PageMap{Version: v, Ranges: []extract.PageRange{r(1, 0, 0), r(2, 0, 6)}}, 6, false},
		{"negative start", extract.PageMap{Version: v, Ranges: []extract.PageRange{r(1, -1, 6)}}, 6, false},
		{"gap", extract.PageMap{Version: v, Ranges: []extract.PageRange{r(1, 0, 3), r(2, 4, 6)}}, 6, false},
		{"overlap", extract.PageMap{Version: v, Ranges: []extract.PageRange{r(1, 0, 4), r(2, 3, 6)}}, 6, false},
		{"short of text end", extract.PageMap{Version: v, Ranges: []extract.PageRange{r(1, 0, 5)}}, 6, false},
		{"past text end", extract.PageMap{Version: v, Ranges: []extract.PageRange{r(1, 0, 7)}}, 6, false},
	}
	for _, tt := range tests {
		err := tt.m.Validate(tt.len)
		if tt.ok && err != nil {
			t.Errorf("%s: Validate = %v, want nil", tt.name, err)
		}
		if !tt.ok && !errors.Is(err, extract.ErrInvalidPageMap) {
			t.Errorf("%s: Validate = %v, want ErrInvalidPageMap", tt.name, err)
		}
	}
}

// TestJoinPagesProperties checks the policy on random inputs: the text is the
// non-empty page texts joined by PageSeparator; the map is valid; every byte
// from the first page's start maps to exactly one page, and each page's text
// lies inside its own range.
func TestJoinPagesProperties(t *testing.T) {
	rng := rand.New(rand.NewPCG(32, 1))
	words := []string{"", "", "a", "hé", "word", "x\n", "\n\n", " ", "日本"}
	for iter := range 2000 {
		pages := make([]extract.PagedText, rng.IntN(8))
		for i := range pages {
			var sb strings.Builder
			for range rng.IntN(4) {
				sb.WriteString(words[rng.IntN(len(words))])
			}
			num := i + 1
			if rng.IntN(5) == 0 {
				num = 0
			}
			pages[i] = extract.PagedText{Number: num, Text: sb.String()}
		}
		text, m, err := extract.JoinPages(pages)

		var nonEmpty []string
		for _, p := range pages {
			if p.Text != "" {
				nonEmpty = append(nonEmpty, p.Text)
			}
		}
		if len(nonEmpty) == 0 {
			if !errors.Is(err, extract.ErrNoContent) {
				t.Fatalf("iter %d: err = %v, want ErrNoContent", iter, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("iter %d: %v", iter, err)
		}
		if want := strings.Join(nonEmpty, extract.PageSeparator); text != want {
			t.Fatalf("iter %d: text = %q, want %q", iter, text, want)
		}
		if err := m.Validate(len(text)); err != nil {
			t.Fatalf("iter %d: %v (ranges %+v)", iter, err, m.Ranges)
		}

		// Each non-empty, numbered page's text lies inside its own range, and
		// every byte of it maps to that page.
		off := 0
		for _, p := range pages {
			if p.Text == "" {
				continue
			}
			if off > 0 {
				off += len(extract.PageSeparator)
			}
			if p.Number > 0 {
				for b := off; b < off+len(p.Text); b++ {
					if got := m.PageAt(b); got != p.Number {
						t.Fatalf("iter %d: PageAt(%d) = %d, want %d", iter, b, got, p.Number)
					}
				}
			}
			off += len(p.Text)
		}

		// Every byte from the first range's start maps to exactly one range.
		if len(m.Ranges) > 0 {
			for b := m.Ranges[0].Start; b < len(text); b++ {
				if n := len(m.PagesIn(b, b+1)); n != 1 {
					t.Fatalf("iter %d: byte %d is in %d ranges", iter, b, n)
				}
			}
		}
	}
}

// morrisPageSpan, morrisJoin and morrisPageForOffset are transcribed from
// Morris's internal/ingest/worker.go (joinExtractedTextWithPages,
// artifactPage, pageForOffset) as of Morris 8ac217e8, so JoinArtifacts can be
// checked against the behavior it replaces.
type morrisPageSpan struct {
	Page  int `json:"page"`
	Start int `json:"start"`
	End   int `json:"end"`
}

func morrisJoin(artifacts []content.Artifact) (string, []morrisPageSpan, error) {
	var sb strings.Builder
	var spans []morrisPageSpan
	n := 0
	for i := range artifacts {
		if artifacts[i].Text == "" {
			continue
		}
		if n > 0 {
			sb.WriteString("\n\n")
		}
		start := sb.Len()
		sb.WriteString(artifacts[i].Text)
		if p := morrisArtifactPage(&artifacts[i]); p > 0 {
			spans = append(spans, morrisPageSpan{Page: p, Start: start, End: sb.Len()})
		}
		n++
	}
	if n == 0 {
		return "", nil, fmt.Errorf("no text content in %d extracted artifact(s): %w", len(artifacts), extract.ErrNoContent)
	}
	for i := range spans {
		if i+1 < len(spans) {
			spans[i].End = spans[i+1].Start
		} else {
			spans[i].End = sb.Len()
		}
	}
	return sb.String(), spans, nil
}

func morrisArtifactPage(a *content.Artifact) int {
	if a.Metadata == nil {
		return 0
	}
	v, ok := a.Metadata[metaPage]
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func morrisPageForOffset(spans []morrisPageSpan, byteOffset int) int {
	for i := range spans {
		if byteOffset >= spans[i].Start && byteOffset < spans[i].End {
			return spans[i].Page
		}
	}
	return 0
}

// TestJoinArtifactsMatchesMorris checks JoinArtifacts against Morris's current
// join on random artifact lists: same text, same ranges (with the same JSON
// field names), and the same page for every offset.
func TestJoinArtifactsMatchesMorris(t *testing.T) {
	rng := rand.New(rand.NewPCG(32, 2))
	texts := []string{"", "page text", "x", "two\n\nparas", "é"}
	metas := []string{"", "1", "7", "0", "-1", "nope"}
	for iter := range 2000 {
		arts := make([]content.Artifact, rng.IntN(7))
		for i := range arts {
			a := content.Artifact{ID: strconv.Itoa(i), MediaType: extract.MediaTypeText, DerivedFrom: "rev", Text: texts[rng.IntN(len(texts))]}
			if mv := metas[rng.IntN(len(metas))]; mv != "" {
				a.Metadata = map[string]string{metaPage: mv}
			} else if rng.IntN(2) == 0 {
				a.Metadata = map[string]string{metaPage: strconv.Itoa(i + 1)}
			}
			arts[i] = a
		}

		wantText, wantSpans, wantErr := morrisJoin(arts)
		text, m, err := extract.JoinArtifacts(arts, metaPage)
		if errors.Is(wantErr, extract.ErrNoContent) != errors.Is(err, extract.ErrNoContent) || (wantErr == nil) != (err == nil) {
			t.Fatalf("iter %d: err = %v, Morris err = %v", iter, err, wantErr)
		}
		if err != nil {
			continue
		}
		if text != wantText {
			t.Fatalf("iter %d: text = %q, Morris %q", iter, text, wantText)
		}
		gotJSON, _ := json.Marshal(m.Ranges)
		wantJSON, _ := json.Marshal(wantSpans)
		if len(wantSpans) == 0 {
			wantJSON = []byte("[]")
		}
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("iter %d: ranges %s, Morris %s", iter, gotJSON, wantJSON)
		}
		for off := -1; off <= len(text); off++ {
			if got, want := m.PageAt(off), morrisPageForOffset(wantSpans, off); got != want {
				t.Fatalf("iter %d: PageAt(%d) = %d, Morris %d", iter, off, got, want)
			}
		}
	}
}

func ExampleJoinArtifacts() {
	// Per-page artifacts as pdf.Extractor emits them; page 2 was blank.
	page := func(n int, text string) content.Artifact {
		a := extract.TextArtifact("doc-1", text)
		a.Metadata = map[string]string{"pdf.page": strconv.Itoa(n)} // pdf.MetaPage
		return a
	}
	arts := []content.Artifact{page(1, "Capital call notice."), page(3, "Wire instructions.")}

	text, pages, err := extract.JoinArtifacts(arts, "pdf.page")
	if err != nil {
		panic(err)
	}
	fmt.Printf("%q\n", text)
	fmt.Println(pages.Ranges)
	// A chunk starting at byte 22 ("Wire...") is cited to page 3.
	fmt.Println(pages.PageAt(22))
	// Output:
	// "Capital call notice.\n\nWire instructions."
	// [{1 0 22} {3 22 40}]
	// 3
}

func TestJoinArtifactsNoContentMessage(t *testing.T) {
	blob := content.Artifact{ID: "b", MediaType: "image/png", DerivedFrom: "rev", Blob: &content.StoreHandle{Key: "k"}}
	_, _, err := extract.JoinArtifacts([]content.Artifact{blob, blob, blob}, metaPage)
	if !errors.Is(err, extract.ErrNoContent) {
		t.Fatalf("err = %v, want ErrNoContent", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "3 artifact(s)") || strings.Contains(msg, "page(s)") {
		t.Errorf("err = %q, want the artifact count and no page count", msg)
	}
}
