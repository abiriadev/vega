package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // the formats covers come in
	_ "image/jpeg"
	_ "image/png"
	"log/slog"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/ggstaxx/ggau"
	"github.com/ironpark/ggfx"
	"github.com/ironpark/ggui"
	"github.com/ironpark/ggui/platform"
	"golang.org/x/image/draw"

	"github.com/abiriadev/vega/internal/library"
	"github.com/abiriadev/vega/internal/player"
)

// coverSize is the side of a cover in pixels: twice what it is shown at.
const coverSize = 112

// Progress is how far a scan is.
type Progress struct {
	Running     bool
	Done, Total int
}

// Model is what the window shows and does.
type Model struct {
	port   ggui.Port
	eng    *ggau.Engine
	player *player.Player
	prefs  Prefs
	path   string // of the settings, or ""

	Tracks *ggui.StateValue[[]library.Track]
	Query  *ggui.StateValue[string]
	// Shown are the tracks that match the query.
	Shown    *ggui.DerivedValue[[]library.Track]
	Folders  *ggui.StateValue[[]string]
	Scan     *ggui.StateValue[Progress]
	Selected *ggui.StateValue[string] // a path

	Status *ggui.StateValue[player.Status]
	// Seek is the seek slider's place, from 0 to 1.
	Seek   *ggui.StateValue[float64]
	Volume *ggui.StateValue[float64]
	Cover  *ggui.StateValue[*ggfx.Image]

	Outputs *ggui.StateValue[[]ggau.Device]
	Output  *ggui.StateValue[string]

	showRow func(path string) // scrolls the list to a track
	seeking bool              // the slider is being dragged
	cover   string            // path the cover is of
	queued  atomic.Bool
	stop    context.CancelFunc // ends the scan
	scans   int
	cancels []func()
}

// NewModel makes the model of a window. The engine stays the caller's.
func NewModel(port ggui.Port, eng *ggau.Engine, open player.Open, path string) *Model {
	m := &Model{
		port: port, eng: eng, path: path,
		player:   player.New(eng, open),
		Tracks:   ggui.State([]library.Track(nil)),
		Query:    ggui.State(""),
		Folders:  ggui.State([]string(nil)),
		Scan:     ggui.State(Progress{}),
		Selected: ggui.State(""),
		Status:   ggui.State(player.Status{Volume: 1}).WithEqual(nil),
		Seek:     ggui.State(0.0),
		Volume:   ggui.State(1.0),
		Cover:    ggui.State((*ggfx.Image)(nil)),
		Outputs:  ggui.State([]ggau.Device(nil)),
		Output:   ggui.State(""),
		stop:     func() {},
		showRow:  func(string) {},
	}
	m.Shown = ggui.Combine(m.Tracks, m.Query, func(all []library.Track, query string) []library.Track {
		if query == "" {
			return all
		}
		var out []library.Track
		for _, t := range all {
			if t.Matches(query) {
				out = append(out, t)
			}
		}
		return out
	})
	m.player.OnChange(func() {
		// Many changes make one refresh.
		if m.queued.CompareAndSwap(false, true) {
			m.port.Post(func(u ggui.UI) {
				m.queued.Store(false)
				m.refresh(u)
			})
		}
	})
	m.cancels = append(m.cancels, ggau.On(eng, func(ggau.DevicesChanged) { m.listOutputs() }))
	return m
}

// Start takes up where the last run left off. folders, if there are any,
// are shown instead of the kept ones.
func (m *Model) Start(u ggui.UI, folders []string) {
	if m.path != "" {
		var err error
		if m.prefs, err = LoadPrefs(m.path); err != nil {
			slog.Warn("reading the settings", "err", err)
		}
	}
	if v := m.prefs.Volume; v != nil {
		m.player.SetVolume(*v)
	}
	m.player.SetShuffle(m.prefs.Shuffle)
	if m.prefs.Repeat != "" {
		m.player.SetRepeat(m.prefs.Repeat)
	}
	if m.prefs.Output != "" {
		m.eng.SetOutput(m.prefs.Output)
		u.Set(m.Output, m.prefs.Output)
	}
	if len(folders) == 0 {
		folders = m.prefs.Folders
	}
	u.Set(m.Folders, folders)
	u.Set(m.Volume, m.player.Status().Volume)
	go m.listOutputs()
	m.Rescan(u)
}

