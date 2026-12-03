//go:build live

package app

// Opt-in checks against the real sources:
//   go test -tags live -run TestProbeOnly -v   (ranking only, a few seconds)
//   go test -tags live -run TestFetchGzReal -v (30 MB download + unpack)
//   go test -tags live -run TestFetchReal -v   (full ranking + download)
// They are excluded from the normal test run because they need the network.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestProbeOnly prints the ranking without downloading anything.
func TestProbeOnly(t *testing.T) {
	a := &app{dir: t.TempDir()}
	start := time.Now()
	probes := a.orderSources()
	took := time.Since(start)
	for _, p := range probes {
		t.Logf("%-28s %6.1f MB  %5.2f MB/s  eta %s",
			p.src.name, float64(p.size)/(1<<20), p.speed/(1<<20), p.eta.Round(time.Second))
	}
	t.Logf("probing all sources took %s", took.Round(100*time.Millisecond))
	if took > 10*time.Second {
		t.Fatalf("probing took %s, too slow", took)
	}
}

// TestFetchGzReal pulls the npmmirror gzipped binary, which is the one that
// should normally win, and checks the build can actually re-encode.
func TestFetchGzReal(t *testing.T) {
	a := &app{dir: t.TempDir()}
	var src ffmpegSource
	for _, s := range ffmpegSources {
		if s.kind == packGz {
			src = s
		}
	}
	if src.url == "" {
		t.Skip("no gz source")
	}
	if err := os.MkdirAll(a.toolsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	p, err := a.downloadFFmpeg(src, 0)
	if err != nil {
		t.Fatalf("downloadFFmpeg: %v", err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(p, "-version").CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v %s", err, out)
	}
	t.Logf("%s: %.1f MB in %s\n%s", src.name, float64(fi.Size())/(1<<20), time.Since(start).Round(time.Second), firstLine(string(out)))
	if !strings.Contains(string(out), "--enable-libx264") {
		t.Logf("warning: no libx264 in this build, the re-encode fallback would fail")
	}
}

// TestFetchReal runs the whole selection and download.
func TestFetchReal(t *testing.T) {
	a := &app{dir: t.TempDir()}
	start := time.Now()
	p, err := a.fetchFFmpeg()
	if err != nil {
		t.Fatalf("fetchFFmpeg: %v", err)
	}
	took := time.Since(start).Round(time.Second)
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if want := filepath.Join(a.toolsDir(), "ffmpeg.exe"); p != want {
		t.Fatalf("path %q, want %q", p, want)
	}
	out, err := exec.Command(p, "-version").CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v %s", err, out)
	}
	t.Logf("ffmpeg %.1f MB downloaded+extracted in %s\n%s", float64(fi.Size())/(1<<20), took, firstLine(string(out)))
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
