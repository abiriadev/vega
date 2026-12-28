package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/abiriadev/vega/internal/player"
)

// Prefs is what is kept between runs, on this computer.
type Prefs struct {
	Folders []string      `json:"folders,omitempty"`
	Volume  *float64      `json:"volume,omitempty"`
	Shuffle bool          `json:"shuffle,omitempty"`
	Repeat  player.Repeat `json:"repeat,omitempty"`
	// Output is the ID of the device to play on, or "" for the system's.
	Output string `json:"output,omitempty"`
	// Track and Position are where the listener left off.
	Track    string        `json:"track,omitempty"`
	Position time.Duration `json:"position,omitempty"`
}

// PrefsPath is where the choices are kept, or "" where the system says no
// place for them.
func PrefsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "vega", "settings.json")
}

// LoadPrefs reads the choices kept in a file. There being none is no error.
func LoadPrefs(path string) (Prefs, error) {
	var p Prefs
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &p)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return p, err
}

// SavePrefs keeps the choices in a file. A crash half way leaves the old
// file whole.
func SavePrefs(path string, p Prefs) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
