package app

import (
	"archive/zip"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// --- group planning -------------------------------------------------------

func TestPlanGroups(t *testing.T) {
	cases := []struct {
		from, to, per int
		want          []mergeGroup
	}{
		{1, 24, 5, []mergeGroup{{from: 1, to: 5}, {from: 6, to: 10}, {from: 11, to: 15}, {from: 16, to: 20}, {from: 21, to: 24}}},
		{1, 20, 5, []mergeGroup{{from: 1, to: 5}, {from: 6, to: 10}, {from: 11, to: 15}, {from: 16, to: 20}}},
		{1, 1, 5, []mergeGroup{{from: 1, to: 1}}},
		{3, 7, 2, []mergeGroup{{from: 3, to: 4}, {from: 5, to: 6}, {from: 7, to: 7}}},
		{1, 10, 10, []mergeGroup{{from: 1, to: 10}}},
	}
	for _, c := range cases {
		got := planGroups(c.from, c.to, c.per)
		if len(got) != len(c.want) {
			t.Fatalf("planGroups(%d,%d,%d) len=%d want %d (%v)", c.from, c.to, c.per, len(got), len(c.want), got)
		}
		for i := range got {
			if got[i].from != c.want[i].from || got[i].to != c.want[i].to {
				t.Fatalf("planGroups(%d,%d,%d)[%d]=%+v want %+v", c.from, c.to, c.per, i, got[i], c.want[i])
			}
		}
	}
}

// --- concat through the real ffmpeg --------------------------------------

func ffmpegForTest(t *testing.T) string {
	t.Helper()
	a := &app{dir: t.TempDir()}
	if ff := a.findFFmpeg(); ff != "" {
		return ff
	}
	// The plugin's own copy, which the app may have downloaded.
	if dir, err := os.UserConfigDir(); err == nil {
		p := filepath.Join(dir, "MyHongguo", "tools", "ffmpeg.exe")
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	t.Skip("no ffmpeg on this machine")
	return ""
}

func TestConcatWithFFmpeg(t *testing.T) {
	ff := ffmpegForTest(t)
	dir := t.TempDir()

	mk := func(name, color string) string {
		p := filepath.Join(dir, name)
		cmd := exec.Command(ff, "-y", "-v", "error",
			"-f", "lavfi", "-i", "color=c="+color+":s=320x240:d=1:r=25",
			"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
			"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", p)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("make clip %s: %v\n%s", name, err, out)
		}
		return p
	}

	files := []string{mk("a.mp4", "red"), mk("b.mp4", "blue"), mk("c.mp4", "green")}
	outDir := filepath.Join(dir, "合并")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(outDir, "merged.mp4")
	if err := concatWithFFmpeg(ff, files, out); err != nil {
		t.Fatalf("concat: %v", err)
	}

	fi, err := os.Stat(out)
	if err != nil {
		t.Fatalf("stat merged: %v", err)
	}
	if fi.Size() < 1000 {
		t.Fatalf("merged too small: %d bytes", fi.Size())
	}

	// A full decode catches a join that "succeeds" but produces a stream a
	// player cannot follow.
	if b, err := exec.Command(ff, "-v", "error", "-i", out, "-f", "null", "-").CombinedOutput(); err != nil || len(b) > 0 {
		t.Fatalf("decode merged: err=%v out=%s", err, b)
	}

	pb, _ := exec.Command(ff, "-i", out, "-hide_banner").CombinedOutput()
	s := string(pb)
	i := strings.Index(s, "Duration: ")
	if i < 0 || i+20 > len(s) {
		t.Fatalf("no duration in ffmpeg output:\n%s", s)
	}
	if d := s[i+10 : i+20]; !strings.HasPrefix(d, "00:00:03") {
		t.Fatalf("duration %q, want about 3s", d)
	}
}

// --- ffmpeg fetch (download + extract + self-check) ----------------------

func TestDownloadFFmpeg(t *testing.T) {
	ff := ffmpegForTest(t)
	src, err := os.ReadFile(ff)
	if err != nil {
		t.Fatalf("read ffmpeg: %v", err)
	}

	// Mirror-shaped archive: <root>/bin/ffmpeg.exe, built from the real binary
	// so the post-extract `-version` self-check has something to run.
	zipPath := filepath.Join(t.TempDir(), "ffmpeg.zip")
	if err := writeZip(zipPath, map[string][]byte{
		"ffmpeg-7.1-essentials_build/bin/ffmpeg.exe": src,
		"ffmpeg-7.1-essentials_build/README.txt":     []byte("mirror layout"),
	}); err != nil {
		t.Fatalf("build zip: %v", err)
	}
	zbytes, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(zbytes)))
		_, _ = w.Write(zbytes)
	}))
	defer srv.Close()

	a := &app{dir: t.TempDir()}
	if err := os.MkdirAll(a.toolsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := a.downloadFFmpeg(ffmpegSource{name: "测试源", url: srv.URL + "/ffmpeg.zip"}, 0)
	if err != nil {
		t.Fatalf("downloadFFmpeg: %v", err)
	}
	if want := filepath.Join(a.toolsDir(), "ffmpeg.exe"); got != want {
		t.Fatalf("path %q, want %q", got, want)
	}
	fi, err := os.Stat(got)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if fi.Size() != int64(len(src)) {
		t.Fatalf("size %d, want %d", fi.Size(), len(src))
	}
	if err := exec.Command(got, "-version").Run(); err != nil {
		t.Fatalf("extracted binary not runnable: %v", err)
	}
}

func writeZip(path string, entries map[string][]byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write(body); err != nil {
			return err
		}
	}
	return zw.Close()
}
