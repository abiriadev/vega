// Package player plays a queue of tracks. It knows nothing of the window.
package player

import (
	"io"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/ggstaxx/ggau"

	"github.com/abiriadev/vega/internal/library"
)

// Repeat says what happens after a track.
type Repeat string

const (
	RepeatOff Repeat = "off"
	RepeatAll Repeat = "all"
	RepeatOne Repeat = "one"
)

// tick is how often listeners hear of the position while something plays.
const tick = 200 * time.Millisecond

// restart is how far into a track Previous goes to its start instead.
const restart = 3 * time.Second

// Status is what the player is doing.
type Status struct {
	Track    library.Track
	Loaded   bool // whether there is a track
	Playing  bool
	Position time.Duration
	HasNext  bool
	Shuffle  bool
	Repeat   Repeat
	Volume   float64 // 0 to 1, as on a slider
	// Seeks grows whenever the position jumps.
	Seeks int
	// Err is why the last track that failed did, until another plays.
	Err error
	// Device is the trouble with the output device, or nil.
	Device error
}

// Open opens a file; it is decode.Open but in tests.
type Open func(path string) (ggau.Source, io.Closer, error)

// Player plays a queue. Its methods may be called from any goroutine and do
// not wait for files or the device.
type Player struct {
	eng    *ggau.Engine
	open   Open
	cancel func()

	mu       sync.Mutex
	onChange []func()
	timer    *time.Timer
	closed   bool

	queue []library.Track
	order []int // indexes of queue, as they are played
	at    int   // index of the track that plays, as last seen
	want  bool  // whether it should play

	gen     int // grows whenever another output is made
	out     *ggau.Player
	seq     *sequence
	began   int64 // where in seq the track heard begins, as last seen
	loading bool
	from    time.Duration // where to start the track being loaded, or the one not yet loaded

	shuffle bool
	repeat  Repeat
	volume  float64
	seeks   int
	err     error
	device  error
}

// New returns a player on the engine, which it does not close.
func New(eng *ggau.Engine, open Open) *Player {
	p := &Player{eng: eng, open: open, repeat: RepeatOff, volume: 1}
	p.cancel = eng.Subscribe(p.event)
	return p
}

// OnChange adds a function called, on some goroutine, after anything in the
// status changed, and now and then while playing. It must not block.
func (p *Player) OnChange(fn func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onChange = append(p.onChange, fn)
}

// unlock ends a change: it lets go of the lock and tells the listeners.
func (p *Player) unlock() {
	fns := p.onChange
	if p.want && !p.closed {
		if p.timer == nil {
			p.timer = time.AfterFunc(tick, p.tick)
		}
	}
	p.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func (p *Player) tick() {
	p.mu.Lock()
	p.timer = nil
	p.unlock()
}

func (p *Player) event(e ggau.Event) {
	p.mu.Lock()
	defer p.unlock()
	switch e := e.(type) {
	case ggau.StreamError:
		p.device = e.Err
	case ggau.DeviceLost:
		// ggau paused the output.
		p.device, p.want = e.Err, false
	case ggau.StreamReopened:
		p.device = nil
	}
}

// Close stops the player.
func (p *Player) Close() {
	p.cancel()
	p.mu.Lock()
	p.closed, p.want = true, false
	p.gen++
	drop := p.detach()
	p.mu.Unlock()
	drop()
}

// detach takes the output away. The function it returns closes it, and is to
// be called without the lock: the output may be asking for the next track.
func (p *Player) detach() (drop func()) {
	out, seq := p.out, p.seq
	p.out, p.seq = nil, nil
	if out == nil {
		return func() {}
	}
	return func() {
		out.Close()
		seq.close()
	}
}

// Play plays tracks from the one at an index on.
func (p *Player) Play(tracks []library.Track, index int) {
	p.load(tracks, index, 0, true)
}

// Restore makes tracks the queue without playing them.
func (p *Player) Restore(tracks []library.Track, index int, from time.Duration) {
	p.load(tracks, index, from, false)
}

func (p *Player) load(tracks []library.Track, index int, from time.Duration, play bool) {
	if index < 0 || index >= len(tracks) {
		return
	}
	p.mu.Lock()
	defer p.unlock()
	p.queue, p.at = slices.Clone(tracks), index
	p.arrange()
	p.want = play
	p.start(index, from)
}

// arrange makes the order anew. A shuffled one begins with the current track.
func (p *Player) arrange() {
	p.order = make([]int, len(p.queue))
	for i := range p.order {
		p.order[i] = i
	}
	if p.shuffle && len(p.order) > 0 {
		rand.Shuffle(len(p.order), func(i, j int) { p.order[i], p.order[j] = p.order[j], p.order[i] })
		i := slices.Index(p.order, p.at)
		p.order[0], p.order[i] = p.order[i], p.order[0]
	}
}

// start plays the track at an index from a position. Files are opened on
// another goroutine, as some take long.
func (p *Player) start(at int, from time.Duration) {
	p.at, p.from, p.err = at, from, nil
	p.gen++
	p.seeks++
	go p.detach()()
	if !p.want {
		p.loading = false
		return // it is opened when it is to play
	}
	p.loading = true
	go p.begin(p.gen, at, from)
}

func (p *Player) begin(gen, at int, from time.Duration) {
	var failure error
	for range p.length() {
		o, err := p.openAt(gen, at)
		if err == nil && o == nil {
			return // superseded
		}
		if err == nil {
			p.install(gen, o, from, failure)
			return
		}
		// Skip what cannot be played, but say so.
		failure, from = err, 0
		p.mu.Lock()
		next, ok := p.following(at, true)
		p.mu.Unlock()
		if !ok {
			break
		}
		at = next
	}
	p.mu.Lock()
	defer p.unlock()
	if p.gen == gen {
		p.err, p.want, p.loading = failure, false, false
	}
}

func (p *Player) length() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.queue)
}

