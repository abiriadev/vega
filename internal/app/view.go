package app

import (
	"fmt"
	"strconv"
	"time"

	"github.com/ggstaxx/ggau"
	"github.com/ironpark/ggfx"
	"github.com/ironpark/ggui"
	"github.com/ironpark/ggui/icons/lucide"
	"github.com/ironpark/ggui/ui"
	"github.com/ironpark/ggui/ui/icons"
	"github.com/ironpark/ggui/ui/theme"
	"github.com/ironpark/ggui/widget"

	"github.com/abiriadev/vega/internal/library"
	"github.com/abiriadev/vega/internal/player"
)

const (
	rowHeight   = 36
	coverSide   = 56
	numberWidth = 32
	timeWidth   = 56
	// doubleClick is how soon a second click on a row plays it.
	doubleClick = 400 * time.Millisecond
)

// Mount is the whole player as one widget. folders, if there are any, are
// shown instead of the kept ones; prefs is the settings file, or "" to keep
// nothing. setup, if not nil, sees the model before it starts.
func Mount(eng *ggau.Engine, open player.Open, prefs string, folders []string, setup func(ggui.Build, *Model)) ggui.Widget {
	return ggui.Component(func(b ggui.Build) ggui.Widget {
		m := NewModel(b.Port(), eng, open, prefs)
		b.OnCleanup(m.Close)
		if setup != nil {
			setup(b, m)
		}
		h := ggui.CurrentHost()
		act := func(chord string, fn ggui.Action) {
			h.Shortcut(chord, func() { ggui.RunAction(fn) })
		}
		act("space", m.Toggle)
		act("cmd+right", m.Next)
		act("cmd+left", m.Previous)
		act("up", func(u ggui.UI) { m.Select(u, -1) })
		act("down", func(u ggui.UI) { m.Select(u, 1) })
		act("enter", func(u ggui.UI) { m.PlayTrack(u, u.Peek(m.Selected)) })
		act("cmd+o", m.ChooseFolder)
		act("cmd+r", m.Rescan)
		act("left", func(ggui.UI) { m.Skip(-5 * time.Second) })
		act("right", func(ggui.UI) { m.Skip(5 * time.Second) })
		b.OnCleanup(h.OnDrop(func(ev ggui.DropEvent) {
			var dirs []string
			for _, f := range ev.Files {
				if f.Dir && f.Path != "" {
					dirs = append(dirs, f.Path)
				}
			}
			if len(dirs) > 0 {
				ggui.RunAction(func(u ggui.UI) { m.SetFolders(u, dirs) })
			}
		}))
		ggui.RunAction(func(u ggui.UI) { m.Start(u, folders) })
		look := ggui.Map(ggui.SystemDark(), func(dark bool) *theme.Theme {
			return theme.Preset{Base: theme.BaseZinc, Accent: theme.AccentIndigo}.For(dark)
		})
		return theme.Provide(look, Root(m))
	})
}

// Root is the window's content.
func Root(m *Model) ggui.Widget {
	return widget.Column(
		header(m),
		ui.Divider(),
		widget.Expanded(content(m)),
		notice(m),
		ui.Divider(),
		playerBar(m),
	).Stretch()
}

func iconButton(icon *icons.Glyph, name string, fn ggui.Action) *ui.ButtonWidget {
	return ui.ButtonWith(icon.Icon().Size(18), fn).Ghost().Size(ui.ButtonIcon).Name(name)
}

// pressed is the look of a button that stays on.
func pressed(on bool) *ui.ButtonVariant {
	if on {
		return ui.ButtonSecondary
	}
	return ui.ButtonGhost
}

func header(m *Model) ggui.Widget {
	info := ggui.Combine3(m.Scan, m.Shown, m.Folders, func(p Progress, shown []library.Track, folders []string) string {
		switch {
		case p.Running && p.Total > 0:
			return fmt.Sprintf("Reading %d of %d...", p.Done, p.Total)
		case p.Running:
			return "Looking for music..."
		case len(folders) == 0:
			return ""
		case len(shown) == 1:
			return "1 track in " + folderNames(folders)
		}
		return fmt.Sprintf("%d tracks in %s", len(shown), folderNames(folders))
	})
	return widget.Padding(widget.Row(
		widget.Box(ui.TextField(m.Query).Placeholder("Search").Name("Search")).Width(280),
		widget.Spacer(),
		widget.Shrinkable(ui.CaptionOf(info).NoWrap().Ellipsis()),
		ui.Tooltip(iconButton(lucide.RefreshCw, "Rescan", m.Rescan), "Read the folder again"),
		ui.Tooltip(iconButton(lucide.FolderOpen, "Open folder", m.ChooseFolder), "Choose the music folder"),
	).Gap(8), 8, 12)
}

