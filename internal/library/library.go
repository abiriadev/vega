// Package library finds music files and reads what they say of themselves.
package library

import (
	"cmp"
	"context"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/abiriadev/vega/internal/decode"
)

// Track is one music file.
type Track struct {
	Path        string
	Title       string // the file's name if it has no tag
	Artist      string
	Album       string
	AlbumArtist string
	Year        int
	Disc, Num   int           // 0 if unknown
	Duration    time.Duration // 0 if unknown
}

// By is the artist an album is filed under.
func (t Track) By() string { return cmp.Or(t.AlbumArtist, t.Artist) }

// Matches reports whether every word of the query is somewhere in the
// track's texts.
func (t Track) Matches(query string) bool {
	text := strings.ToLower(t.Title + "\n" + t.Artist + "\n" + t.Album + "\n" + t.AlbumArtist)
	for word := range strings.FieldsSeq(strings.ToLower(query)) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}

// Compare orders tracks by artist, album, disc and number. Tracks without
// an artist or an album come last.
func Compare(a, b Track) int {
	text := func(a, b string) int {
		if (a == "") != (b == "") {
			if a == "" {
				return 1
			}
			return -1
		}
		return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	}
	return cmp.Or(
		text(a.By(), b.By()),
		cmp.Compare(a.Year, b.Year),
		text(a.Album, b.Album),
		cmp.Compare(a.Disc, b.Disc),
		cmp.Compare(a.Num, b.Num),
		text(a.Title, b.Title),
		strings.Compare(a.Path, b.Path),
	)
}

// Scan finds the music files under the folders and returns them in order.
// Folders and files that cannot be read are left out, as are hidden ones.
// progress, if not nil, is told how many files were read, from any
// goroutine.
func Scan(ctx context.Context, folders []string, progress func(done, total int)) ([]Track, error) {
	var paths []string
	seen := map[string]bool{}
	for _, folder := range folders {
		filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return nil
			}
			if path != folder && strings.HasPrefix(d.Name(), ".") {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !d.IsDir() && decode.Supported(path) && !seen[path] {
				seen[path] = true
				paths = append(paths, path)
			}
			return nil
		})
	}

	tracks := make([]Track, len(paths))
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		done int
	)
	next := make(chan int)
	for range min(runtime.GOMAXPROCS(0), 8) {
		wg.Go(func() {
			for i := range next {
				tracks[i] = Read(paths[i])
				if progress != nil {
					mu.Lock()
					done++
					progress(done, len(paths))
					mu.Unlock()
				}
			}
		})
	}
feed:
	for i := range paths {
		select {
		case next <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(tracks, Compare)
	return tracks, nil
}
