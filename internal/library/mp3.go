package library

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"time"
)

var (
	mp3Rates      = [3]int{44100, 48000, 32000} // of MPEG 1
	mp3BitratesV1 = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mp3BitratesV2 = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
)

// mp3Frame is what the header of a layer 3 frame says.
type mp3Frame struct {
	rate, bitrate int
	samples       int // in one frame
	side          int // bytes between the header and a Xing tag
}

func parseMP3Frame(h []byte) (f mp3Frame, ok bool) {
	if len(h) < 4 || h[0] != 0xff || h[1]&0xe0 != 0xe0 || h[1]>>1&3 != 1 {
		return f, false
	}
	version, rate, bitrate := h[1]>>3&3, h[2]>>2&3, h[2]>>4
	if version == 1 || rate == 3 {
		return f, false
	}
	mono := h[3]>>6 == 3
	f.rate = mp3Rates[rate]
	if version == 3 {
		f.bitrate, f.samples, f.side = mp3BitratesV1[bitrate], 1152, 32
		if mono {
			f.side = 17
		}
	} else {
		f.bitrate, f.samples, f.side = mp3BitratesV2[bitrate], 576, 17
		if mono {
			f.side = 9
		}
		f.rate /= 2
		if version == 0 {
			f.rate /= 2
		}
	}
	return f, f.bitrate > 0
}

// mp3Length reads the length from the first frame: its Xing or VBRI tag if
// it has one, and otherwise its bitrate.
func mp3Length(path string) time.Duration {
	file, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return 0
	}
	var start int64
	var id3 [10]byte
	if _, err := io.ReadFull(file, id3[:]); err != nil {
		return 0
	}
	if string(id3[:3]) == "ID3" {
		start = 10 + int64(id3[6]&0x7f)<<21 | int64(id3[7]&0x7f)<<14 | int64(id3[8]&0x7f)<<7 | int64(id3[9]&0x7f)
	}
	buf := make([]byte, 16<<10)
	n, _ := file.ReadAt(buf, start)
	buf = buf[:n]
	for i := range max(len(buf)-4, 0) {
		f, ok := parseMP3Frame(buf[i:])
		if !ok {
			continue
		}
		if size := f.samples / 8 * f.bitrate * 1000 / f.rate; i+size+5 < len(buf) {
			// A second frame has to follow, or it was no header.
			if _, ok := parseMP3Frame(buf[i+size:]); !ok {
				if _, ok := parseMP3Frame(buf[i+size+1:]); !ok {
					continue
				}
			}
		}
		frames := func(at, field int) time.Duration {
			if at+field+4 > len(buf) {
				return 0
			}
			count := binary.BigEndian.Uint32(buf[at+field:])
			return time.Duration(float64(count) * float64(f.samples) / float64(f.rate) * float64(time.Second))
		}
		xing := i + 4 + f.side
		if xing+12 <= len(buf) && (bytes.Equal(buf[xing:xing+4], []byte("Xing")) || bytes.Equal(buf[xing:xing+4], []byte("Info"))) && buf[xing+7]&1 != 0 {
			return frames(xing, 8)
		}
		if vbri := i + 36; vbri+18 <= len(buf) && bytes.Equal(buf[vbri:vbri+4], []byte("VBRI")) {
			return frames(vbri, 14)
		}
		audio := st.Size() - start - int64(i)
		return time.Duration(float64(audio) * 8 / float64(f.bitrate*1000) * float64(time.Second))
	}
	return 0
}
