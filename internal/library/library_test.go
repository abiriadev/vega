package library

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanMendsKorean(t *testing.T) {
	latin1 := func(b ...byte) string {
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return string(r)
	}
	for in, want := range map[string]string{
		latin1(0xb0, 0xa1, 0xb3, 0xaa, ' ', 'A'): "\uac00\ub098 A",
		"Beyonc\u00e9":                           "Beyonc\u00e9",
		"\u00c1g\u00e6tis byrjun":                "\u00c1g\u00e6tis byrjun",
		"Sigur R\u00f3s":                         "Sigur R\u00f3s",
		" padded\x00\x00":                        "padded",
		"\uac00\ub098\ub2e4":                     "\uac00\ub098\ub2e4",
		"M\u00f6tley Cr\u00fce":                  "M\u00f6tley Cr\u00fce",
	} {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatches(t *testing.T) {
	tr := Track{Title: "Blue in Green", Artist: "Miles Davis", Album: "Kind of Blue"}
	for q, want := range map[string]bool{"": true, "miles green": true, "BLUE": true, "red": false} {
		if tr.Matches(q) != want {
			t.Errorf("Matches(%q) = %v", q, !want)
		}
	}
}

// ffmpeg makes a file, or skips the test on a machine without ffmpeg.
func ffmpeg(t *testing.T, path string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	all := append([]string{"-loglevel", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=3"}, args...)
	if out, err := exec.Command("ffmpeg", append(all, path)...).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg: %v: %s", err, out)
	}
}

func TestScan(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "album")
	if err := os.MkdirAll(filepath.Join(dir, ".hidden"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := func(title, n string) []string {
		return []string{"-metadata", "title=" + title, "-metadata", "artist=Someone", "-metadata", "album=Things", "-metadata", "track=" + n}
	}
	ffmpeg(t, filepath.Join(sub, "z.mp3"), append(meta("One", "1/3"), "-b:a", "128k")...)
	ffmpeg(t, filepath.Join(sub, "y.mp3"), append(meta("Two", "2/3"), "-q:a", "4", "-write_xing", "1")...)
	ffmpeg(t, filepath.Join(sub, "x.flac"), meta("Three", "3")...)
	ffmpeg(t, filepath.Join(dir, "no tags.wav"))
	ffmpeg(t, filepath.Join(dir, "nox.mp3"), "-b:a", "128k", "-write_xing", "0", "-id3v2_version", "0")
	for _, junk := range []string{"broken.mp3", "empty.flac", "notes.txt", ".hidden/a.mp3"} {
		if err := os.WriteFile(filepath.Join(dir, junk), []byte("not music"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tracks, err := Scan(context.Background(), []string{dir, sub}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, tr := range tracks {
		titles = append(titles, tr.Title)
		if tr.Title == "broken" || tr.Title == "empty" {
			continue
		}
		if d := tr.Duration - 3*time.Second; d < 0 || d > 120*time.Millisecond {
			t.Errorf("%s plays for %v", tr.Title, tr.Duration)
		}
	}
	want := []string{"One", "Two", "Three", "broken", "empty", "no tags", "nox"}
	if len(titles) != len(want) {
		t.Fatalf("found %q", titles)
	}
	for i := range want {
		if titles[i] != want[i] {
			t.Fatalf("found %q, want %q", titles, want)
		}
	}
}
