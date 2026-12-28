package app

import (
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ggstaxx/ggau"
	"github.com/ggstaxx/ggau/codec/wav"
	"github.com/ggstaxx/ggau/ggautest"
	"github.com/ironpark/ggui"
	"github.com/ironpark/ggui/dev/uitest"
	"github.com/ironpark/ggui/fonts/gofont"
	"github.com/ironpark/ggui/platform"

	"github.com/abiriadev/vega/internal/decode"
	"github.com/abiriadev/vega/internal/player"
)

func TestMain(m *testing.M) { uitest.Main(m) }

var windowSize = ggui.Sz(1000, 680)

type harness struct {
	t     *testing.T
	w     *ggautest.World
	p     *ggui.Probe
	m     *Model
	prefs string
}

// start mounts the player on virtual speakers.
func start(t *testing.T, prefs string, folders ...string) *harness {
	t.Helper()
	gofont.Enable()
	h := &harness{t: t, w: ggautest.NewWorld(), prefs: prefs}
	eng := h.w.Engine(ggau.Config{})
	h.p = ggui.ProbeBuilder(func() ggui.Widget {
		return ggui.Provide(ggui.ReducedMotionKey, true, Mount(eng, decode.Open, prefs, folders, func(_ ggui.Build, m *Model) { h.m = m }))
	}, windowSize)
	t.Cleanup(func() {
		h.p.Close()
		eng.Close()
	})
	h.p.Frame()
	return h
}

func (h *harness) wait(what string, ok func() bool) {
	h.t.Helper()
	if !h.p.WaitFor(ok, 5*time.Second) {
		h.t.Fatalf("no %s: %+v", what, h.p.Read(h.m.Status))
	}
}

func (h *harness) status() player.Status { return h.p.Read(h.m.Status) }

// shoot writes the window to the folder VEGA_SHOTS names, if it does.
func (h *harness) shoot(name string) {
	h.t.Helper()
	img := uitest.Render(h.p, windowSize, 1)
	dir := os.Getenv("VEGA_SHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		h.t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		h.t.Fatal(err)
	}
}

// music makes a folder of silent WAV files of two seconds.
func music(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		f, err := os.Create(filepath.Join(dir, name+".wav"))
		if err != nil {
			t.Fatal(err)
		}
		w := wav.NewWriter(f)
		form := ggau.Format{SampleRate: 48000, Channels: 1}
		if err := w.Start(form); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteBlock(ggau.Block{Samples: make([]float32, 2*form.SampleRate)}); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	return dir
}

func TestPlayFromTheList(t *testing.T) {
	h := start(t, "", music(t, "first", "second", "third"))
	h.wait("tracks", func() bool { return len(h.p.Read(h.m.Tracks)) == 3 })
	h.p.Frame()
	row, ok := h.p.Find("second")
	if !ok {
		t.Fatal("no row")
	}
	h.p.Click(row.Center())
	h.p.Click(row.Center())
	h.wait("second track", func() bool { return h.status().Playing && h.status().Track.Title == "second" })

	h.p.Tap("Next")
	h.wait("third track", func() bool { return h.status().Track.Title == "third" })
	h.p.Tap("Pause")
	h.wait("pause", func() bool { return !h.status().Playing })
	h.p.Key("space")
	h.wait("space to play", func() bool { return h.status().Playing })
	h.p.Tap("Shuffle")
	h.p.Tap("Repeat")
	h.wait("shuffle and repeat", func() bool { return h.status().Shuffle && h.status().Repeat == player.RepeatAll })
}

func TestKeysMoveInTheList(t *testing.T) {
	h := start(t, "", music(t, "first", "second", "third"))
	h.wait("tracks", func() bool { return len(h.p.Read(h.m.Tracks)) == 3 })
	h.p.Frame()
	h.p.Key("down", "down", "down", "down", "up", "enter")
	h.wait("second track", func() bool { return h.status().Playing && h.status().Track.Title == "second" })
}

