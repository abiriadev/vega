package library

import (
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/dhowden/tag"
	"golang.org/x/text/encoding/korean"

	"github.com/abiriadev/vega/internal/decode"
	"github.com/ggstaxx/ggau"
)

// Read reads a file's tags and length. What it cannot read it leaves out:
// the title is then the file's name.
func Read(path string) Track {
	t := Track{Path: path}
	if m := readTag(path); m != nil {
		t.Title, t.Artist, t.Album, t.AlbumArtist = clean(m.Title()), clean(m.Artist()), clean(m.Album()), clean(m.AlbumArtist())
		t.Year = m.Year()
		t.Num, _ = m.Track()
		t.Disc, _ = m.Disc()
	}
	if t.Title == "" {
		t.Title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	t.Duration = length(path)
	return t
}

// readTag returns nil if the file has no tag that can be read.
func readTag(path string) (m tag.Metadata) {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	// The tag package trusts the sizes a file states.
	defer func() {
		if recover() != nil {
			m = nil
		}
	}()
	m, err = tag.ReadFrom(f)
	if err != nil {
		return nil
	}
	return m
}

// length reads how long a file plays, without decoding it.
func length(path string) time.Duration {
	if strings.EqualFold(filepath.Ext(path), ".mp3") {
		// The decoder would read the whole file to tell.
		return mp3Length(path)
	}
	src, c, err := decode.Open(path)
	if err != nil {
		return 0
	}
	defer c.Close()
	if s, ok := src.(ggau.Sized); ok {
		if n, known := s.Frames(); known {
			return src.Format().Duration(n)
		}
	}
	return 0
}

// clean trims a tag's text, and mends Korean written in EUC-KR but marked
// as Latin-1, as many old MP3s have it.
func clean(s string) string {
	s = strings.TrimSpace(strings.Trim(s, "\x00"))
	raw := make([]byte, 0, len(s))
	high := 0 // high bytes in a row
	any := false
	for _, r := range s {
		switch {
		case r > 0xff:
			return s
		case r >= 0xa1:
			high, any = high+1, true
		case r >= 0x80 || high%2 == 1:
			return s
		default:
			high = 0
		}
		raw = append(raw, byte(r))
	}
	if !any || high%2 == 1 {
		return s
	}
	mended, err := korean.EUCKR.NewDecoder().String(string(raw))
	if err != nil || strings.ContainsRune(mended, unicode.ReplacementChar) || !strings.ContainsFunc(mended, isHangul) {
		return s
	}
	return mended
}

func isHangul(r rune) bool { return r >= 0xac00 && r <= 0xd7a3 }

// coverNames are the pictures looked for beside a file without its own.
var coverNames = []string{"cover", "folder", "front", "album"}

// Cover returns the encoded picture of a track's album, or nil: the file's
// own, or else one in its folder.
func Cover(path string) []byte {
	if m := readTag(path); m != nil {
		if p := m.Picture(); p != nil && len(p.Data) > 0 {
			return p.Data
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return nil
	}
	for _, name := range coverNames {
		for _, e := range entries {
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext != ".jpg" && ext != ".jpeg" && ext != ".png" {
				continue
			}
			if strings.EqualFold(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())), name) {
				if data, err := os.ReadFile(filepath.Join(filepath.Dir(path), e.Name())); err == nil {
					return data
				}
			}
		}
	}
	return nil
}
