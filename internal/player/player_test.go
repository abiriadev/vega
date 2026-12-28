package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/ggstaxx/ggau"
	"github.com/ggstaxx/ggau/ggautest"

	"github.com/abiriadev/vega/internal/library"
)

// tone is a source of one constant value, so that what is heard tells the
// track.
type tone struct {
	form   ggau.Format
	v      float32
	n, pos int64
}

func (t *tone) Format() ggau.Format { return t.form }
func (t *tone) CanSeek() bool       { return true }
func (t *tone) SeekFrame(_ context.Context, f int64) error {
	t.pos = min(f, t.n)
	return nil
}
func (t *tone) ReadFrames(_ context.Context, dst []float32) (int, error) {
	n := min(int64(len(dst)/t.form.Channels), t.n-t.pos)
	if n == 0 {
		return 0, io.EOF
	}
	for i := range int(n) * t.form.Channels {
		dst[i] = t.v
	}
	t.pos += n
	return int(n), nil
}

type nopCloser struct{}

func (nopCloser) Close() error { return nil }

type rig struct {
	t      *testing.T
	w      *ggautest.World
	p      *Player
	files  map[string]func() ggau.Source
	tracks []library.Track
}

var stereo = ggau.Format{SampleRate: 48000, Channels: 2}

// newRig has tracks a, b, c and so on, of a second each and the values 0.1,
// 0.2, 0.3...
func newRig(t *testing.T, forms ...ggau.Format) *rig {
	r := &rig{t: t, w: ggautest.NewWorld(), files: map[string]func() ggau.Source{}}
	for i, f := range forms {
		path := string(rune('a' + i))
		r.files[path] = func() ggau.Source {
			return &tone{form: f, v: float32(i+1) / 10, n: int64(f.SampleRate)}
		}
		r.tracks = append(r.tracks, library.Track{Path: path, Title: path, Duration: time.Second})
	}
	eng := r.w.Engine(ggau.Config{})
	r.p = New(eng, func(path string) (ggau.Source, io.Closer, error) {
		if f := r.files[path]; f != nil {
			return f(), nopCloser{}, nil
		}
		return nil, nil, fmt.Errorf("%s: broken", path)
	})
	t.Cleanup(func() {
		r.p.Close()
		eng.Close()
	})
	return r
}

func (r *rig) wait(what string, ok func(Status) bool) Status {
	r.t.Helper()
	for range 2000 {
		if s := r.p.Status(); ok(s) {
			return s
		}
		time.Sleep(time.Millisecond)
	}
	r.t.Fatalf("no %s: %+v", what, r.p.Status())
	return Status{}
}

// ready waits for the player to have an output.
func (r *rig) ready() {
	r.t.Helper()
	r.wait("output", func(Status) bool {
		r.p.mu.Lock()
		defer r.p.mu.Unlock()
		return r.p.out != nil
	})
}

// heard is the values heard in turn over d, leaving out ramps, and how many
// silent frames there were between sounds.
func (r *rig) heard(d time.Duration) (values []int, gap int) {
	r.w.Advance(d)
	return digest(r.w.Speaker("").Take())
}

func digest(s []float32) (values []int, gap int) {
	silent, last, held := 0, 0, 0
	for i := 0; i < len(s); i += 2 {
		if s[i] < 0.001 {
			silent++
			continue
		}
		if len(values) > 0 {
			gap += silent
		}
		silent = 0
		tenth := s[i] * 10
		v := int(tenth + 0.5)
		if d := tenth - float32(v); d > 0.001 || d < -0.001 {
			held = 0
			continue
		}
		if v != last {
			last, held = v, 0
		}
		if held++; held < 100 {
			continue // passing through in a ramp
		}
		if len(values) == 0 || values[len(values)-1] != v {
			values = append(values, v)
		}
	}
	return values, gap
}

func equal(a, b []int) bool { return fmt.Sprint(a) == fmt.Sprint(b) }

func TestTracksFollowWithoutAGap(t *testing.T) {
	mono := ggau.Format{SampleRate: 48000, Channels: 1}
	r := newRig(t, stereo, mono, stereo)
	r.p.Play(r.tracks, 0)
	r.ready()
	r.w.Advance(1500 * time.Millisecond)
	if s := r.p.Status(); s.Track.Title != "b" || s.Position < 300*time.Millisecond || s.Position > 500*time.Millisecond {
		t.Errorf("after 1.5s: %+v", s)
	}
	r.w.Advance(2 * time.Second)
	values, gap := digest(r.w.Speaker("").Take())
	if !equal(values, []int{1, 2, 3}) || gap != 0 {
		t.Errorf("heard %v with %d silent frames between", values, gap)
	}
	s := r.wait("end", func(s Status) bool { return !s.Playing })
	if s.Track.Title != "a" || s.Position != 0 {
		t.Errorf("at the end: %+v", s)
	}
}

func TestAnotherRateHasItsOwnOutput(t *testing.T) {
	r := newRig(t, stereo, ggau.Format{SampleRate: 44100, Channels: 2})
	r.p.Play(r.tracks, 0)
	r.ready()
	r.w.Advance(1200 * time.Millisecond)
	r.wait("second track", func(s Status) bool { return s.Track.Title == "b" && s.Playing })
	r.ready()
	values, _ := r.heard(1200 * time.Millisecond)
	if !equal(values, []int{1, 2}) {
		t.Errorf("heard %v", values)
	}
}

