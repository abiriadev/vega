// Command vega plays the music files on this computer. Run it with ggui
// dev, which rebuilds and restarts it as you edit, and bundle it with ggui
// build.
package main

import (
	"flag"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/ggstaxx/ggau"
	"github.com/godbus/dbus/v5"
	"github.com/ironpark/ggui"
	_ "github.com/ironpark/ggui/inspect/panel" // the inspector; empty unless built with ggui_inspector, as ggui dev does

	"github.com/abiriadev/vega/internal/app"
	"github.com/abiriadev/vega/internal/decode"
	"github.com/abiriadev/vega/internal/library"
	"github.com/abiriadev/vega/internal/mpris"
)

// appID names the app to the system, such as its window class.
const appID = "com.github.abiriadev.vega"

func main() {
	fresh := flag.Bool("fresh", false, "neither read nor keep the settings")
	flag.Usage = func() {
		log.Print("usage: vega [-fresh] [folder...]")
		flag.PrintDefaults()
	}
	flag.Parse()
	var folders []string
	for _, f := range flag.Args() {
		abs, err := filepath.Abs(f)
		if err != nil {
			log.Fatal(err)
		}
		folders = append(folders, abs)
	}
	prefs := app.PrefsPath()
	if *fresh {
		prefs = ""
	}

	eng := ggau.New(ggau.Config{})
	defer eng.Close()
	var a *ggui.App
	a = ggui.NewApp(ggui.AppConfig{
		ID:        appID,
		Title:     "vega",
		Width:     1000,
		Height:    680,
		MinWidth:  720,
		MinHeight: 400,
		Resizable: true,
		// F1 toggles the widget inspector in a ggui dev build.
		Inspector: "f1",
	}, func(ggui.Build) ggui.Widget {
		return app.Mount(eng, decode.Open, prefs, folders, func(b ggui.Build, m *app.Model) {
			offer(b, m, func() { a.Post(a.Quit) })
		})
	})
	if err := a.Run(); err != nil {
		log.Fatal(err)
	}
}

// offer puts the player on the session's D-Bus, where there is one.
func offer(b ggui.Build, m *app.Model, quit func()) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" || runtime.GOOS == "js" {
		return
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		slog.Warn("media keys will not work: no session bus", "err", err)
		return
	}
	art := ""
	if dir, err := os.UserCacheDir(); err == nil {
		art = filepath.Join(dir, "vega")
	}
	s, err := mpris.Serve(conn, m.Player(), mpris.Options{Quit: quit, Cover: library.Cover, ArtDir: art})
	if err != nil {
		slog.Warn("media keys will not work", "err", err)
		conn.Close()
		return
	}
	b.OnCleanup(s.Close)
}
