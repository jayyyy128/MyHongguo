//go:build live

package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestFetchWheelReal checks the python-wheel path: the binary lives under
// binaries/ and must be pulled out and run on its own.
func TestFetchWheelReal(t *testing.T) {
	var src ffmpegSource
	for _, s := range ffmpegSources {
		if s.kind == packWheel {
			src = s
		}
	}
	if src.url == "" {
		t.Skip("no wheel source")
	}
	a := &app{dir: t.TempDir()}
	if err := os.MkdirAll(a.toolsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	p, err := a.downloadFFmpeg(src, 0)
	if err != nil {
		t.Fatalf("downloadFFmpeg(%s): %v", src.name, err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(p, "-version").CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v %s", err, out)
	}
	t.Logf("%s: %.1f MB exe in %s\n%s", src.name, float64(fi.Size())/(1<<20), time.Since(start).Round(time.Second), firstLine(string(out)))
	if filepath.Base(p) != "ffmpeg.exe" {
		t.Fatalf("wrong output name %q", p)
	}
}
