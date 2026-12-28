// Command vega plays the music files on this computer. Run it with ggui
// dev, which rebuilds and restarts it as you edit, and bundle it with ggui
// build.
package main

import (
	"flag"
	"log"
	"path/filepath"

	"github.com/ggstaxx/ggau"
	"github.com/ironpark/ggui"
	_ "github.com/ironpark/ggui/inspect/panel" // the inspector; empty unless built with ggui_inspector, as ggui dev does

	"github.com/abiriadev/vega/internal/app"
	"github.com/abiriadev/vega/internal/decode"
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
	a := ggui.NewApp(ggui.AppConfig{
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
		return app.Mount(eng, decode.Open, prefs, folders, nil)
	})
	if err := a.Run(); err != nil {
		log.Fatal(err)
	}
}
