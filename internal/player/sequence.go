package player

import (
	"context"
	"io"
	"slices"
	"sync"

	"github.com/ggstaxx/ggau"
)

// keep is how many tracks behind the one being read stay open, for the ones
// still being heard: ggau reads ahead by half a second.
const keep = 8

// opened is a track's open file.
type opened struct {
	at  int // index in the queue
	src ggau.Source
	c   io.Closer
}

// span is one track's part of a sequence.
type span struct {
	opened
	start int64 // where in the sequence it begins, in frames
}

// sequence is a Source that plays tracks back to back, so that nothing
// separates them. It is always in stereo; the tracks must share a rate.
// Its frames count on from track to track.
type sequence struct {
	form ggau.Format
	// next opens what follows the track at an index of the queue, or returns
	// nil if this sequence ends there.
	next func(at int) *opened
	// failed is told when a track broke off.
	failed func(at int, err error)

	// Only the goroutine that reads the source uses these.
	mono []float32
	pos  int64

	mu    sync.Mutex
	spans []span
}

func newSequence(first *opened, next func(int) *opened, failed func(int, error)) *sequence {
	return &sequence{
		form:   ggau.Format{SampleRate: first.src.Format().SampleRate, Channels: 2},
		next:   next,
		failed: failed,
		spans:  []span{{opened: *first}},
	}
}

func (s *sequence) Format() ggau.Format { return s.form }

func (s *sequence) CanSeek() bool { return true }

func (s *sequence) last() span {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spans[len(s.spans)-1]
}

func (s *sequence) ReadFrames(ctx context.Context, dst []float32) (int, error) {
	for {
		cur := s.last()
		n, err := s.read(ctx, cur.src, dst)
		s.pos += int64(n)
		if err == nil || ctx.Err() != nil {
			return n, err
		}
		if err != io.EOF {
			s.failed(cur.at, err)
		}
		if n > 0 {
			// The source says so again when it is asked for more.
			return n, nil
		}
		o := s.next(cur.at)
		if o == nil {
			return 0, io.EOF
		}
		s.append(o)
	}
}

// read reads a track, making mono stereo.
func (s *sequence) read(ctx context.Context, src ggau.Source, dst []float32) (int, error) {
	if src.Format().Channels == 2 {
		return src.ReadFrames(ctx, dst)
	}
	frames := len(dst) / 2
	if cap(s.mono) < frames {
		s.mono = make([]float32, frames)
	}
	n, err := src.ReadFrames(ctx, s.mono[:frames])
	for i, v := range s.mono[:max(n, 0)] {
		dst[2*i], dst[2*i+1] = v, v
	}
	return n, err
}

func (s *sequence) append(o *opened) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spans = append(s.spans, span{opened: *o, start: s.pos})
	if old := len(s.spans) - 1 - keep; old > 0 {
		for _, sp := range s.spans[:old] {
			sp.c.Close()
		}
		s.spans = slices.Delete(s.spans, 0, old)
	}
}

// SeekFrame moves to a frame of the sequence. Tracks after it are forgotten
// and asked for again, so this is also how to change what comes next.
func (s *sequence) SeekFrame(ctx context.Context, frame int64) error {
	s.mu.Lock()
	i := s.find(frame)
	for _, sp := range s.spans[i+1:] {
		sp.c.Close()
	}
	s.spans = s.spans[:i+1]
	cur := s.spans[i]
	s.mu.Unlock()

	frame = max(frame, cur.start)
	if sk, ok := cur.src.(ggau.Seeker); ok && sk.CanSeek() {
		if err := sk.SeekFrame(ctx, frame-cur.start); err != nil {
			return err
		}
	} else {
		return ggau.ErrNotSeekable
	}
	s.pos = frame
	return nil
}

// find returns the index of the span a frame is in.
func (s *sequence) find(frame int64) int {
	for i := len(s.spans) - 1; i > 0; i-- {
		if s.spans[i].start <= frame {
			return i
		}
	}
	return 0
}

// at tells which track a frame is in and where that track begins, and
// whether tracks after it were read already.
func (s *sequence) at(frame int64) (at int, start int64, more bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(frame)
	return s.spans[i].at, s.spans[i].start, i < len(s.spans)-1
}

// close closes the files.
func (s *sequence) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sp := range s.spans {
		sp.c.Close()
	}
}
