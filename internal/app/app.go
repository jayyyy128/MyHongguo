// Package app is MyHongguo's whole interface: a Hongguo-only client that
// browses, plays and downloads 红果短剧, on the protocol MyDouyin already had.
//
// The interface is rebuilt from state on every frame. Nothing in a build
// changes state: input only queues a command, and the frame applies what it
// queued once the tree is complete. That keeps a click from landing on a tree
// that is half rebuilt, and keeps every handler's effect in the next frame.
package app

import (
	"fmt"
	"image"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"

	"myhongguo/internal/hg"
)

// pageKind is a screen the window shows.
type pageKind int

const (
	pageDiscover pageKind = iota
	pageTrack
	pageDownloads
	pagePlugins
	pageDetail
	pagePlayer
)

func (p pageKind) String() string {
	switch p {
	case pageDiscover:
		return "发现"
	case pageTrack:
		return "历史"
	case pageDownloads:
		return "下载"
	case pagePlugins:
		return "插件"
	case pageDetail:
		return "剧集"
	case pagePlayer:
		return "播放"
	}
	return "?"
}

var discoverChannels = []string{"推荐", "真人剧", "漫剧"}

// app is the whole state the window shows.
type app struct {
	dir      string
	cacheDir string
	log      *log.Logger
	win      *mygo.Window

	// service, built once in the background
	svcMu  sync.Mutex
	svc    *hg.Client
	svcErr string
	ready  bool

	hist   *hg.HistoryStore
	covers *coverCache
	dl     *downloads
	pl     *player
	booted bool

	// st is what the user chose: the download folder and the volume.
	st  settings
	vol float64

	// resume is where a stopped episode can be picked up again.
	resume *resumePoint

	// lastW and lastH watch the window so a resize rebuilds the grid with the
	// number of columns the new width holds.
	lastW, lastH int

	page pageKind
	back []pageKind

	// cmds is what this frame's input asked for, applied when the build ends.
	cmds []command

	// 发现
	ch         string
	disc       []hg.Series
	discCursor string
	discMore   bool
	discBusy   bool
	discErr    string
	discGen    int
	discAuto   int

	// 搜索, folded into the 发现 page: typing only edits the field, and a
	// search runs when the field is submitted or the button is pressed.
	qText     string
	q         string
	searching bool
	res       []hg.Series
	resBusy   bool
	qAt       time.Time
	resErr    string
	resGen    int

	// 详情
	det     hg.Series
	eps     []hg.Episode
	epsBusy bool
	epsErr  string
	epLimit int
	// Episode range the detail page downloads: from 1 to N, inclusive. Both
	// are the text the fields hold, parsed when 下载这一段 is clicked; they
	// start at 1..20 when a series opens.
	fromEpS string
	toEpS   string
	detGen  int

	// 追剧 means the history these two hold.
	tRecent []hg.WatchEntry
	tFavs   []hg.WatchEntry
	tAt     time.Time

	// 集数合并 plugin: ffmpeg download progress, what the merge worker is
	// doing, and the text of the "每 N 集" field.
	ffBusy    atomic.Bool
	ffDone    atomic.Int64
	ffTotal   atomic.Int64
	ffNote    string
	mergeBusy bool
	mergeNote string
	mergePerS string

	status   string
	statusAt time.Time

	hevc     hevcFix
	hevcHint bool

	// seek is the slider's value for the frame it is built in.
	seek float64
}

// hevcFix is the state of Microsoft's HEVC extension install.
type hevcFix struct {
	busy   bool
	pct    int
	done   bool
	failed bool
}

// Run opens the window and runs MyHongguo until it closes.
func Run() error {
	dir, err := configDir()
	if err != nil {
		return err
	}
	a := newApp(dir)
	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:   "MyHongguo · 红果短剧",
			Width:   1200,
			Height:  800,
			Content: ui.View(a.frame),
		})
		a.invalidate()
	})
	return mygo.App.Run()
}