// openAt opens the track at an index, or returns nil if gen is over.
func (p *Player) openAt(gen, at int) (*opened, error) {
	p.mu.Lock()
	if p.gen != gen || at >= len(p.queue) {
		p.mu.Unlock()
		return nil, nil
	}
	path := p.queue[at].Path
	p.mu.Unlock()
	src, c, err := p.open(path)
	if err != nil {
		return nil, err
	}
	return &opened{at: at, src: src, c: c}, nil
}

// install makes a track the output.
func (p *Player) install(gen int, o *opened, from time.Duration, failure error) {
	p.mu.Lock()
	defer p.unlock()
	if p.gen != gen {
		o.c.Close()
		return
	}
	p.at, p.loading, p.err = o.at, false, failure
	p.began = 0
	p.seq = newSequence(o,
		func(at int) *opened { return p.follow(gen, at) },
		func(at int, err error) { p.broke(gen, err) },
	)
	p.out = p.eng.NewPlayer(p.seq)
	if from > 0 {
		p.out.Seek(from)
	}
	if p.want {
		p.out.Play()
	}
	go p.watch(gen, p.out)
}

// follow opens what comes after a track for the sequence, or returns nil to
// end it: at the end of the queue, and before a track of another rate, which
// needs an output of its own.
func (p *Player) follow(gen, at int) *opened {
	for range p.length() {
		p.mu.Lock()
		next, ok := p.following(at, false)
		seq := p.seq
		p.mu.Unlock()
		if !ok || seq == nil {
			return nil
		}
		o, err := p.openAt(gen, next)
		if err == nil && o == nil {
			return nil
		}
		if err == nil {
			if o.src.Format().SampleRate != seq.form.SampleRate {
				o.c.Close()
				return nil
			}
			return o
		}
		p.broke(gen, err)
		at = next
	}
	return nil
}

// broke notes a track that could not be played or not to its end.
func (p *Player) broke(gen int, err error) {
	p.mu.Lock()
	defer p.unlock()
	if p.gen == gen {
		p.err = err
	}
}

// following is the index of the track after another, if there is one. skip
// is for going on by hand, which leaves a repeated track.
func (p *Player) following(at int, skip bool) (int, bool) {
	place := slices.Index(p.order, at)
	switch {
	case place < 0:
		return 0, false
	case p.repeat == RepeatOne && !skip:
		return at, true
	case place+1 < len(p.order):
		return p.order[place+1], true
	case p.repeat != RepeatOff:
		return p.order[0], true
	}
	return 0, false
}

// watch waits for an output to end and goes on with the next.
func (p *Player) watch(gen int, out *ggau.Player) {
	<-out.Done()
	p.mu.Lock()
	defer p.unlock()
	if p.gen != gen {
		return
	}
	p.sync()
	if err := out.Err(); err != nil {
		p.err = err
	}
	failure := p.err
	if next, ok := p.following(p.at, false); ok {
		p.start(next, 0)
		p.err = failure
		return
	}
	p.want = false
	if len(p.order) > 0 {
		p.start(p.order[0], 0)
	}
	p.err = failure
}

