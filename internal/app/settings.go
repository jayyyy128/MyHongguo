package app

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// settings is what the user chose and expects to keep: where downloads go, how
// loud the player is, and which plugins are installed.
type settings struct {
	DownloadDir string  `json:"downloadDir"`
	Volume      float64 `json:"volume"`

	// 集数合并 plugin: installed or not, whether the detail page merges by
	// default, how many episodes go into one file, and the ffmpeg it uses.
	MergePlugin bool   `json:"mergePlugin"`
	MergeOn     bool   `json:"mergeOn"`
	MergePer    int    `json:"mergePer"`
	FFmpeg      string `json:"ffmpeg"`
}

func settingsPath(dir string) string {
	return filepath.Join(dir, "settings.json")
}

// loadSettings reads %APPDATA%\MyHongguo\settings.json, filling in defaults
// for anything missing.
func loadSettings(dir string) settings {
	st := settings{Volume: 0.8, MergePer: 5}
	if data, err := os.ReadFile(settingsPath(dir)); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	if st.Volume <= 0 || st.Volume > 1 {
		st.Volume = 0.8
	}
	if st.DownloadDir == "" {
		st.DownloadDir = defaultDownloadDir()
	}
	if st.MergePer < 2 {
		st.MergePer = 5
	}
	return st
}

// saveSettings writes what changed, best effort: a read-only profile folder
// must not stop playback.
func (a *app) saveSettings() {
	data, err := json.MarshalIndent(a.st, "", "  ")
	if err != nil {
		return
	}
	if err := os.WriteFile(settingsPath(a.dir), data, 0o644); err != nil {
		a.logf("save settings: %v", err)
	}
}