// content is the list of tracks, or what to do without one.
func content(m *Model) ggui.Widget {
	type kind int
	const (
		list kind = iota
		reading
		nothing
		noMatch
		noFolder
	)
	what := ggui.Combine4(m.Shown, m.Tracks, m.Folders, m.Scan, func(shown, all []library.Track, folders []string, p Progress) kind {
		switch {
		case len(shown) > 0:
			return list
		case len(all) > 0:
			return noMatch
		case p.Running:
			return reading
		case len(folders) == 0:
			return noFolder
		}
		return nothing
	})
	return ggui.View(what, func(k kind) ggui.Widget {
		switch k {
		case reading:
			return widget.Center(ui.Spinner().Name("Looking for music"))
		case noMatch:
			return widget.Center(ui.EmptyState("No matches", "No track has all of these words."))
		case nothing:
			return widget.Center(ui.EmptyState("No music here", "vega plays MP3, FLAC, Ogg Vorbis and WAV files.").
				Action(ui.Button("Choose another folder", m.ChooseFolder)))
		case noFolder:
			return widget.Center(ui.EmptyState("Where is your music?", "Choose a folder, or drop one here.").
				Action(ui.Button("Choose folder", m.ChooseFolder)))
		}
		return trackList(m)
	})
}

func trackList(m *Model) ggui.Widget {
	head := func(s string) *widget.TextWidget { return ui.Caption(s).NoWrap() }
	playing := ggui.Map(m.Status, func(s player.Status) string { return s.Track.Path })
	rows := widget.VirtualList(m.Shown, func(t library.Track) string { return t.Path },
		func(_ ggui.Build, path string, t ggui.Source[library.Track]) ggui.Widget {
			return trackRow(m, playing, path, t)
		}).ItemExtent(rowHeight).Stretch()
	m.showRow = func(path string) { rows.ScrollToKey(path) }
	return widget.Column(
		widget.Padding(trackColumns(
			widget.Align(head("#")).Right(), head("Title"), head("Artist"), head("Album"), widget.Align(head("Time")).Right(),
		), 6, 20),
		ui.Divider(),
		widget.Expanded(widget.Scroll(widget.Padding(rows, 4, 8)).Key("tracks")),
	).Stretch()
}

// trackColumns lays out one line of the list.
func trackColumns(num, title, artist, album, length ggui.Widget) ggui.Widget {
	return widget.Row(
		widget.Box(num).Width(numberWidth),
		widget.Flex(title, 4),
		widget.Flex(artist, 3),
		widget.Flex(album, 3),
		widget.Box(length).Width(timeWidth),
	).Gap(16)
}

func trackRow(m *Model, playing ggui.Source[string], path string, t ggui.Source[library.Track]) ggui.Widget {
	text := func(get func(library.Track) string) *widget.TextWidget {
		return widget.TextOf(ggui.Map(t, get)).NoWrap().Ellipsis()
	}
	current := ggui.Map(playing, func(p string) bool { return p == path })
	number := ggui.If(current, func() ggui.Widget {
		return lucide.Volume2.Icon().Size(14)
	}).Else(func() ggui.Widget {
		return text(func(t library.Track) string {
			if t.Num == 0 {
				return ""
			}
			return strconv.Itoa(t.Num)
		}).Color(theme.MutedFg)
	})
	title := text(func(t library.Track) string { return t.Title })
	row := widget.Center(widget.Padding(trackColumns(
		widget.Align(number).Right(),
		title,
		text(func(t library.Track) string { return t.Artist }).Color(theme.MutedFg),
		text(func(t library.Track) string { return t.Album }).Color(theme.MutedFg),
		widget.Align(text(func(t library.Track) string { return clock(t.Duration) }).Color(theme.MutedFg)).Right(),
	), 0, 12))
	hover := ggui.State(false)
	fill := ggui.Combine3(m.Selected, playing, hover, func(sel, playing string, hover bool) float64 {
		switch path {
		case sel:
			return 1
		case playing:
			return 0.7
		}
		if hover {
			return 0.4
		}
		return 0
	})
	back := widget.Opacity(widget.EmptyBox().Radius(6).Fill(theme.Accent), 0).BindOpacity(fill)
	var last time.Time
	tap := widget.Pointer(widget.Stack(row).Under(back)).
		OnHover(func(on bool) { ggui.RunAction(func(u ggui.UI) { u.Set(hover, on) }) }).
		OnTap(func(u ggui.UI) {
			now := time.Now()
			if now.Sub(last) < doubleClick {
				last = time.Time{}
				m.PlayTrack(u, path)
				return
			}
			last = now
			u.Set(m.Selected, path)
		})
	return ui.ContextMenuFunc(tap, func() []ui.MenuEntry {
		return []ui.MenuEntry{
			ui.MenuItem("Play", func(u ggui.UI) { m.PlayTrack(u, path) }),
			ui.MenuItem("Show in folder", func(ggui.UI) { m.Reveal(path) }),
		}
	}).BindName(ggui.Map(t, func(t library.Track) string {
		if t.Artist == "" {
			return t.Title
		}
		return t.Title + ", " + t.Artist
	}))
}

// notice says what is wrong, while something is.
func notice(m *Model) ggui.Widget {
	text := ggui.Map(m.Status, trouble)
	return ggui.If(ggui.Map(text, func(s string) bool { return s != "" }), func() ggui.Widget {
		return widget.Padding(widget.TextOf(text).Color(theme.Destructive), 8, 16)
	})
}

func playerBar(m *Model) ggui.Widget {
	loaded := ggui.Map(m.Status, func(s player.Status) bool { return s.Loaded })
	idle := ggui.Not(loaded)
	field := func(get func(player.Status) string) *widget.TextWidget {
		return widget.TextOf(ggui.Map(m.Status, get)).NoWrap().Ellipsis()
	}

	track := widget.Row(
		coverView(m),
		widget.Expanded(widget.Column(
			field(func(s player.Status) string { return s.Track.Title }).Weight(ggui.WeightBold),
			field(func(s player.Status) string { return s.Track.Artist }).Color(theme.MutedFg),
		).Gap(2)),
	).Gap(12)

	playing := ggui.Map(m.Status, func(s player.Status) bool { return s.Playing })
	play := ggui.View(playing, func(on bool) ggui.Widget {
		icon, name := lucide.Play, "Play"
		if on {
			icon, name = lucide.Pause, "Pause"
		}
		return ui.ButtonWith(icon.Icon().Size(20), m.Toggle).Size(ui.ButtonIconLarge).Radius(20).Name(name).Key("play")
	})
	shuffle := ggui.Map(m.Status, func(s player.Status) bool { return s.Shuffle })
	repeat := ggui.Map(m.Status, func(s player.Status) player.Repeat { return s.Repeat })
	repeatButton := ggui.View(repeat, func(r player.Repeat) ggui.Widget {
		icon, name := lucide.Repeat, "Repeat"
		if r == player.RepeatOne {
			icon, name = lucide.Repeat1, "Repeat one"
		}
		return iconButton(icon, name, m.CycleRepeat).Variant(pressed(r != player.RepeatOff && r != "")).Key("repeat")
	})
	next := ggui.Map(m.Status, func(s player.Status) bool { return !s.HasNext })
	buttons := widget.Row(
		iconButton(lucide.Shuffle, "Shuffle", m.ToggleShuffle).BindSelected(shuffle).BindVariant(ggui.Map(shuffle, pressed)),
		iconButton(lucide.SkipBack, "Previous", m.Previous).BindDisabled(idle),
		play,
		iconButton(lucide.SkipForward, "Next", m.Next).BindDisabled(next),
		repeatButton,
	).Gap(4)

	at := ggui.Combine(m.Status, m.Seek, func(s player.Status, part float64) string {
		if m.seeking {
			return clock(time.Duration(part * float64(s.Track.Duration)))
		}
		return clock(s.Position)
	})
	total := field(func(s player.Status) string { return clock(s.Track.Duration) })
	seek := widget.Row(
		widget.Box(widget.Align(widget.TextOf(at).NoWrap().Color(theme.MutedFg).Size(12)).Right()).Width(44),
		widget.Expanded(ui.Slider(m.Seek, 0, 1).Step(0).Name("Position").BindDisabled(idle).OnChange(m.drag).OnCommit(m.drop)),
		widget.Box(total.Color(theme.MutedFg).Size(12)).Width(44),
	).Gap(8)

	volume := widget.Row(
		outputMenu(m),
		lucide.Volume2.Icon().Size(16),
		widget.Box(ui.Slider(m.Volume, 0, 1).Step(0.01).Name("Volume").OnChange(m.player.SetVolume)).Width(110),
	).Gap(8).Justify(widget.JustifyEnd)

	return widget.Padding(widget.Row(
		widget.Flex(track, 3),
		widget.Flex(widget.Column(widget.Center(buttons), seek).Gap(2).Stretch(), 5),
		widget.Flex(volume, 3),
	).Gap(24), 10, 16)
}

func coverView(m *Model) ggui.Widget {
	return ggui.View(m.Cover, func(img *ggfx.Image) ggui.Widget {
		if img == nil {
			return widget.Box(widget.Center(lucide.Disc3.Icon().Size(24))).
				Size(coverSide, coverSide).Radius(6).Fill(theme.Muted)
		}
		return widget.ClipRoundRect(widget.Image(img).Size(coverSide, coverSide).Fit(ggui.FitCover), 6)
	})
}

// outputMenu chooses the device to play on.
func outputMenu(m *Model) ggui.Widget {
	return ggui.View(m.Outputs, func(devices []ggau.Device) ggui.Widget {
		sel := ggui.Bind(func(r ggui.Read) string { return r.Get(m.Output) }, m.SetOutput)
		entries := []ui.MenuEntry{ui.MenuLabel("Play on"), ui.MenuRadio("System default", sel, "")}
		for _, d := range devices {
			entries = append(entries, ui.MenuRadio(d.Name, sel, d.ID))
		}
		menu := ui.MenuWith(lucide.Speaker.Icon().Size(18), entries...).Name("Output device")
		menu.Trigger().Ghost().Size(ui.ButtonIcon)
		return menu
	})
}

// clock is a length of time as 3:07 or 1:02:03, or "" for none.
func clock(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	if h := s / 3600; h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
