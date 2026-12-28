// Package decode opens music files as sources ggau can play.
package decode

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ggstaxx/ggau"
	"github.com/ggstaxx/ggau/codec/flac"
	"github.com/ggstaxx/ggau/codec/mp3"
	"github.com/ggstaxx/ggau/codec/vorbis"
	"github.com/ggstaxx/ggau/codec/wav"
)

// readers makes the source for each kind of file, by its extension.
var readers = map[string]func(*os.File) (ggau.Source, error){
	".mp3":  func(f *os.File) (ggau.Source, error) { return mp3.NewReader(f) },
	".flac": func(f *os.File) (ggau.Source, error) { return flac.NewReader(f) },
	".ogg":  func(f *os.File) (ggau.Source, error) { return vorbis.NewReader(f) },
	".oga":  func(f *os.File) (ggau.Source, error) { return vorbis.NewReader(f) },
	".wav":  func(f *os.File) (ggau.Source, error) { return wav.NewReader(f) },
}

// Supported reports whether the file's name is of a kind Open knows.
func Supported(path string) bool {
	_, ok := readers[strings.ToLower(filepath.Ext(path))]
	return ok
}

// Open opens a music file. The closer is to be closed once the source is
// no longer read.
func Open(path string) (ggau.Source, io.Closer, error) {
	read, ok := readers[strings.ToLower(filepath.Ext(path))]
	if !ok {
		return nil, nil, fmt.Errorf("%s: unknown kind of file", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	src, err := read(f)
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return src, f, nil
}