// sync finds which track is heard, and returns the position in it.
func (p *Player) sync() time.Duration {
	if p.out == nil {
		return p.from
	}
	pos := p.out.Position()
	at, start, _ := p.seq.at(p.seq.form.Frames(pos))
	if p.at != at {
		p.at, p.err = at, nil
	} else if start != p.began {
		p.seeks++ // a repeated track is back at its start
	}
	p.began = start
	return max(pos-p.seq.form.Duration(start), 0)
}

// Status tells what the player is doing.
func (p *Player) Status() Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := Status{
		Playing: p.want, Shuffle: p.shuffle, Repeat: p.repeat, Volume: p.volume,
		Seeks: p.seeks, Device: p.device,
	}
	s.Position = p.sync()
	s.Err = p.err
	if len(p.order) > 0 {
		s.Track, s.Loaded = p.queue[p.at], true
		_, s.HasNext = p.following(p.at, true)
	}
	return s
}

// SetPlaying plays or pauses.
func (p *Player) SetPlaying(on bool) {
	p.mu.Lock()
	defer p.unlock()
	p.setPlaying(on)
}

// Toggle plays if paused and pauses if playing.
func (p *Player) Toggle() {
	p.mu.Lock()
	defer p.unlock()
	p.setPlaying(!p.want)
}

func (p *Player) setPlaying(on bool) {
	if len(p.order) == 0 || p.closed {
		return
	}
	p.want = on
	switch {
	case p.out != nil && on:
		p.out.Play()
	case p.out != nil:
		p.out.Pause()
	case on && !p.loading:
		p.start(p.at, p.from)
	}
}

// Next goes on to the next track.
func (p *Player) Next() {
	p.mu.Lock()
	defer p.unlock()
	p.sync()
	if next, ok := p.following(p.at, true); ok {
		p.start(next, 0)
	}
}

// Previous goes to the start of the track, or from near its start to the
// one before.
func (p *Player) Previous() {
	p.mu.Lock()
	defer p.unlock()
	if len(p.order) == 0 {
		return
	}
	pos, place := p.sync(), slices.Index(p.order, p.at)
	if pos < restart {
		if place > 0 {
			place--
		} else if p.repeat != RepeatOff {
			place = len(p.order) - 1
		}
	}
	p.start(p.order[place], 0)
}

// Seek moves to a position in the track.
func (p *Player) Seek(d time.Duration) {
	p.mu.Lock()
	defer p.unlock()
	if len(p.order) == 0 {
		return
	}
	d = max(d, 0)
	if full := p.queue[p.at].Duration; full > 0 {
		d = min(d, full)
	}
	p.seeks++
	if p.out == nil {
		p.from = d
		if p.loading {
			p.start(p.at, d)
		}
		return
	}
	p.sync()
	_, start, _ := p.seq.at(p.seq.form.Frames(p.out.Position()))
	if err := p.out.Seek(p.seq.form.Duration(start) + d); err != nil {
		p.err = err
	}
}

// replan has the sequence ask again for what comes next, if it read on into
// a track that no longer does.
func (p *Player) replan() {
	if p.out == nil {
		return
	}
	pos := p.out.Position()
	if _, _, more := p.seq.at(p.seq.form.Frames(pos)); more {
		p.out.Seek(pos)
	}
}

// SetShuffle plays the queue in a random order or its own.
func (p *Player) SetShuffle(on bool) {
	p.mu.Lock()
	defer p.unlock()
	if p.shuffle == on {
		return
	}
	p.sync()
	p.shuffle = on
	p.arrange()
	p.replan()
}

// SetRepeat changes what happens after a track.
func (p *Player) SetRepeat(r Repeat) {
	p.mu.Lock()
	defer p.unlock()
	if p.repeat == r || !slices.Contains([]Repeat{RepeatOff, RepeatAll, RepeatOne}, r) {
		return
	}
	p.repeat = r
	p.replan()
}

// SetVolume sets the volume, from 0 to 1.
func (p *Player) SetVolume(v float64) {
	p.mu.Lock()
	defer p.unlock()
	p.volume = min(max(v, 0), 1)
	// Loudness is heard on a curve; the cube comes close to it.
	p.eng.SetVolume(p.volume * p.volume * p.volume)
}