func newApp(dir string) *app {
	a := &app{
		dir:      dir,
		cacheDir: filepath.Join(dir, "cache"),
		ch:       "推荐",
		epLimit:  120,
	}
	_ = os.MkdirAll(a.cacheDir, 0o755)
	a.log = newLog(dir)
	a.st = loadSettings(dir)
	a.vol = a.st.Volume
	a.mergePerS = itoa(a.st.MergePer)
	a.logf("start version dir=%s download=%s volume=%.2f", dir, a.st.DownloadDir, a.vol)
	if hs, err := hg.NewHistoryStore(filepath.Join(dir, "hongguo-history.json")); err == nil {
		a.hist = hs
	} else {
		a.logf("history: %v", err)
	}
	a.dl = newDownloads(a)
	a.covers = newCoverCache(a.fetchImage, a.invalidate)
	go a.initService()
	go a.loop()
	return a
}

// configDir is where MyHongguo keeps its device identity, history and logs,
// apart from MyDouyin's.
func configDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "MyHongguo")
	return dir, os.MkdirAll(dir, 0o755)
}

// newLog writes to %APPDATA%\MyHongguo\debug.log, trimming it when it grows.
func newLog(dir string) *log.Logger {
	path := filepath.Join(dir, "debug.log")
	if fi, err := os.Stat(path); err == nil && fi.Size() > 2<<20 {
		_ = os.Remove(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return log.New(os.Stderr, "", log.LstdFlags|log.Lmicroseconds)
	}
	return log.New(f, "", log.LstdFlags|log.Lmicroseconds)
}

func (a *app) logf(format string, args ...any) {
	if a.log != nil {
		a.log.Printf(format, args...)
	}
}

// invalidate asks for a frame showing the state as it is now. Safe from any
// goroutine, and from inside a build.
func (a *app) invalidate() {
	if w := a.win; w != nil {
		w.Invalidate()
	}
}

// post runs fn on the UI thread, then redraws.
func (a *app) post(fn func()) {
	if w := a.win; w != nil {
		w.Update(fn)
	}
}

// frame is the Content: one build, then what its input asked for.
func (a *app) frame(c *ui.Context) {
	// The window can be built after the service is ready; the first frame is
	// where the two meet, so the first page load starts here.
	if !a.booted && a.service() != nil {
		a.booted = true
		a.setStatus("已连接")
		a.loadDiscover("", true)
	}
	a.cmds = a.cmds[:0]
	a.build(c)
	a.flush()
}

// build lays out the shell and the page it shows.
func (a *app) build(c *ui.Context) {
	ui.Row(c).Key("root").Fill().AlignItems(ui.Stretch).Background(colBg).Children(func() {
		a.sidebar(c)
		ui.Column(c).Key("main").Grow(1).FillHeight().Justify(ui.Start).AlignItems(ui.Stretch).Children(func() {
			switch a.page {
			case pageDiscover:
				a.viewDiscover(c)
			case pageTrack:
				a.viewTrack(c)
			case pageDownloads:
				a.viewDownloads(c)
			case pagePlugins:
				a.viewPlugins(c)
			case pageDetail:
				a.viewDetail(c)
			case pagePlayer:
				a.viewPlayer(c)
			}
		})
	})
}

// nav switches screens, remembering where it came from. Leaving the player
// stops it and keeps its position: a player is only ever shown on its own
// page, which is what keeps the video surface and the stream in one place.
func (a *app) nav(p pageKind) {
	if p == a.page {
		return
	}
	if a.page == pagePlayer {
		a.stopPlayback()
	}
	a.back = append(a.back, a.page)
	if len(a.back) > 32 {
		a.back = a.back[len(a.back)-32:]
	}
	prev := a.page
	a.page = p
	a.logf("nav %s -> %s", prev, p)
	switch p {
	case pageDiscover:
		if len(a.disc) == 0 && !a.discBusy {
			a.loadDiscover("", true)
		}
	case pageTrack:
		a.refreshTrack()
	case pagePlayer:
		if a.pl == nil && a.resume != nil {
			r := a.resume
			a.playEpisode(r.series, r.ep)
		}
	}
}

// pop returns to the screen before this one, and never leaves the window with
// no screen to show: with nothing to go back to, it goes to 发现.
func (a *app) pop() {
	prev := a.page
	if a.page == pagePlayer {
		a.stopPlayback()
	}
	if n := len(a.back); n > 0 {
		p := a.back[n-1]
		a.back = a.back[:n-1]
		a.page = p
		a.logf("back %s -> %s", prev, p)
		if p == pageTrack {
			a.refreshTrack()
		}
		return
	}
	a.page = pageDiscover
	a.logf("back %s -> 发现 (no history)", prev)
	if len(a.disc) == 0 && !a.discBusy {
		a.loadDiscover("", true)
	}
}

// refreshTrack takes a fresh snapshot of the history for 追剧.
func (a *app) refreshTrack() {
	if a.hist == nil {
		return
	}
	a.tRecent = a.hist.Recent()
	a.tFavs = a.hist.Favorites()
	a.tAt = time.Now()
}

// loop keeps the parts that are not input moving: the position the player has
// reached, the status line fading out, and a window that changed size.
func (a *app) loop() {
	t := time.NewTicker(300 * time.Millisecond)
	defer t.Stop()
	for range t.C {
		a.post(a.tick)
	}
}

func (a *app) tick() {
	dirty := false
	if a.win != nil {
		if w, h := a.win.ContentSize(); w > 0 && h > 0 && (w != a.lastW || h != a.lastH) {
			a.lastW, a.lastH = w, h
			dirty = true
		}
	}
	if a.pl != nil {
		if a.tickPlayer() {
			dirty = true
		}
	}
	if a.status != "" && time.Since(a.statusAt) > 8*time.Second {
		a.status = ""
		dirty = true
	}
	if a.page == pageTrack && time.Since(a.tAt) > time.Second {
		a.refreshTrack()
		dirty = true
	}
	if dirty {
		a.invalidate()
	}
}

func (a *app) setStatus(s string) {
	a.status = s
	a.statusAt = time.Now()
	a.logf("status %s", s)
}

// fetchImage loads cover bytes through the service, which signs the request
// and follows the HEIC the covers come in.
func (a *app) fetchImage(url string) ([]byte, error) {
	svc := a.service()
	if svc == nil {
		return nil, fmt.Errorf("service not ready")
	}
	ctx, cancel := ctxTimeout(20 * time.Second)
	defer cancel()
	return svc.Image(ctx, url)
}

// decodeCover turns JPEG, PNG or HEIC bytes into a bitmap-sized RGBA.
func decodeCover(data []byte, maxEdge int) (image.Image, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("empty image")
	}
	if img, _, err := image.Decode(readAll(data)); err == nil {
		return scaleCover(img, maxEdge), nil
	}
	return decodeHEIC(data, maxEdge)
}

