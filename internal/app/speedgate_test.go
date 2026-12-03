package app

// The speed gate must drop a source that is far below what its probe promised,
// otherwise a 20 KB/s mirror holds the install for an hour.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSlowSourceDropped(t *testing.T) {
	if testing.Short() {
		t.Skip("takes about 13s")
	}
	body := make([]byte, 1<<20) // 1 MB of filler, sent in slow drips
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "200000000")
		fl := w.(http.Flusher)
		for i := 0; i < 200; i++ {
			if _, err := w.Write(body[:16<<10]); err != nil {
				return
			}
			fl.Flush()
			time.Sleep(120 * time.Millisecond) // ~133 KB/s
		}
	}))
	defer srv.Close()

	a := &app{dir: t.TempDir()}
	if err := os.MkdirAll(a.toolsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := a.downloadFFmpeg(ffmpegSource{name: "慢源", url: srv.URL + "/ffmpeg.zip"}, 2<<20)
	took := time.Since(start)
	if err == nil {
		t.Fatal("slow source was accepted")
	}
	if !strings.Contains(err.Error(), "比测速慢") {
		t.Fatalf("unexpected error: %v", err)
	}
	if took > 25*time.Second {
		t.Fatalf("gate took %s, want about %s", took, speedGrace)
	}
	if _, statErr := os.Stat(filepath.Join(a.toolsDir(), "ffmpeg.exe")); statErr == nil {
		t.Fatal("partial download produced an ffmpeg.exe")
	}
}