func TestSeekStaysInTheTrackHeard(t *testing.T) {
	r := newRig(t, stereo, stereo)
	r.p.Play(r.tracks, 0)
	r.ready()
	// By now the second track is being read.
	r.w.Advance(800 * time.Millisecond)
	r.p.Seek(200 * time.Millisecond)
	if s := r.p.Status(); s.Track.Title != "a" || s.Position.Round(time.Millisecond) != 200*time.Millisecond {
		t.Errorf("after the seek: %+v", s)
	}
	r.w.Speaker("").Take()
	values, gap := r.heard(1500 * time.Millisecond)
	if !equal(values, []int{1, 2}) || gap != 0 {
		t.Errorf("heard %v with %d silent frames between", values, gap)
	}
	r.p.Seek(100 * time.Millisecond)
	if s := r.p.Status(); s.Track.Title != "b" || s.Position.Round(time.Millisecond) != 100*time.Millisecond {
		t.Errorf("after a seek in the second: %+v", s)
	}
}

func TestRepeat(t *testing.T) {
	r := newRig(t, stereo, stereo)
	r.p.SetRepeat(RepeatAll)
	r.p.Play(r.tracks, 1)
	r.ready()
	if values, gap := r.heard(2500 * time.Millisecond); !equal(values, []int{2, 1, 2}) || gap != 0 {
		t.Errorf("repeating all, heard %v with %d silent", values, gap)
	}
	// The track being heard is repeated though the next was read already.
	r.p.Play(r.tracks, 0)
	r.ready()
	r.w.Advance(800 * time.Millisecond)
	r.p.SetRepeat(RepeatOne)
	r.w.Speaker("").Take()
	if values, _ := r.heard(1500 * time.Millisecond); !equal(values, []int{1}) {
		t.Errorf("repeating one, heard %v", values)
	}
	r.p.Next()
	if s := r.p.Status(); s.Track.Title != "b" {
		t.Errorf("next while repeating one: %+v", s)
	}
}

func TestShufflePlaysEachOnce(t *testing.T) {
	forms := make([]ggau.Format, 8)
	for i := range forms {
		forms[i] = stereo
	}
	r := newRig(t, forms...)
	r.p.SetShuffle(true)
	r.p.Play(r.tracks, 3)
	r.ready()
	values, _ := r.heard(8500 * time.Millisecond)
	seen := map[int]bool{}
	for _, v := range values {
		seen[v] = true
	}
	if len(values) != 8 || len(seen) != 8 || values[0] != 4 {
		t.Errorf("heard %v", values)
	}
}

func TestBrokenTracksAreSkipped(t *testing.T) {
	r := newRig(t, stereo, stereo, stereo)
	delete(r.files, "b")
	r.p.Play(r.tracks, 0)
	r.ready()
	r.w.Advance(1200 * time.Millisecond)
	if s := r.p.Status(); s.Track.Title != "c" {
		t.Errorf("after the first: %+v", s)
	}
	r.p.Play(r.tracks, 1)
	s := r.wait("third track", func(s Status) bool { return s.Track.Title == "c" && s.Err != nil })
	if !s.Playing {
		t.Errorf("not playing: %+v", s)
	}
	r.files = nil
	r.p.Play(r.tracks, 0)
	r.wait("giving up", func(s Status) bool { return !s.Playing && s.Err != nil })
}

func TestPauseNextPrevious(t *testing.T) {
	r := newRig(t, stereo, stereo, stereo)
	r.p.Play(r.tracks, 0)
	r.ready()
	r.w.Advance(300 * time.Millisecond)
	r.p.Toggle()
	r.w.Advance(100 * time.Millisecond)
	r.w.Speaker("").Take()
	before := r.p.Status().Position
	if values, _ := r.heard(time.Second); len(values) != 0 || r.p.Status().Position != before {
		t.Errorf("paused, heard %v", values)
	}
	r.p.Next()
	r.p.Next()
	if s := r.p.Status(); s.Track.Title != "c" || s.Playing || s.HasNext {
		t.Errorf("after two nexts: %+v", s)
	}
	r.p.Previous()
	r.p.Seek(500 * time.Millisecond)
	if s := r.p.Status(); s.Track.Title != "b" || s.Position != 500*time.Millisecond {
		t.Errorf("after previous and a seek: %+v", s)
	}
	r.p.Toggle()
	r.ready()
	if values, _ := r.heard(300 * time.Millisecond); !equal(values, []int{2}) {
		t.Errorf("heard %v", values)
	}
	if pos := r.p.Status().Position; pos < 600*time.Millisecond {
		t.Errorf("started at the beginning: %v", pos)
	}
}

func TestDeviceTroubleIsTold(t *testing.T) {
	r := newRig(t, stereo)
	r.w.FailOpens(ggau.ErrNoDevice, ggau.ErrNoDevice, ggau.ErrNoDevice, ggau.ErrNoDevice)
	r.p.Play(r.tracks, 0)
	r.ready()
	r.w.Advance(10 * time.Millisecond)
	s := r.wait("trouble", func(s Status) bool { return s.Device != nil })
	if !errors.Is(s.Device, ggau.ErrNoDevice) {
		t.Errorf("%v", s.Device)
	}
	r.wait("recovery", func(s Status) bool {
		r.w.Advance(10 * time.Millisecond)
		return s.Device == nil && s.Playing
	})
}
