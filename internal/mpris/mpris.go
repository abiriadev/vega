// Package mpris offers a player on the session's D-Bus as MPRIS 2 describes
// it, for media keys, status bars and lock screens.
//
// https://specifications.freedesktop.org/mpris-spec/latest/
package mpris

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/abiriadev/vega/internal/player"
)

const (
	busName     = "org.mpris.MediaPlayer2.vega"
	objectPath  = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	rootIface   = "org.mpris.MediaPlayer2"
	playerIface = "org.mpris.MediaPlayer2.Player"
	propsIface  = "org.freedesktop.DBus.Properties"
	noTrack     = dbus.ObjectPath("/org/mpris/MediaPlayer2/TrackList/NoTrack")
)

// Options are what a Server needs besides the player.
type Options struct {
	// Quit ends the application.
	Quit func()
	// Cover returns the encoded picture of a file's album, or nil.
	Cover func(path string) []byte
	// ArtDir is where the cover of the current track is put for others to
	// read. Without it there are no covers.
	ArtDir string
}

// Server is a player on the bus.
type Server struct {
	conn *dbus.Conn
	p    *player.Player
	o    Options
	wake chan struct{}
	done chan struct{}
	over sync.WaitGroup

	mu     sync.Mutex
	art    string // file with the cover
	artFor string // path of its track
}

// Serve offers p on a connection, which the Server closes.
func Serve(conn *dbus.Conn, p *player.Player, o Options) (*Server, error) {
	s := &Server{conn: conn, p: p, o: o, wake: make(chan struct{}, 1), done: make(chan struct{})}
	for iface, methods := range map[string]map[string]any{
		rootIface:   {"Raise": s.nothing, "Quit": s.quit},
		propsIface:  {"Get": s.get, "GetAll": s.getAll, "Set": s.set},
		playerIface: s.controls(),
	} {
		if err := conn.ExportMethodTable(methods, objectPath, iface); err != nil {
			return nil, err
		}
	}
	// A second instance has a name of its own.
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err == nil && reply != dbus.RequestNameReplyPrimaryOwner {
		_, err = conn.RequestName(fmt.Sprintf("%s.instance%d", busName, os.Getpid()), dbus.NameFlagDoNotQueue)
	}
	if err != nil {
		return nil, err
	}
	p.OnChange(func() {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	})
	s.over.Go(s.tell)
	return s, nil
}

// Close takes the player off the bus.
func (s *Server) Close() {
	close(s.done)
	s.over.Wait()
	s.conn.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.art != "" {
		os.Remove(s.art)
	}
}

// tell sends what changed, as it changes.
func (s *Server) tell() {
	last, seeks := s.playerProps(), s.p.Status().Seeks
	for {
		select {
		case <-s.done:
			return
		case <-s.wake:
		}
		st := s.p.Status()
		s.fetchArt(st.Track.Path)
		now := s.playerProps()
		changed := map[string]dbus.Variant{}
		for name, v := range now {
			// Clients count on by themselves from Seeked.
			if name != "Position" && !reflect.DeepEqual(v, last[name]) {
				changed[name] = v
			}
		}
		last = now
		if len(changed) > 0 {
			s.conn.Emit(objectPath, propsIface+".PropertiesChanged", playerIface, changed, []string{})
		}
		if st.Seeks != seeks {
			seeks = st.Seeks
			s.conn.Emit(objectPath, playerIface+".Seeked", st.Position.Microseconds())
		}
	}
}

// fetchArt puts the cover of a track in a file.
func (s *Server) fetchArt(path string) {
	if s.o.ArtDir == "" || s.o.Cover == nil || path == "" || path == s.artFor {
		return
	}
	var file string
	if data := s.o.Cover(path); data != nil {
		// Another name for each, or clients show the one they have.
		file = filepath.Join(s.o.ArtDir, fmt.Sprintf("cover-%d-%x", os.Getpid(), hash(path)))
		err := os.MkdirAll(s.o.ArtDir, 0o700)
		if err == nil {
			err = os.WriteFile(file, data, 0o600)
		}
		if err != nil {
			file = ""
		}
	}
	s.mu.Lock()
	old := s.art
	s.art, s.artFor = file, path
	s.mu.Unlock()
	if old != "" && old != file {
		os.Remove(old)
	}
}

func hash(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}

func (s *Server) nothing() *dbus.Error { return nil }

func (s *Server) quit() *dbus.Error {
	if s.o.Quit != nil {
		s.o.Quit()
	}
	return nil
}

