# Plan

vega plays the music files on this computer. It never uses the network.
It is also a test of [ggau](https://github.com/ggstaxx/ggau): what a real
player needs and ggau lacks is written down below and sent upstream.

## Order of work

1. **Play a folder**: scan it, read tags, list the tracks, play, pause,
   seek, next, previous, volume.
2. **A queue**: go on to the next track without a gap, shuffle, repeat.
3. **The desktop**: MPRIS, for media keys, playerctl and status bars.
4. **Comfort**: search, cover art, remembered folder, volume and track,
   choice of the output device, errors a person can read.
5. **Later**: albums and artists as pages, playlists, an index kept
   between runs, a waveform to seek in, AAC and Opus files.

## Packages

| Package | |
|---|---|
| `internal/library` | finds the files, reads their tags, length and cover |
| `internal/decode` | opens a file as a `ggau.Source` |
| `internal/player` | the queue and what plays; knows nothing of ggui |
| `internal/mpris` | the player on the session's D-Bus |
| `internal/app` | the window |

## Findings