// Player is what plays, for others that control it.
func (m *Model) Player() *player.Player { return m.player }

// Close stops the music and keeps the settings.
func (m *Model) Close() {
	m.stop()
	for _, cancel := range m.cancels {
		cancel()
	}
	s := m.player.Status()
	m.player.Close()
	if m.path == "" {
		return
	}
	m.prefs.Volume, m.prefs.Shuffle, m.prefs.Repeat = &s.Volume, s.Shuffle, s.Repeat
	if s.Loaded {
		m.prefs.Track, m.prefs.Position = s.Track.Path, s.Position
	}
	m.save()
}

func (m *Model) save() {
	if m.path == "" {
		return
	}
	if err := SavePrefs(m.path, m.prefs); err != nil {
		slog.Warn("saving the settings", "err", err)
	}
}

// refresh copies what the player does into the window's state.
func (m *Model) refresh(u ggui.UI) {
	s := m.player.Status()
	u.Set(m.Status, s)
	u.Set(m.Volume, s.Volume)
	if !m.seeking {
		part := 0.0
		if s.Track.Duration > 0 {
			part = min(float64(s.Position)/float64(s.Track.Duration), 1)
		}
		u.Set(m.Seek, part)
	}
	if s.Track.Path != m.cover {
		m.cover = s.Track.Path
		m.loadCover(s.Track.Path)
	}
}

func (m *Model) loadCover(path string) {
	go func() {
		img := smallCover(library.Cover(path))
		m.port.Post(func(u ggui.UI) {
			if m.cover != path {
				return
			}
			if img == nil {
				u.Set(m.Cover, nil)
				return
			}
			u.Set(m.Cover, ggfx.NewImageFromImage(img))
		})
	}()
}

// smallCover decodes a picture and cuts it to a small square.
func smallCover(data []byte) image.Image {
	if data == nil {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	if side == 0 {
		return nil
	}
	at := image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2)
	dst := image.NewRGBA(image.Rect(0, 0, coverSize, coverSize))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, image.Rectangle{Min: at, Max: at.Add(image.Pt(side, side))}, draw.Src, nil)
	return dst
}

func (m *Model) listOutputs() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := m.eng.Devices(ctx, ggau.Output)
	if err != nil {
		slog.Warn("listing the output devices", "err", err)
		return
	}
	m.port.Post(func(u ggui.UI) { u.Set(m.Outputs, list.Devices) })
}

// SetOutput plays on another device; "" is the system's choice.
func (m *Model) SetOutput(u ggui.UI, id string) {
	m.eng.SetOutput(id)
	u.Set(m.Output, id)
	m.prefs.Output = id
	m.save()
}

// ChooseFolder asks for a folder of music and shows it.
func (m *Model) ChooseFolder(u ggui.UI) {
	dialogs := ggui.CurrentHost().Dialogs()
	start := ""
	if f := u.Peek(m.Folders); len(f) > 0 {
		start = f[0]
	}
	u.Async(start, func(_ context.Context, dir string) (string, error) {
		return dialogs.PickFolder(platform.FileDialog{Title: "Choose your music folder", Directory: dir})
	}, func(u ggui.UI, path string, err error) {
		switch {
		case err == nil && path != "":
			m.SetFolders(u, []string{path})
		case err != nil && !errors.Is(err, platform.ErrCanceled):
			slog.Warn("choosing a folder", "err", err)
		}
	})
}

// SetFolders shows the music in other folders, and keeps them for the next
// run.
func (m *Model) SetFolders(u ggui.UI, folders []string) {
	u.Set(m.Folders, folders)
	m.prefs.Folders = folders
	m.save()
	m.Rescan(u)
}

// Rescan reads the folders again.
func (m *Model) Rescan(u ggui.UI) {
	m.stop()
	folders := u.Peek(m.Folders)
	if len(folders) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.stop = cancel
	m.scans++
	scan := m.scans
	u.Set(m.Scan, Progress{Running: true})
	go func() {
		defer cancel()
		var told time.Time
		tracks, err := library.Scan(ctx, folders, func(done, total int) {
			if time.Since(told) < 100*time.Millisecond {
				return
			}
			told = time.Now()
			m.port.Post(func(u ggui.UI) {
				if m.scans == scan {
					u.Set(m.Scan, Progress{Running: true, Done: done, Total: total})
				}
			})
		})
		if err != nil {
			return // another scan took its place
		}
		m.port.Post(func(u ggui.UI) {
			if m.scans != scan {
				return
			}
			u.Set(m.Scan, Progress{})
			u.Set(m.Tracks, tracks)
			m.resume(tracks)
		})
	}()
}