func scaleCover(img image.Image, maxEdge int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return img
	}
	if maxEdge > 0 && max(w, h) > maxEdge {
		dw := max(1, w*maxEdge/max(w, h))
		dh := max(1, h*maxEdge/max(w, h))
		rgba := image.NewRGBA(image.Rect(0, 0, dw, dh))
		draw.ApproxBiLinear.Scale(rgba, rgba.Bounds(), img, b, draw.Src, nil)
		return rgba
	}
	if _, ok := img.(*image.RGBA); ok {
		return img
	}
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	return rgba
}

// openDir shows a folder in the system's file manager.
func openDir(path string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("explorer", path).Start()
	case "darwin":
		return exec.Command("open", path).Start()
	default:
		return exec.Command("xdg-open", path).Start()
	}
}

// cut shortens s to at most n runes, ending it with an ellipsis.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// clock is a duration as minutes and seconds.
func clock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int(d.Round(time.Second) / time.Second)
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// safeName is name with what Windows and macOS refuse in a file name removed.
func safeName(s string) string {
	s = strings.TrimSpace(s)
	repl := strings.NewReplacer(`\`, "_", "/", "_", ":", "_", "*", "_", "?", "_", `"`, "_", "<", "_", ">", "_", "|", "_")
	s = repl.Replace(s)
	s = strings.Trim(s, " .")
	if s == "" {
		s = "未命名"
	}
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	return s
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }
