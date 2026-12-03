package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"myhongguo/internal/hg"
)

// cmdKind is one thing the input asked for.
type cmdKind int

const (
	cmdNone cmdKind = iota
	cmdNav
	cmdBack
	cmdChannel
	cmdLoadMore
	cmdSearch
	cmdClearSearch
	cmdOpenSeries
	cmdPlay
	cmdResume
	cmdNext
	cmdPrev
	cmdToggle
	cmdSeek
	cmdVolume
	cmdMute
	cmdDownload
	cmdDownloadAll
	cmdDownloadRange
	cmdRangeAll
	cmdCancelAll
	cmdClearDone
	cmdRetryFailed
	cmdCancelTask
	cmdReveal
	cmdOpenFolder
	cmdPickDir
	cmdExpandEps
	cmdRetryPlay
	cmdRetryDetail
	cmdHevc
	cmdPluginInstall
	cmdPluginUninstall
	cmdFFmpegInstall
	cmdFFmpegCheck
	cmdSetMergePer
	cmdSaveSettings
)

// command carries what a control asked for. Controls only append; the frame
// applies them after the tree is built, so a handler never runs against a
// half built page.
type command struct {
	kind   cmdKind
	page   pageKind
	ch     string
	q      string
	series hg.Series
	ep     hg.Episode
	task   int64
	seek   time.Duration
	vol    float64
}

// act queues a command for the end of this frame.
func (a *app) act(c command) {
	if c.kind == cmdNone {
		return
	}
	a.cmds = append(a.cmds, c)
}

// flush applies what the frame queued, then asks for the frame that shows it.
func (a *app) flush() {
	if len(a.cmds) == 0 {
		return
	}
	cmds := a.cmds
	a.cmds = nil
	for _, c := range cmds {
		a.apply(c)
	}
	a.invalidate()
}

func (a *app) apply(c command) {
	switch c.kind {
	case cmdNav:
		a.nav(c.page)
	case cmdBack:
		a.pop()
	case cmdChannel:
		if c.ch != a.ch {
			a.ch = c.ch
			a.disc = nil
			a.discCursor = ""
			a.discMore = false
			a.discGen++ // results of the old channel are dropped when they land
			a.discBusy = false
			a.discAuto = 0
			a.loadDiscover("", true)
		}
	case cmdLoadMore:
		if a.discMore && !a.discBusy {
			a.loadDiscover(a.discCursor, false)
		}
	case cmdSearch:
		if q := strings.TrimSpace(c.q); q != "" {
			// Enter can arrive from both the field and the page shortcut; one
			// query per press is enough.
			if q == a.q && time.Since(a.qAt) < 1200*time.Millisecond {
				return
			}
			a.qText = q
			a.searching = true
			a.search(q)
		}
	case cmdClearSearch:
		a.searching = false
		a.q = ""
		a.qText = ""
		a.res = nil
		a.resErr = ""
		a.resBusy = false
		a.resGen++
	case cmdOpenSeries:
		a.openSeries(c.series)
	case cmdPlay:
		a.playEpisode(c.series, c.ep)
	case cmdResume:
		switch {
		case a.pl != nil:
			a.nav(pagePlayer)
		case a.resume != nil:
			r := a.resume
			a.playEpisode(r.series, r.ep)
		}
	case cmdNext:
		if next, ok := a.nextEpisode(c.ep); ok {
			a.playEpisode(a.det, next)
		}
	case cmdPrev:
		if prev, ok := a.prevEpisode(c.ep); ok {
			a.playEpisode(a.det, prev)
		}
	case cmdToggle:
		if p := a.pl; p != nil {
			p.toggle()
		}
	case cmdSeek:
		if p := a.pl; p != nil {
			p.seek(c.seek)
		}
	case cmdVolume:
		a.vol = clampVol(c.vol)
		a.st.Volume = a.vol
		a.saveSettings()
		if p := a.pl; p != nil {
			p.setVolume(a.vol)
		}
	case cmdMute:
		if p := a.pl; p != nil {
			p.toggleMute()
		}
	case cmdDownload:
		s, ep := c.series, c.ep
		if s.ID == "" {
			s = a.det
		}
		if n := a.dl.enqueue(s, []hg.Episode{ep}); n > 0 {
			a.setStatus("已加入下载：" + epLabel(ep))
		} else {
			a.setStatus("这一集已在下载列表里")
		}
	case cmdDownloadAll:
		if n := a.dl.enqueue(a.det, a.eps); n > 0 {
			a.setStatus("已加入 " + itoa(n) + " 集")
			a.nav(pageDownloads)
		} else {
			a.setStatus("这些剧集都已在下载列表里")
		}
	case cmdDownloadRange:
		a.enqueueRange()
	case cmdRangeAll:
		if n := len(a.eps); n > 0 {
			a.fromEpS, a.toEpS = "1", itoa(n)
		}
	case cmdCancelAll:
		a.dl.cancelAll()
		a.setStatus("已取消全部下载")
	case cmdClearDone:
		a.dl.clearDone()
	case cmdRetryFailed:
		n := a.dl.retryFailed()
		a.setStatus("重试 " + itoa(n) + " 集")
	case cmdCancelTask:
		a.dl.cancel(c.task)
	case cmdReveal:
		if p := a.dl.pathOf(c.task); p != "" {
			_ = openDir(filepath.Dir(p))
			return
		}
		_ = os.MkdirAll(a.dl.dirNow(), 0o755)
		_ = openDir(a.dl.dirNow())
	case cmdOpenFolder:
		dir := a.dl.dirNow()
		_ = os.MkdirAll(dir, 0o755)
		if err := openDir(dir); err != nil {
			a.setStatus("打不开文件夹：" + err.Error())
		}
	case cmdPickDir:
		a.pickDownloadDir()
	case cmdExpandEps:
		a.epLimit = 1 << 20
	case cmdPluginInstall:
		a.installMergePlugin()
	case cmdPluginUninstall:
		a.uninstallMergePlugin()
	case cmdFFmpegInstall:
		a.startFFmpegInstall()
	case cmdFFmpegCheck:
		if p := a.findFFmpeg(); p != "" {
			a.st.FFmpeg = p
			a.saveSettings()
			a.ffNote = ""
			a.setStatus("已找到 ffmpeg：" + p)
			a.logf("ffmpeg found at %s", p)
		} else {
			a.ffNote = "系统里没找到 ffmpeg，可点「安装 ffmpeg」自动下载"
			a.setStatus("没找到 ffmpeg")
		}
	case cmdSetMergePer:
		if v, ok := parseIntField(a.mergePerS, a.st.MergePer, 99); ok {
			a.st.MergePer = v
			a.saveSettings()
		}
		a.mergePerS = itoa(a.st.MergePer)
	case cmdSaveSettings:
		a.saveSettings()
	case cmdRetryPlay:
		if p := a.pl; p != nil {
			ep := p.episode()
			a.playEpisode(a.det, ep)
		}
	case cmdRetryDetail:
		if a.det.ID != "" {
			a.openSeries(a.det)
		}
	case cmdHevc:
		if p := a.pl; p != nil {
			ep := p.episode()
			a.installHEVC(func() { a.playEpisode(a.det, ep) })
		}
	}
}