// resume puts the track of the last run in the player, unless there is one.
func (m *Model) resume(tracks []library.Track) {
	if m.player.Status().Loaded || m.prefs.Track == "" {
		return
	}
	i := slices.IndexFunc(tracks, func(t library.Track) bool { return t.Path == m.prefs.Track })
	if i >= 0 {
		m.player.Restore(tracks, i, m.prefs.Position)
	}
}

// PlayTrack plays the shown tracks from one on.
func (m *Model) PlayTrack(u ggui.UI, path string) {
	shown := u.Peek(m.Shown)
	i := slices.IndexFunc(shown, func(t library.Track) bool { return t.Path == path })
	if i >= 0 {
		m.player.Play(shown, i)
	}
}

// Select moves the selection down the list by some rows.
func (m *Model) Select(u ggui.UI, by int) {
	shown, sel := u.Peek(m.Shown), u.Peek(m.Selected)
	if len(shown) == 0 {
		return
	}
	i := slices.IndexFunc(shown, func(t library.Track) bool { return t.Path == sel })
	if i < 0 && by < 0 {
		i = len(shown)
	}
	path := shown[min(max(i+by, 0), len(shown)-1)].Path
	u.Set(m.Selected, path)
	m.showRow(path)
}

// Toggle plays or pauses. With nothing in the player it starts with the
// selected track, or the first.
func (m *Model) Toggle(u ggui.UI) {
	if m.player.Status().Loaded {
		m.player.Toggle()
		return
	}
	shown := u.Peek(m.Shown)
	if len(shown) == 0 {
		return
	}
	i := slices.IndexFunc(shown, func(t library.Track) bool { return t.Path == u.Peek(m.Selected) })
	m.player.Play(shown, max(i, 0))
}

// Next goes to the next track.
func (m *Model) Next(ggui.UI) { m.player.Next() }

// Previous goes to the start of the track or to the one before.
func (m *Model) Previous(ggui.UI) { m.player.Previous() }

// Reveal shows a file in the system's file manager.
func (m *Model) Reveal(path string) {
	go func() {
		if err := platform.Reveal(path); err != nil {
			slog.Warn("showing a file in its folder", "err", err)
		}
	}()
}

// Skip moves within the track.
func (m *Model) Skip(d time.Duration) { m.player.Seek(m.player.Status().Position + d) }

// drag notes that the seek slider moves, and drop seeks to where it was
// let go.
func (m *Model) drag(float64) { m.seeking = true }

func (m *Model) drop(part float64) {
	m.seeking = false
	if s := m.player.Status(); s.Track.Duration > 0 {
		m.player.Seek(time.Duration(part * float64(s.Track.Duration)))
	}
}

// ToggleShuffle turns the random order on or off.
func (m *Model) ToggleShuffle(ggui.UI) { m.player.SetShuffle(!m.player.Status().Shuffle) }

// CycleRepeat goes from no repeat to all to one.
func (m *Model) CycleRepeat(ggui.UI) {
	next := map[player.Repeat]player.Repeat{
		player.RepeatOff: player.RepeatAll, player.RepeatAll: player.RepeatOne, player.RepeatOne: player.RepeatOff,
	}
	m.player.SetRepeat(next[m.player.Status().Repeat])
}

// trouble says what is wrong, for people, or "".
func trouble(s player.Status) string {
	switch {
	case errors.Is(s.Device, ggau.ErrNoDevice):
		return "No sound device was found. Playback goes on when one appears."
	case s.Device != nil:
		return fmt.Sprintf("The sound device does not work: %v", s.Device)
	case s.Err != nil:
		return fmt.Sprintf("Could not play %v", s.Err)
	}
	return ""
}

// folderNames names the folders, for the window.
func folderNames(folders []string) string {
	switch len(folders) {
	case 0:
		return ""
	case 1:
		return filepath.Base(folders[0])
	}
	return fmt.Sprintf("%d folders", len(folders))
}