func (s *Server) controls() map[string]any {
	do := func(fn func()) func() *dbus.Error {
		return func() *dbus.Error {
			fn()
			return nil
		}
	}
	return map[string]any{
		"Next":      do(s.p.Next),
		"Previous":  do(s.p.Previous),
		"PlayPause": do(s.p.Toggle),
		"Play":      do(func() { s.p.SetPlaying(true) }),
		"Pause":     do(func() { s.p.SetPlaying(false) }),
		"Stop": do(func() {
			s.p.SetPlaying(false)
			s.p.Seek(0)
		}),
		"Seek": func(by int64) *dbus.Error {
			st := s.p.Status()
			to := st.Position + time.Duration(by)*time.Microsecond
			if st.Track.Duration > 0 && to > st.Track.Duration {
				s.p.Next()
				return nil
			}
			s.p.Seek(to)
			return nil
		},
		"SetPosition": func(track dbus.ObjectPath, to int64) *dbus.Error {
			st := s.p.Status()
			d := time.Duration(to) * time.Microsecond
			// The track may have ended since the client looked.
			if st.Loaded && track == trackID(st) && d >= 0 && (st.Track.Duration == 0 || d <= st.Track.Duration) {
				s.p.Seek(d)
			}
			return nil
		},
		"OpenUri": func(string) *dbus.Error {
			return dbus.NewError("org.freedesktop.DBus.Error.NotSupported", []any{"vega plays its own folder"})
		},
	}
}

func trackID(st player.Status) dbus.ObjectPath {
	if !st.Loaded {
		return noTrack
	}
	return dbus.ObjectPath(fmt.Sprintf("/com/github/abiriadev/vega/track/%x", hash(st.Track.Path)))
}

func rootProps() map[string]dbus.Variant {
	return variants(map[string]any{
		"CanQuit":             true,
		"CanRaise":            false,
		"HasTrackList":        false,
		"Identity":            "vega",
		"DesktopEntry":        "com.github.abiriadev.vega",
		"SupportedUriSchemes": []string{},
		"SupportedMimeTypes":  []string{},
	})
}

var loops = map[player.Repeat]string{
	player.RepeatOff: "None", player.RepeatOne: "Track", player.RepeatAll: "Playlist",
}

func (s *Server) playerProps() map[string]dbus.Variant {
	st := s.p.Status()
	status := "Stopped"
	switch {
	case st.Playing:
		status = "Playing"
	case st.Loaded:
		status = "Paused"
	}
	return variants(map[string]any{
		"PlaybackStatus": status,
		"LoopStatus":     loops[st.Repeat],
		"Rate":           1.0,
		"MinimumRate":    1.0,
		"MaximumRate":    1.0,
		"Shuffle":        st.Shuffle,
		"Metadata":       s.metadata(st),
		"Volume":         st.Volume,
		"Position":       st.Position.Microseconds(),
		"CanGoNext":      st.HasNext,
		"CanGoPrevious":  st.Loaded,
		"CanPlay":        st.Loaded,
		"CanPause":       st.Loaded,
		"CanSeek":        st.Loaded,
		"CanControl":     true,
	})
}

func (s *Server) metadata(st player.Status) map[string]dbus.Variant {
	m := map[string]any{"mpris:trackid": trackID(st)}
	if !st.Loaded {
		return variants(m)
	}
	t := st.Track
	m["xesam:title"] = t.Title
	m["xesam:url"] = fileURL(t.Path)
	if t.Duration > 0 {
		m["mpris:length"] = t.Duration.Microseconds()
	}
	if t.Artist != "" {
		m["xesam:artist"] = []string{t.Artist}
	}
	if t.Album != "" {
		m["xesam:album"] = t.Album
	}
	if by := cmp.Or(t.AlbumArtist, t.Artist); by != "" {
		m["xesam:albumArtist"] = []string{by}
	}
	if t.Num > 0 {
		m["xesam:trackNumber"] = int32(t.Num)
	}
	if t.Disc > 0 {
		m["xesam:discNumber"] = int32(t.Disc)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.art != "" && s.artFor == t.Path {
		m["mpris:artUrl"] = fileURL(s.art)
	}
	return variants(m)
}

func fileURL(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }

func variants(m map[string]any) map[string]dbus.Variant {
	out := make(map[string]dbus.Variant, len(m))
	for k, v := range m {
		out[k] = dbus.MakeVariant(v)
	}
	return out
}

func (s *Server) getAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	switch iface {
	case rootIface:
		return rootProps(), nil
	case playerIface:
		return s.playerProps(), nil
	}
	return map[string]dbus.Variant{}, nil
}

func (s *Server) get(iface, name string) (dbus.Variant, *dbus.Error) {
	props, _ := s.getAll(iface)
	if v, ok := props[name]; ok {
		return v, nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{"no property " + name})
}

func (s *Server) set(iface, name string, v dbus.Variant) *dbus.Error {
	invalid := dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"bad value for " + name})
	if iface != playerIface {
		return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{name + " cannot be set"})
	}
	switch name {
	case "Volume":
		f, ok := v.Value().(float64)
		if !ok {
			return invalid
		}
		s.p.SetVolume(f)
	case "Shuffle":
		on, ok := v.Value().(bool)
		if !ok {
			return invalid
		}
		s.p.SetShuffle(on)
	case "LoopStatus":
		for r, loop := range loops {
			if loop == v.Value() {
				s.p.SetRepeat(r)
				return nil
			}
		}
		return invalid
	case "Rate": // only 1 is offered
	default:
		return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{name + " cannot be set"})
	}
	return nil
}