// pickDownloadDir asks the system for a folder, and makes it where the next
// downloads go. The dialog blocks, so it runs off the UI thread.
func (a *app) pickDownloadDir() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:      a.win,
			Title:       "选择下载文件夹",
			DefaultPath: a.dl.dirNow(),
			ButtonLabel: "用这个文件夹",
			Message:     "红果短剧会按剧名建子文件夹",
			Directory:   true,
		})
		a.post(func() {
			if err != nil {
				a.setStatus("选择文件夹失败：" + err.Error())
				return
			}
			if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
				return
			}
			dir := paths[0]
			a.st.DownloadDir = dir
			a.saveSettings()
			a.dl.setDir(dir)
			a.setStatus("下载位置：" + dir)
		})
	}()
}

// ---- service ----

// initService builds the Hongguo client once, in the background: it registers
// an anonymous device on first run, which needs the network.
func (a *app) initService() {
	cfg := hg.Config{
		ProfileDir:              a.dir,
		Direct:                  true,
		PlaybackConfigURL:       hg.DefaultPlaybackConfigURL,
		PlaybackConfigPublicKey: hg.DefaultPlaybackConfigPublicKey,
	}
	svc, err := hg.New(cfg)
	a.svcMu.Lock()
	a.svc = svc
	a.ready = true
	if err != nil {
		a.svcErr = err.Error()
	}
	a.svcMu.Unlock()
	if err != nil {
		a.logf("service: %v", err)
		a.post(func() {
			a.discErr = "红果服务初始化失败：" + err.Error()
			a.setStatus("初始化失败")
		})
		return
	}
	a.logf("service ready")
	// The first page load starts from the first frame, which is the only
	// place a window is known to exist; see app.frame.
}

// service is the client, nil until initService has one.
func (a *app) service() *hg.Client {
	a.svcMu.Lock()
	defer a.svcMu.Unlock()
	return a.svc
}

func ctxTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

// listCtx is what a page load runs under.
func listCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 60*time.Second)
}

// ---- 发现 ----

// loadDiscover fills the 发现 grid, replacing it or appending the next page.
// A page holds nine series, which leaves a tall window half empty, so the next
// page is fetched on its own until the grid has three rows to show.
func (a *app) loadDiscover(cursor string, replace bool) {
	if a.discBusy {
		return
	}
	if svc := a.service(); svc == nil {
		a.discErr = "服务还在连接"
		return
	}
	a.discBusy = true
	a.discErr = ""
	ch := a.ch
	gen := a.discGen
	if replace {
		a.discAuto = 0
	}
	a.logf("discover channel=%s cursor=%q replace=%v gen=%d", ch, cursor, replace, gen)
	go func() {
		svc := a.service()
		ctx, cancel := listCtx()
		defer cancel()
		page, err := svc.Discover(ctx, ch, cursor)
		a.post(func() {
			if gen != a.discGen {
				a.logf("discover discards stale result for %s", ch)
				return
			}
			a.discBusy = false
			if err != nil {
				a.discErr = "加载失败：" + err.Error()
				a.logf("discover error: %v", err)
				return
			}
			a.logf("discover got %d items more=%v", len(page.Items), page.HasMore)
			// The same series shows up again across pages; one card per id,
			// otherwise two nodes share a key and with it one state.
			fresh := make([]hg.Series, 0, len(page.Items))
			seen := make(map[string]bool, len(a.disc)+len(page.Items))
			if !replace {
				for _, s := range a.disc {
					seen[s.ID] = true
				}
			}
			for _, s := range page.Items {
				if seen[s.ID] {
					continue
				}
				seen[s.ID] = true
				fresh = append(fresh, s)
			}
			if replace {
				a.disc = fresh
			} else {
				a.disc = append(a.disc, fresh...)
			}
			a.discCursor = page.Cursor
			a.discMore = page.HasMore && page.Cursor != ""
			// fill the first screenful before the user has to ask for more
			if a.discMore && a.discAuto < 4 && len(a.disc) < a.gridCols()*3 {
				a.discAuto++
				a.loadDiscover(a.discCursor, false)
				return
			}
			a.discAuto = 0
		})
	}()
}

// enqueueRange queues the episodes the two number fields name, both ends
// included. The fields are free text until they are applied, so the values are
// rounded, clamped to the episode count, put back in order, and written back to
// the fields — what got queued is then exactly what the page shows.
func (a *app) enqueueRange() {
	// The fields hold free text until this runs: a blank or garbled field
	// falls back to the end it should have held, and whatever ends up queued
	// is written back so the page shows the truth.
	n := len(a.eps)
	if n == 0 {
		a.setStatus("剧集还没加载完")
		return
	}
	from, okF := parseIntField(a.fromEpS, 1, n)
	to, okT := parseIntField(a.toEpS, n, n)
	if !okF {
		from = 1
	}
	if !okT {
		to = n
	}
	if from < 1 {
		from = 1
	}
	if from > n {
		from = n
	}
	if to < 1 {
		to = 1
	}
	if to > n {
		to = n
	}
	if from > to {
		from, to = to, from
	}
	a.fromEpS, a.toEpS = itoa(from), itoa(to)
	pick := a.eps[from-1 : to]

	// The per-file size is a text box as well, and it used to be applied only
	// when the field was submitted with Enter: typing 10 and clicking download
	// silently used the old 8. Whatever is in the box at click time wins.
	per := mergePerFromField(a.mergePerS, a.st.MergePer)
	a.mergePerS = itoa(per)
	if per != a.st.MergePer {
		a.st.MergePer = per
		a.saveSettings()
	}

	// With 集数合并 installed and switched on, the same range is queued by
	// id so the plugin can follow exactly these episodes and join them into
	// files of every N episodes once they are on disk.
	merging := a.st.MergePlugin && a.st.MergeOn && per >= 2 && a.ffmpegReady() != ""
	if merging {
		ids := a.dl.enqueueIDs(a.det, pick)
		queued := 0
		for _, id := range ids {
			if id != 0 {
				queued++
			}
		}
		if queued == 0 {
			a.setStatus("第" + itoa(from) + "–" + itoa(to) + "集都已在下载列表里")
			return
		}
		a.setStatus("已加入 " + itoa(queued) + " 集（第" + itoa(from) + "–" + itoa(to) + "集），完成后每 " +
			itoa(per) + " 集合并")
		a.startMergeJob(a.det, from, to, ids, per)
		a.nav(pageDownloads)
		return
	}

	if got := a.dl.enqueue(a.det, pick); got > 0 {
		msg := "已加入 " + itoa(got) + " 集（第" + itoa(from) + "–" + itoa(to) + "集）"
		if a.st.MergePlugin && a.st.MergeOn && per >= 2 {
			msg += "；ffmpeg 未就绪，本次不合并"
		}
		a.setStatus(msg)
		a.nav(pageDownloads)
		return
	}
	a.setStatus("第" + itoa(from) + "–" + itoa(to) + "集都已在下载列表里")
}