func TestSearch(t *testing.T) {
	h := start(t, "", music(t, "first", "second", "third"))
	h.wait("tracks", func() bool { return len(h.p.Read(h.m.Tracks)) == 3 })
	h.p.Set(h.m.Query, "ir")
	h.p.Frame()
	if n := len(h.p.Read(h.m.Shown)); n != 2 {
		t.Errorf("%d tracks match", n)
	}
	h.p.Set(h.m.Query, "nothing like it")
	h.p.Frame()
	if _, ok := h.p.FindText("No matches"); !ok {
		t.Error("does not say that nothing matches")
	}
}

func TestChooseFolderAndComeBack(t *testing.T) {
	prefs := filepath.Join(t.TempDir(), "vega", "settings.json")
	dir := music(t, "first", "second")
	h := start(t, prefs)
	h.p.SetDialogs(&platform.StubFilePicker{Paths: []string{dir}})
	h.p.Tap("Choose folder")
	h.wait("tracks", func() bool { return len(h.p.Read(h.m.Tracks)) == 2 })
	h.p.Do(func(u ggui.UI) { h.m.PlayTrack(u, filepath.Join(dir, "second.wav")) })
	h.wait("playing", func() bool { return h.status().Playing })
	h.m.player.SetVolume(0.5)
	h.m.player.Seek(time.Second)
	h.p.Close()

	h = start(t, prefs)
	h.wait("the track of last time", func() bool { return h.status().Loaded })
	s := h.status()
	if s.Playing || s.Track.Title != "second" || s.Position != time.Second || s.Volume != 0.5 {
		t.Errorf("came back to %+v", s)
	}
}

func TestSeekSlider(t *testing.T) {
	h := start(t, "", music(t, "first"))
	h.wait("tracks", func() bool { return len(h.p.Read(h.m.Tracks)) == 1 })
	h.p.Key("space")
	h.wait("playing", func() bool { return h.status().Playing })
	h.p.Frame()
	s, ok := h.p.FindRole(ggui.RoleSlider, "Position")
	if !ok {
		t.Fatal("no slider")
	}
	h.p.Click(s.Center())
	h.wait("seek", func() bool {
		d := h.status().Position - time.Second
		return d > -50*time.Millisecond && d < 50*time.Millisecond
	})
}

func TestTroubleIsShown(t *testing.T) {
	dir := music(t)
	if err := os.WriteFile(filepath.Join(dir, "broken.mp3"), []byte("no music"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := start(t, "", dir)
	h.wait("tracks", func() bool { return len(h.p.Read(h.m.Tracks)) == 1 })
	h.p.Key("space")
	h.wait("error", func() bool { return h.status().Err != nil })
	h.p.Frame()
	if _, ok := h.p.FindText(trouble(h.status())); !ok {
		t.Errorf("does not show %q", trouble(h.status()))
	}
}

// TestLooks draws the window with real tags and a cover, to look at.
func TestLooks(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		if out, err := exec.Command("ffmpeg", append([]string{"-loglevel", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run("-f", "lavfi", "-i", "gradients=s=300x300:c0=orange:c1=purple", "-frames:v", "1", filepath.Join(dir, "cover.png"))
	for i, tr := range [][3]string{
		{"Harbor Lights", "The Paper Kites", "Slow Tide"}, {"Low Water", "The Paper Kites", "Slow Tide"},
		{"A Very Long Title That Will Not Fit in Its Column at All", "The Paper Kites", "Slow Tide"},
		{"Glass Garden", "Mira Sol", "Seasons"}, {"First Snow", "Mira Sol", "Seasons"},
	} {
		run("-f", "lavfi", "-i", "sine=duration=5", "-metadata", "title="+tr[0], "-metadata", "artist="+tr[1],
			"-metadata", "album="+tr[2], "-metadata", "track="+string(rune('1'+i)), filepath.Join(dir, string(rune('a'+i))+".flac"))
	}
	h := start(t, "", dir)
	h.wait("tracks", func() bool { return len(h.p.Read(h.m.Tracks)) == 5 })
	h.p.Key("space")
	h.wait("cover", func() bool { return h.status().Playing && h.p.Read(h.m.Cover) != nil })
	h.w.Advance(2 * time.Second)
	h.wait("position", func() bool { return h.status().Position > time.Second })
	h.shoot("playing")
	h2 := start(t, "")
	h2.shoot("empty")
}
