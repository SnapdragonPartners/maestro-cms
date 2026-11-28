package popplerexec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnapdragonPartners/maestro-cms/extract"
)

func TestInputArgAndSize(t *testing.T) {
	if in := BytesInput(nil); in.Arg() != "-" || in.Size() != 0 {
		t.Errorf("nil bytes: %q %d", in.Arg(), in.Size())
	}
	if in := BytesInput([]byte("abc")); in.Arg() != "-" || in.Size() != 3 {
		t.Errorf("bytes: %q %d", in.Arg(), in.Size())
	}
	if in := PathInput("/a/b.pdf", 9); in.Arg() != "/a/b.pdf" || in.Size() != 9 {
		t.Errorf("path: %q %d", in.Arg(), in.Size())
	}
}

func TestRunRefusesBadInput(t *testing.T) {
	bin := fakeBin(t, "cat")
	s := spec(bin)
	s.Input = Input{}
	if err := Run(context.Background(), s, io.Discard); err == nil || errors.Is(err, extract.ErrMalformedSource) {
		t.Errorf("zero input: %v", err)
	}
	s.Input = PathInput("relative.pdf", 1)
	if err := Run(context.Background(), s, io.Discard); err == nil || !strings.Contains(err.Error(), "not absolute") {
		t.Errorf("relative path: %v", err)
	}
}

// Empty byte input is still byte input: the child runs on an empty stdin.
func TestRunEmptyBytesStillRuns(t *testing.T) {
	for _, data := range [][]byte{nil, {}} {
		s := spec(fakeBin(t, `n=$(wc -c | tr -d ' '); echo "stdin=$n"`))
		s.Input = BytesInput(data)
		var out bytes.Buffer
		if err := Run(context.Background(), s, &out); err != nil || strings.TrimSpace(out.String()) != "stdin=0" {
			t.Errorf("data %v: %v %q", data, err, out.String())
		}
	}
}

func TestRunPathInputPassesPathNotStdin(t *testing.T) {
	p := filepath.Join(t.TempDir(), "doc.pdf")
	if err := os.WriteFile(p, []byte("%PDF-1.4 file"), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := FileInput(p)
	if err != nil {
		t.Fatal(err)
	}
	if in.Size() != 13 {
		t.Errorf("size %d", in.Size())
	}
	s := spec(fakeBin(t, `n=$(wc -c | tr -d ' '); echo "stdin=$n"; cat "$1"`))
	s.Input = in
	s.Args = []string{in.Arg()}
	var out bytes.Buffer
	if err := Run(context.Background(), s, &out); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.String() != "stdin=0\n%PDF-1.4 file" {
		t.Errorf("out = %q", out.String())
	}
}

func TestFileInputErrors(t *testing.T) {
	if _, err := FileInput(filepath.Join(t.TempDir(), "missing.pdf")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
	if _, err := FileInput(t.TempDir()); !errors.Is(err, extract.ErrNotRegularFile) {
		t.Errorf("dir: %v", err)
	}
}

// Poppler exits 1 for a file it can't open, the same as for a broken PDF. If
// the file went away during the run, the file error wins.
func TestRunRecheckReportsFileGone(t *testing.T) {
	p := filepath.Join(t.TempDir(), "doc.pdf")
	if err := os.WriteFile(p, []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := FileInput(p)
	if err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func(Spec) error{
		"Run": func(s Spec) error { return Run(context.Background(), s, io.Discard) },
		"Stream": func(s Spec) error {
			return Stream(context.Background(), s, func(r io.Reader) error { _, e := io.Copy(io.Discard, r); return e })
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(p, []byte("%PDF"), 0o600); err != nil {
				t.Fatal(err)
			}
			s := spec(fakeBin(t, `rm -f "$1"; echo "I/O Error: Couldn't open file" >&2; exit 1`))
			s.Input, s.Args = in, []string{in.Arg()}
			err := run(s)
			if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, extract.ErrMalformedSource) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestRunRecheckKeepsMalformedWhenFileIsFine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "doc.pdf")
	if err := os.WriteFile(p, []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := FileInput(p)
	if err != nil {
		t.Fatal(err)
	}
	s := spec(fakeBin(t, `echo "Syntax Error" >&2; exit 1`))
	s.Input, s.Args = in, []string{in.Arg()}
	if err := Run(context.Background(), s, io.Discard); !errors.Is(err, extract.ErrMalformedSource) {
		t.Errorf("err = %v", err)
	}
}

func TestScaledTimeout(t *testing.T) {
	const maxD = time.Duration(math.MaxInt64)
	const mib = 1 << 20
	cases := []struct {
		name   string
		base   time.Duration
		perMiB time.Duration
		size   int64
		want   time.Duration
	}{
		{"off", 30 * time.Second, 0, 500 * mib, 30 * time.Second},
		{"negative per MiB", 30 * time.Second, -time.Second, 500 * mib, 30 * time.Second},
		{"empty input", 30 * time.Second, time.Second, 0, 30 * time.Second},
		{"one byte is one MiB", 30 * time.Second, time.Second, 1, 31 * time.Second},
		{"exactly one MiB", 30 * time.Second, time.Second, mib, 31 * time.Second},
		{"rounds up", 30 * time.Second, time.Second, mib + 1, 32 * time.Second},
		{"500 MiB", 30 * time.Second, 100 * time.Millisecond, 500 * mib, 80 * time.Second},
		{"product overflows", 30 * time.Second, maxD / 2, 3 * mib, maxD},
		{"sum overflows", time.Second, maxD - time.Millisecond, 1, maxD},
		{"sum just fits", time.Millisecond, maxD - time.Millisecond, 1, maxD},
		{"largest size", 0, time.Nanosecond, math.MaxInt64, time.Duration((math.MaxInt64-1)>>20 + 1)},
	}
	for _, tc := range cases {
		got := ScaledTimeout(tc.base, tc.perMiB, tc.size)
		if got != tc.want || got < 0 {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