// parseIntField reads one of the range fields: digits only, clamped to
// 1..limit. It reports false when the text isn't a number at all, so the
// caller can fall back instead of queueing nothing.
// mergePerFromField is what the "每 N 集" box means at the moment a download is
// started: the number typed there, not what settings last saved.
func mergePerFromField(s string, fallback int) int {
	per := fallback
	if v, ok := parseIntField(s, per, 999); ok && v >= 2 {
		per = v
	}
	if per < 2 {
		per = 5
	}
	return per
}

func parseIntField(s string, fallback, limit int) (int, bool) {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "集"))
	if s == "" {
		return fallback, false
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return fallback, false
	}
	if v < 1 {
		v = 1
	}
	if v > limit {
		v = limit
	}
	return v, true
}

// ---- 搜索 ----

// search runs a query. It is only ever called on submit, never on typing.
func (a *app) search(q string) {
	if q == "" {
		return
	}
	if svc := a.service(); svc == nil {
		a.resErr = "服务还在连接"
		return
	}
	a.q = q
	a.resBusy = true
	a.resErr = ""
	a.resGen++
	gen := a.resGen
	a.logf("search %q", q)
	go func() {
		svc := a.service()
		ctx, cancel := listCtx()
		defer cancel()
		page, err := svc.Search(ctx, q, "", nil)
		a.post(func() {
			if gen != a.resGen {
				return // another query replaced this one
			}
			a.resBusy = false
			if err != nil {
				a.resErr = "搜索失败：" + err.Error()
				a.logf("search error: %v", err)
				return
			}
			a.res = page.Items
			if len(page.Items) == 0 {
				a.resErr = "没有找到「" + q + "」"
			}
			a.logf("search %q got %d", q, len(page.Items))
		})
	}()
}

// ---- 详情 ----

// openSeries loads a series and shows its episodes.
func (a *app) openSeries(s hg.Series) {
	if s.ID == "" {
		return
	}
	a.det = s
	a.eps = nil
	a.epsBusy = true
	a.epsErr = ""
	a.epLimit = 120
	a.fromEpS, a.toEpS = "1", "1"
	a.detGen++
	gen := a.detGen
	if a.page != pageDetail {
		a.back = append(a.back, a.page)
		if len(a.back) > 32 {
			a.back = a.back[len(a.back)-32:]
		}
	}
	a.page = pageDetail
	a.logf("open series %s (%s)", s.Title, s.ID)
	go func() {
		svc := a.service()
		if svc == nil {
			a.post(func() {
				a.epsBusy = false
				a.epsErr = "服务还在连接"
			})
			return
		}
		ctx, cancel := listCtx()
		defer cancel()
		full, err1 := svc.GetSeries(ctx, s.ID)
		eps, err2 := svc.ListEpisodes(ctx, s.ID)
		a.post(func() {
			if gen != a.detGen {
				return // another series was opened meanwhile
			}
			a.epsBusy = false
			if err1 == nil && full.ID != "" {
				a.det = full
			}
			if err2 != nil {
				a.epsErr = "获取剧集失败：" + err2.Error()
				a.logf("episodes error: %v", err2)
				return
			}
			a.eps = eps
			// The range fields start at the first twenty episodes: enough to
			// be useful, small enough that one click can't queue 785 files.
			if n := len(eps); n > 0 {
				top := n
				if top > 20 {
					top = 20
				}
				a.fromEpS, a.toEpS = "1", itoa(top)
			}
			a.logf("series %s has %d episodes", s.Title, len(eps))
		})
	}()
}

func epLabel(ep hg.Episode) string {
	num := "第" + itoa(ep.Index) + "集"
	t := strings.TrimSpace(ep.Title)
	switch {
	case t == "":
		return num
	case t == num:
		return num
	case strings.HasPrefix(t, "第") && strings.HasSuffix(t, "集") && !strings.Contains(t, " "):
		return t // the title is already "第N集"
	}
	return num + " · " + t
}

// clampVol keeps a volume in the range the player takes.
func clampVol(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
