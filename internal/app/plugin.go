package app

// The 集数合并 plugin: it is not part of the app until the user installs it
// from the plugins page, and what it needs — ffmpeg — is fetched the first time
// it is switched on, so a bare install stays small.
//
// Layout of what it keeps:
//
//	%APPDATA%\MyHongguo\tools\ffmpeg.exe      downloaded when missing
//	<下载目录>\<剧名>\合并\<剧名> 第01-05集.mp4   merged output, next to the parts
//
// The parts are never deleted: merging is additive, and a wrong group size is
// a rerun away.

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ffmpegSource is one place the plugin can fetch a build from. Every source
// here answers from inside mainland China: no VPN, no GitHub proxy, no foreign
// host that a normal connection cannot reach. They carry different builds
// (30 MB gz, 37 MB wheel, 6.1 / 6.0 / 9.0), so all of them are probed and the
// shortest download wins.
type ffmpegSource struct {
	name string
	url  string
	kind ffmpegPackKind
}

type ffmpegPackKind int

const (
	packZip   ffmpegPackKind = iota // build archive with */bin/ffmpeg.exe inside
	packGz                          // one gzipped ffmpeg.exe
	packWheel                       // python wheel with binaries/ffmpeg-*.exe inside
)

var ffmpegSources = []ffmpegSource{
	{"华为云 PyPI · ffmpeg 9.0 · 37 MB", "https://repo.huaweicloud.com/repository/pypi/packages/d9/07/73b19acba7237928a8199c5526d9370b842bf51db457c4cbe835d7d2b9cd/imageio_ffmpeg-0.8.2-py3-none-win_amd64.whl", packWheel},
	{"npmmirror · ffmpeg 6.1 · 30 MB", "https://registry.npmmirror.com/-/binary/ffmpeg-static/b6.1.1/ffmpeg-win32-x64.gz", packGz},
	{"npmmirror · ffmpeg 6.0 · 29 MB", "https://registry.npmmirror.com/-/binary/ffmpeg-static/b6.0/ffmpeg-win32-x64.gz", packGz},
	{"清华 PyPI · ffmpeg 9.0 · 37 MB", "https://pypi.tuna.tsinghua.edu.cn/packages/d9/07/73b19acba7237928a8199c5526d9370b842bf51db457c4cbe835d7d2b9cd/imageio_ffmpeg-0.8.2-py3-none-win_amd64.whl", packWheel},
	{"阿里云 PyPI · ffmpeg 9.0 · 37 MB", "https://mirrors.aliyun.com/pypi/packages/d9/07/73b19acba7237928a8199c5526d9370b842bf51db457c4cbe835d7d2b9cd/imageio_ffmpeg-0.8.2-py3-none-win_amd64.whl", packWheel},
}

// Probing must not cost the user time: every source is measured at the same
// time, a probe that has not produced a usable sample within probeTimeout is
// simply ranked last, and anything under minUsefulSpeed is not worth starting.
const (
	probeBytes     = 2 << 20
	probeTimeout   = 4 * time.Second
	minUsefulSpeed = 800 << 10 // bytes/s
	// During a transfer, it has to hold this share of its probe, never below
	// the absolute floor, or the next source takes over.
	probeShare = 0.4
	speedFloor = 400 << 10
	speedGrace = 8 * time.Second
)

// ffmpegProbe is what a source looks like before committing to it.
type ffmpegProbe struct {
	src   ffmpegSource
	size  int64   // bytes, -1 when the server would not say
	speed float64 // bytes per second, 0 when the probe failed
	eta   time.Duration
}

// probeFFmpeg asks for the size and times a short range: a HEAD plus two
// megabytes, both capped at probeTimeout, is all a ranking needs.
func (a *app) probeFFmpeg(src ffmpegSource) ffmpegProbe {
	p := ffmpegProbe{src: src, size: -1}
	client := &http.Client{Timeout: probeTimeout}

	if req, err := http.NewRequest(http.MethodHead, src.url, nil); err == nil {
		req.Header.Set("User-Agent", "MyHongguo/0.1")
		if resp, err := client.Do(req); err == nil {
			p.size = resp.ContentLength
			resp.Body.Close()
		}
	}

	if req, err := http.NewRequest(http.MethodGet, src.url, nil); err == nil {
		req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", probeBytes-1))
		req.Header.Set("User-Agent", "MyHongguo/0.1")
		start := time.Now()
		if resp, err := client.Do(req); err == nil {
			n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, probeBytes))
			resp.Body.Close()
			if el := time.Since(start).Seconds(); el > 0.3 && n > 1<<17 {
				p.speed = float64(n) / el
			}
		}
	}

	if p.speed > 0 && p.size > 0 {
		p.eta = time.Duration(float64(p.size)/p.speed) * time.Second
	}
	return p
}

// orderSources probes every source at once and puts the shortest download
// first, so the whole ranking costs about probeTimeout at worst.
func (a *app) orderSources() []ffmpegProbe {
	out := make([]ffmpegProbe, len(ffmpegSources))
	var wg sync.WaitGroup
	for i, src := range ffmpegSources {
		wg.Add(1)
		go func(i int, src ffmpegSource) {
			defer wg.Done()
			out[i] = a.probeFFmpeg(src)
		}(i, src)
	}
	wg.Wait()

	for _, p := range out {
		if p.size > 0 {
			a.logf("ffmpeg probe %s: %.1f MB, %.2f MB/s, eta %s",
				p.src.name, float64(p.size)/(1<<20), p.speed/(1<<20), p.eta.Round(time.Second))
		} else {
			a.logf("ffmpeg probe %s: size unknown, %.2f MB/s", p.src.name, p.speed/(1<<20))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		// A source whose speed could not be measured goes last.
		if out[i].eta == 0 || out[j].eta == 0 {
			return out[i].eta != 0 && out[j].eta == 0
		}
		return out[i].eta < out[j].eta
	})
	if len(out) > 0 {
		a.post(func() {
			a.ffNote = fmt.Sprintf("测速最快：%s（%.1f MB/s）", out[0].src.name, out[0].speed/(1<<20))
		})
	}
	return out
}

// toolsDir is where the plugin keeps what it downloaded.
func (a *app) toolsDir() string { return filepath.Join(a.dir, "tools") }

// findFFmpeg looks for ffmpeg without downloading anything: what settings
// remember, then PATH, then the usual hand-installed spots.
func (a *app) findFFmpeg() string {
	if p := a.st.FFmpeg; p != "" {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("ffmpeg.exe"); err == nil {
		return p
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	local := filepath.Join(a.toolsDir(), "ffmpeg.exe")
	if fi, err := os.Stat(local); err == nil && !fi.IsDir() {
		return local
	}
	for _, p := range []string{
		`C:\ffmpeg\bin\ffmpeg.exe`,
		`C:\Program Files\ffmpeg\bin\ffmpeg.exe`,
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WinGet", "Links", "ffmpeg.exe"),
	} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

// installMergePlugin turns the plugin on. ffmpeg is checked first and fetched
// in the background when it is missing: the plugin is usable the moment the
// download lands, and the page shows how far it has got.
func (a *app) installMergePlugin() {
	if a.st.MergePlugin {
		return
	}
	a.st.MergePlugin = true
	if a.st.MergePer < 2 {
		a.st.MergePer = 5
	}
	a.saveSettings()
	a.logf("plugin install 集数合并")
	a.setStatus("已安装插件：集数合并")

	if p := a.findFFmpeg(); p != "" {
		a.st.FFmpeg = p
		a.saveSettings()
		a.ffNote = ""
		a.logf("ffmpeg found at %s", p)
		return
	}
	a.startFFmpegInstall()
}

// uninstallMergePlugin only forgets the switch; the downloaded ffmpeg and any
// merged files stay where they are.
func (a *app) uninstallMergePlugin() {
	a.st.MergePlugin = false
	a.st.MergeOn = false
	a.saveSettings()
	a.logf("plugin uninstall 集数合并")
	a.setStatus("已卸载插件：集数合并（已合并的文件保留）")
}

// startFFmpegInstall downloads and unpacks ffmpeg in the background.
func (a *app) startFFmpegInstall() {
	if a.ffBusy.Load() {
		return
	}
	a.ffBusy.Store(true)
	a.ffTotal.Store(0)
	a.ffDone.Store(0)
	a.ffNote = "正在准备下载 ffmpeg"
	a.setStatus("正在下载 ffmpeg…")
	go func() {
		defer a.ffBusy.Store(false)
		path, err := a.fetchFFmpeg()
		a.post(func() {
			if err != nil {
				a.ffNote = "ffmpeg 安装失败：" + err.Error()
				a.logf("ffmpeg install: %v", err)
				a.setStatus("ffmpeg 安装失败，可在插件页重试")
				return
			}
			a.st.FFmpeg = path
			a.saveSettings()
			a.ffNote = ""
			a.logf("ffmpeg installed at %s", path)
			a.setStatus("ffmpeg 已就绪，可以按集数合并了")
		})
	}()
}

// fetchFFmpeg probes the sources, then downloads from the one that should
// finish first. A transfer that falls well behind its own probe is abandoned and
// the next source takes over; if every source fails, the best one is retried
// without the speed gate, because a slow download still beats no ffmpeg.
func (a *app) fetchFFmpeg() (string, error) {
	var lastErr error
	probes := a.orderSources()
	if len(probes) > 0 {
		a.logf("ffmpeg picks %s (eta %s)", probes[0].src.name, probes[0].eta.Round(time.Second))
	}
	tryOne := func(src ffmpegSource, minSpeed float64) (string, error) {
		a.ffDone.Store(0)
		a.ffTotal.Store(0)
		name := src.name
		a.post(func() { a.ffNote = "正在从 " + name + " 下载" })
		a.logf("ffmpeg source %s: %s", src.name, src.url)
		start := time.Now()
		path, err := a.downloadFFmpeg(src, minSpeed)
		if err == nil {
			a.logf("ffmpeg from %s ok in %s", src.name, time.Since(start).Round(time.Second))
			return path, nil
		}
		a.logf("ffmpeg source %s failed after %s: %v", src.name, time.Since(start).Round(time.Second), err)
		a.post(func() { a.ffNote = src.name + " 失败：" + shortErr(err) + "，换下一个源" })
		return "", err
	}

	for _, p := range probes {
		// A source the probe already clocked as crawling is not started at
		// all: waiting is exactly what the user asked to avoid.
		if p.speed > 0 && p.speed < minUsefulSpeed {
			a.logf("ffmpeg skip %s: %.2f MB/s is below the floor", p.src.name, p.speed/(1<<20))
			continue
		}
		path, err := tryOne(p.src, p.speed*probeShare)
		if err == nil {
			return path, nil
		}
		lastErr = err
	}
	if len(probes) > 0 {
		a.logf("ffmpeg all sources failed, last attempt without the speed gate: %s", probes[0].src.name)
		a.post(func() { a.ffNote = "全部源都不快，改为不限速下完 " + probes[0].src.name })
		if path, err := tryOne(probes[0].src, 0); err == nil {
			return path, nil
		} else {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有可用的下载源")
	}
	return "", lastErr
}

// downloadFFmpeg streams one zip to a temp file, then copies its
// */bin/ffmpeg.exe out to the tools folder. minSpeed is the byte rate the
// transfer must hold or be abandoned for the next source; 0 means no gate.
func (a *app) downloadFFmpeg(src ffmpegSource, minSpeed float64) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "MyHongguo/0.1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(a.toolsDir(), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(a.toolsDir(), "ffmpeg-*.zip")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	a.ffTotal.Store(resp.ContentLength)
	pr := &progressReader{r: resp.Body, a: a, source: src.name, start: time.Now(), minSpeed: minSpeed}
	n, err := io.Copy(tmp, pr)
	tmp.Close()
	if err != nil {
		return "", err
	}
	spd := float64(n) / (1 << 20) / time.Since(pr.start).Seconds()
	a.logf("ffmpeg pack %s: %.1f MB at %.1f MB/s", filepath.Base(src.url), float64(n)/(1<<20), spd)
	switch src.kind {
	case packGz:
		return a.extractGzFFmpeg(tmpName)
	default:
		return a.extractZipFFmpeg(tmpName, src.kind)
	}
}

// extractGzFFmpeg unpacks a gzipped single binary straight to tools\ffmpeg.exe.
func (a *app) extractGzFFmpeg(gzPath string) (string, error) {
	a.post(func() { a.ffNote = "正在解压 ffmpeg" })
	src, err := os.Open(gzPath)
	if err != nil {
		return "", err
	}
	defer src.Close()
	zr, err := gzip.NewReader(src)
	if err != nil {
		return "", err
	}
	defer zr.Close()
	dst := filepath.Join(a.toolsDir(), "ffmpeg.exe")
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	_, cerr := io.Copy(out, zr)
	out.Close()
	if cerr != nil {
		return "", cerr
	}
	return dst, a.checkFFmpeg(dst)
}

// checkFFmpeg runs a freshly unpacked binary once: a binary built for another
// machine fails here rather than in the middle of a merge.
func (a *app) checkFFmpeg(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, path, "-version").Run(); err != nil {
		return fmt.Errorf("解压出的 ffmpeg 无法运行：%w", err)
	}
	return nil
}

// extractZipFFmpeg pulls the one ffmpeg.exe out of a zip and leaves the rest:
// build archives keep it under bin/, python wheels under binaries/.
func (a *app) extractZipFFmpeg(zipPath string, kind ffmpegPackKind) (string, error) {
	a.post(func() { a.ffNote = "正在解压 ffmpeg" })
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer zr.Close()
	for _, f := range zr.File {
		name := strings.ToLower(strings.ReplaceAll(f.Name, "\\", "/"))
		if !looksLikeFFmpeg(kind, name) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		dst := filepath.Join(a.toolsDir(), "ffmpeg.exe")
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			rc.Close()
			return "", err
		}
		_, cerr := io.Copy(out, rc)
		out.Close()
		rc.Close()
		if cerr != nil {
			return "", cerr
		}
		return dst, a.checkFFmpeg(dst)
	}
	return "", fmt.Errorf("压缩包里没有 ffmpeg.exe")
}

// looksLikeFFmpeg decides whether a zip entry is the binary to keep.
func looksLikeFFmpeg(kind ffmpegPackKind, name string) bool {
	if !strings.HasSuffix(name, ".exe") {
		return false
	}
	switch kind {
	case packWheel:
		// imageio_ffmpeg/binaries/ffmpeg-win-x86_64-v9.0.2.exe
		return strings.Contains(name, "binaries/ffmpeg") && !strings.Contains(name, "ffprobe")
	default:
		return strings.HasSuffix(name, "bin/ffmpeg.exe")
	}
}

// progressReader counts bytes so the plugins page can show a percentage and a
// live speed, and gives up on a source that is running well below what its
// probe promised.
type progressReader struct {
	r        io.Reader
	a        *app
	source   string
	start    time.Time
	lastTell time.Time
	minSpeed float64 // bytes per second below which the transfer is dropped
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n <= 0 {
		return n, err
	}
	total := p.a.ffDone.Add(int64(n))
	now := time.Now()
	elapsed := now.Sub(p.start)
	if p.minSpeed > 0 && elapsed > speedGrace {
		floor := p.minSpeed
		if floor < speedFloor {
			floor = speedFloor
		}
		if float64(total) < floor*elapsed.Seconds() {
			return n, fmt.Errorf("%.0f 秒只下到 %s（%.0f KB/s），比测速慢太多",
				elapsed.Seconds(), mb(total), float64(total)/1024/elapsed.Seconds())
		}
	}
	if now.Sub(p.lastTell) > 300*time.Millisecond {
		p.lastTell = now
		spd := 0.0
		if s := elapsed.Seconds(); s > 0.3 {
			spd = float64(total) / (1 << 20) / s
		}
		all := p.a.ffTotal.Load()
		name := p.source
		p.a.post(func() {
			if all > 0 {
				p.a.ffNote = fmt.Sprintf("%s：%s / %s · %.1f MB/s", name, mb(total), mb(all), spd)
				return
			}
			p.a.ffNote = fmt.Sprintf("%s：%s · %.1f MB/s", name, mb(total), spd)
		})
	}
	p.a.invalidate()
	return n, err
}

// ffmpegReady is the executable to merge with, or "" when there is none yet.
func (a *app) ffmpegReady() string {
	if a.ffBusy.Load() {
		return ""
	}
	return a.findFFmpeg()
}

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 48 {
		return s[:48] + "…"
	}
	return s
}
