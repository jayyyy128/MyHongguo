// hgprobe checks the Hongguo protocol from this module alone: it lists 发现,
// resolves one episode, and pulls the first 512 KB of it through the
// decrypting proxy, so a broken signature, address envelope or content key
// shows up before the window does.
//
//	go run ./cmd/hgprobe
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"myhongguo/internal/hg"
	"myhongguo/internal/media"
)

var (
	dl    = flag.Bool("dl", false, "download the whole episode")
	ch    = flag.String("ch", "推荐", "discover channel")
	pick  = flag.Int("n", 0, "index of the series in the channel")
	epIdx = flag.Int("ep", 0, "index of the episode in the series")
)

func main() {
	flag.Parse()
	dir, err := configDir()
	if err != nil {
		fail("config dir: %v", err)
	}
	fmt.Println("profile:", dir)

	svc, err := hg.New(hg.Config{
		ProfileDir:              dir,
		Direct:                  true,
		PlaybackConfigURL:       hg.DefaultPlaybackConfigURL,
		PlaybackConfigPublicKey: hg.DefaultPlaybackConfigPublicKey,
	})
	if err != nil {
		fail("hg.New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	page, err := svc.Discover(ctx, *ch, "")
	if err != nil {
		fail("discover: %v", err)
	}
	fmt.Printf("discover: %d items, hasMore=%v\n", len(page.Items), page.HasMore)
	for i, s := range page.Items {
		fmt.Printf("  [%d] %s  cover=%v  status=%s\n", i, s.Title, s.CoverURL != "", s.DisplayStatus())
	}
	if len(page.Items) == 0 {
		fail("discover returned nothing")
	}

	if *pick >= len(page.Items) {
		fail("no item %d in %s", *pick, *ch)
	}
	s := page.Items[*pick]
	eps, err := svc.ListEpisodes(ctx, s.ID)
	if err != nil {
		fail("episodes: %v", err)
	}
	if len(eps) == 0 {
		fail("no episodes for %s", s.Title)
	}
	if *epIdx >= len(eps) {
		fail("no episode %d of %d", *epIdx, len(eps))
	}
	ep := eps[*epIdx]
	fmt.Printf("series: %s  episodes=%d  first=#%d %s\n", s.Title, len(eps), ep.Index, ep.Title)

	pb, err := svc.ResolvePlayback(ctx, ep.ID)
	if err != nil {
		fail("playback: %v", err)
	}
	key, err := hg.DecodeKeyHex(pb.KeyHex)
	if err != nil {
		fail("key: %v", err)
	}
	streams := hg.OrderedStreams(pb, "", false)
	if len(streams) == 0 {
		fail("no streams")
	}
	st := streams[0]
	host := "?"
	if u, err := url.Parse(st.URL); err == nil {
		host = u.Host
	}
	fmt.Printf("playback: protected=%v key=%dB streams=%d codec=%s %dx%d audio=%v duration=%v\n",
		pb.Protected, len(key), len(pb.Streams), st.Codec, st.Width, st.Height, pb.AudioURL != "", pb.Duration.Round(time.Second))
	fmt.Printf("  cdn host: %s  expire: %v\n", host, pb.ExpiresAt.Format(time.RFC3339))
	for i, s2 := range pb.Streams {
		fmt.Printf("  stream[%d] %s %dx%d %d kbps codecs=%s init=%q\n",
			i, hostOnly(s2.URL), s2.Width, s2.Height, s2.Bitrate/1000, s2.Codec, s2.InitRange)
	}
	fmt.Printf("  audio url=%v host=%s init=%q idx=%q\n",
		pb.AudioURL != "", hostOnly(pb.AudioURL), pb.AudioInitRange, pb.AudioIndexRange)

	// Pull the head of the decrypted stream: a real MP4 starts with an ftyp
	// box, which a wrong or missing key does not produce.
	local, closeProxy, err := media.ExposeProxy(ctx, st.URL, media.StreamOptions{Client: svc.MediaClient(), DecryptKey: key}, true)
	if err != nil {
		fail("proxy: %v", err)
	}
	defer closeProxy()

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, local, nil)
	req.Header.Set("Range", "bytes=0-524287")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fail("fetch: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		fail("read: %v", err)
	}
	fmt.Printf("decrypted head: %d bytes, status=%d\n", len(body), resp.StatusCode)
	if len(body) < 16 {
		fail("too few bytes")
	}
	fmt.Printf("  box type at 4: %q\n", string(body[4:8]))
	if string(body[4:8]) != "ftyp" {
		fmt.Println("  warning: not an ftyp head — the stream may be HLS/TS or the key wrong")
	}
	out := filepath.Join(os.TempDir(), "hgprobe-head.mp4")
	if err := os.WriteFile(out, body, 0o644); err != nil {
		fail("write: %v", err)
	}
	fmt.Println("saved:", out)

	if *dl {
		full := filepath.Join(os.TempDir(), "hgprobe-full.mp4")
		start := time.Now()
		n, err := downloadWhole(ctx, local, full)
		if err != nil {
			fail("full download: %v", err)
		}
		fmt.Printf("full download: %.1f MB in %v → %s\n", float64(n)/(1<<20), time.Since(start).Round(time.Second), full)
		data, _ := os.ReadFile(full)
		if len(data) < 1024 {
			fail("downloaded file too small")
		}
		fmt.Printf("  head=%q  has moov=%v  has mdat=%v\n",
			string(data[4:8]), bytesContains(data, []byte("moov")), bytesContains(data, []byte("mdat")))
	}
	fmt.Println("OK")
}

// downloadWhole fetches the whole decrypted episode in one request: the proxy
// answers a request without Range with the entire plaintext file.
func downloadWhole(ctx context.Context, local, path string) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, local, nil)
	if err != nil {
		return 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("status %s", resp.Status)
	}
	f, err := os.Create(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return io.Copy(f, resp.Body)
}

func bytesContains(hay, needle []byte) bool {
	return len(needle) > 0 && len(hay) >= len(needle) && indexOf(hay, needle) >= 0
}

func indexOf(hay, needle []byte) int {
	limit := len(hay) - len(needle) + 1
	for i := 0; i < limit; i++ {
		match := true
		for j := range needle {
			if hay[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// hostOnly is a URL's host, for the log.
func hostOnly(u string) string {
	if u == "" {
		return "-"
	}
	if parsed, err := url.Parse(u); err == nil {
		return parsed.Host
	}
	return "?"
}

func configDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "MyHongguo")
	return dir, os.MkdirAll(dir, 0o755)
}

func fail(format string, args ...any) {
	fmt.Printf("FAIL: "+format+"\n", args...)
	os.Exit(1)
}
