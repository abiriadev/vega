<div align="center">

# vega

**A player for the music files on your computer, built on [ggui](https://github.com/ironpark/ggui) and [ggau](https://github.com/ggstaxx/ggau).**

No network, no account, no cgo: one binary that reads a folder and plays it.

</div>

## What works

- **Your folder**: MP3, FLAC, Ogg Vorbis and WAV files with their tags and covers, and search.
- **No gaps** between tracks of one sample rate, which an album has.
- Shuffle, repeat, seeking, volume, and a choice of the output device.
- **Media keys**, `playerctl`, status bars and lock screens, through MPRIS.
- **Remembers** the folder, the volume, the track and where in it you were.

What comes next is in [docs/plan.md](docs/plan.md).

## Try it

You need [Nix](https://nixos.org/) with flakes; the dev shell brings Go and the `ggui` command.

```sh
nix develop
go run . ~/Music   # or without a folder, and choose one in the window
ggui dev           # rebuilt and restarted as you edit
```

| Key | |
|---|---|
| Space | play or pause |
| Left, Right | 5 seconds back or on |
| Ctrl+Left, Ctrl+Right | previous or next track |
| Up, Down, Enter | choose a track and play it |
| Ctrl+O, Ctrl+R | choose the folder, read it again |

On Hyprland, bind the media keys to `playerctl`:

```
bindl = , XF86AudioPlay, exec, playerctl play-pause
bindl = , XF86AudioNext, exec, playerctl next
bindl = , XF86AudioPrev, exec, playerctl previous
```

## Tests

```sh
go test ./...      # in `nix develop .#headless` on a machine with no display
staticcheck ./...
```

## License

[MIT](LICENSE)
