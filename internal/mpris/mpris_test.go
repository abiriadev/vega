package mpris

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ggstaxx/ggau"
	"github.com/ggstaxx/ggau/ggautest"
	"github.com/godbus/dbus/v5"

	"github.com/abiriadev/vega/internal/library"
	"github.com/abiriadev/vega/internal/player"
)

// bus starts a D-Bus of the test's own, or skips the test on a machine
// without one.
func bus(t *testing.T) (address string) {
	t.Helper()
	conf := filepath.Join(t.TempDir(), "bus.conf")
	err := os.WriteFile(conf, []byte(`<busconfig>
  <type>session</type>
  <listen>unix:tmpdir=/tmp</listen>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("dbus-daemon", "--config-file="+conf, "--nofork", "--print-address")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skip("no dbus-daemon")
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Skipf("dbus-daemon: %v", err)
	}
	return strings.TrimSpace(line)
}

func connect(t *testing.T, address string) *dbus.Conn {
	t.Helper()
	c, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestServer(t *testing.T) {
	address := bus(t)
	w := ggautest.NewWorld()
	eng := w.Engine(ggau.Config{})
	defer eng.Close()
	clip, err := ggau.NewClip(make([]float32, 2*48000), ggau.Format{SampleRate: 48000, Channels: 1})
	if err != nil {
		t.Fatal(err)
	}
	p := player.New(eng, func(string) (ggau.Source, io.Closer, error) { return clip.Source(), io.NopCloser(nil), nil })
	defer p.Close()
	quit := make(chan bool, 1)
	art := t.TempDir()
	s, err := Serve(connect(t, address), p, Options{
		Quit: func() { quit <- true }, ArtDir: art,
		Cover: func(path string) []byte { return []byte("picture of " + path) },
	})
	if err != nil {
		t.Fatal(err)
	}

	client := connect(t, address)
	if err := client.AddMatchSignal(dbus.WithMatchObjectPath(objectPath)); err != nil {
		t.Fatal(err)
	}
	signals := make(chan *dbus.Signal, 100)
	client.Signal(signals)
	obj := client.Object(busName, objectPath)
	call := func(method string, args ...any) {
		t.Helper()
		if err := obj.Call(method, 0, args...).Err; err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	prop := func(name string) any {
		t.Helper()
		v, err := obj.GetProperty(playerIface + "." + name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return v.Value()
	}
	// changed waits for a signal that a property changed.
	changed := func(name string) dbus.Variant {
		t.Helper()
		limit := time.After(3 * time.Second)
		for {
			select {
			case sig := <-signals:
				if sig.Name == propsIface+".PropertiesChanged" {
					if v, ok := sig.Body[1].(map[string]dbus.Variant)[name]; ok {
						return v
					}
				}
			case <-limit:
				t.Fatalf("not told of %s", name)
			}
		}
	}

	if got := prop("PlaybackStatus"); got != "Stopped" {
		t.Errorf("at first: %v", got)
	}
	p.Play([]library.Track{
		{Path: "/m/a b.flac", Title: "A", Artist: "X", Album: "Y", Num: 1, Duration: 2 * time.Second},
		{Path: "/m/c.flac", Title: "C", Duration: 2 * time.Second},
	}, 0)
	m := changed("Metadata").Value().(map[string]dbus.Variant)
	if m["xesam:title"].Value() != "A" || m["mpris:length"].Value() != int64(2000000) || m["xesam:url"].Value() != "file:///m/a%20b.flac" {
		t.Errorf("metadata %v", m)
	}
	file := strings.TrimPrefix(m["mpris:artUrl"].Value().(string), "file://")
	if data, err := os.ReadFile(file); string(data) != "picture of /m/a b.flac" {
		t.Errorf("cover %q, %v", data, err)
	}
	if got := prop("PlaybackStatus"); got != "Playing" {
		t.Errorf("after play: %v", got)
	}

	call(playerIface + ".PlayPause")
	if got := changed("PlaybackStatus").Value(); got != "Paused" {
		t.Errorf("after PlayPause: %v", got)
	}
	call(playerIface+".SetPosition", m["mpris:trackid"].Value(), int64(500000))
	if got := prop("Position"); got != int64(500000) {
		t.Errorf("after SetPosition: %v", got)
	}
	call(playerIface+".SetPosition", dbus.ObjectPath("/another"), int64(900000))
	call(playerIface+".Seek", int64(250000))
	if got := prop("Position"); got != int64(750000) {
		t.Errorf("after Seek: %v", got)
	}
	call(playerIface + ".Next")
	if m := changed("Metadata").Value().(map[string]dbus.Variant); m["xesam:title"].Value() != "C" {
		t.Errorf("after Next: %v", m)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("the old cover is still there")
	}
	for name, v := range map[string]any{"Volume": 0.25, "Shuffle": true, "LoopStatus": "Playlist"} {
		if err := obj.SetProperty(playerIface+"."+name, dbus.MakeVariant(v)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got := prop(name); got != v {
			t.Errorf("%s is %v, want %v", name, got, v)
		}
	}
	if err := obj.SetProperty(playerIface+".LoopStatus", dbus.MakeVariant("Sometimes")); err == nil {
		t.Error("took a bad LoopStatus")
	}
	call(rootIface + ".Quit")
	<-quit
	s.Close()
	if left, _ := os.ReadDir(art); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}
