package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"myhongguo/internal/hg"
	"myhongguo/internal/media"
)

// dlState is where one episode's download stands.
type dlState int

const (
	dlQueued dlState = iota
	dlRunning
	dlDone
	dlFailed
	dlCanceled
)

func (s dlState) String() string {
	switch s {
	case dlQueued:
		return "等待中"
	case dlRunning:
		return "下载中"
	case dlDone:
		return "完成"
	case dlFailed:
		return "失败"
	case dlCanceled:
		return "已取消"
	}
	return "?"
}

// dlTask is one episode downloading to disk.
type dlTask struct {
	id     int64
	series string
	ep     hg.Episode
	label  string

	mu     sync.Mutex
	state  dlState
	done   atomic.Int64
	total  atomic.Int64
	errMsg string
	path   string
	cancel context.CancelFunc
}

func (t *dlTask) snapshot() (dlState, int64, int64, string, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state, t.done.Load(), t.total.Load(), t.errMsg, t.path
}

// dlRow is one task as the view shows it.
type dlRow struct {
	ID     int64
	Title  string
	State  dlState
	Done   int64
	Total  int64
	Err    string
	Path   string
	Pct    float32
	Series string
}

// downloads writes episodes to disk, one at a time: a whole season at once is
// what gets a client rate-limited.
type downloads struct {
	app   *app
	dir   string
	mu    sync.Mutex
	tasks []*dlTask
	next  int64
	busy  bool
	note  string
}

func newDownloads(a *app) *downloads {
	return &downloads{app: a, dir: a.st.DownloadDir}
}

// dirNow is the folder downloads go to, which the user can change.
func (d *downloads) dirNow() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dir == "" {
		return defaultDownloadDir()
	}
	return d.dir
}

// setDir moves the download folder for everything queued from now on.
func (d *downloads) setDir(dir string) {
	if dir == "" {
		return
	}
	d.mu.Lock()
	d.dir = dir
	d.mu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		d.app.logf("mkdir %s: %v", dir, err)
	}
	d.app.logf("download dir -> %s", dir)
	d.app.invalidate()
}

// defaultDownloadDir is Downloads\MyHongguo, made on first use.
func defaultDownloadDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, "Downloads", "MyHongguo")
}

// enqueue adds episodes that are not already queued, running or done, and
// reports how many it added.
func (d *downloads) enqueue(series hg.Series, eps []hg.Episode) int {
	name := series.Title
	if name == "" {
		name = "红果短剧"
	}
	name = safeName(name)
	added := 0
	d.mu.Lock()
	for _, ep := range eps {
		if ep.ID == "" {
			continue
		}
		if d.has(ep.ID) {
			continue
		}
		d.next++
		t := &dlTask{id: d.next, series: name, ep: ep, label: epLabel(ep)}
		d.tasks = append(d.tasks, t)
		added++
	}
	d.mu.Unlock()
	if added > 0 {
		d.app.logf("queue %d episodes of %s", added, name)
		d.start()
		d.app.invalidate()
	}
	return added
}

// has reports whether ep is already in the list and still wanted.
func (d *downloads) has(id string) bool {
	for _, t := range d.tasks {
		if t.ep.ID != id {
			continue
		}
		st, _, _, _, _ := t.snapshot()
		if st == dlQueued || st == dlRunning || st == dlDone {
			return true
		}
	}
	return false
}

// start runs the worker, which takes the queue one task at a time.
func (d *downloads) start() {
	d.mu.Lock()
	if d.busy {
		d.mu.Unlock()
		return
	}
	d.busy = true
	d.mu.Unlock()
	go func() {
		for {
			t := d.pick()
			if t == nil {
				break
			}
			d.run(t)
		}
		d.mu.Lock()
		d.busy = false
		// An episode queued while the worker was finishing would otherwise
		// sit there: take the queue again if one did.
		again := d.queuedLocked() != nil
		d.mu.Unlock()
		if again {
			d.start()
		}
	}()
}

// queuedLocked is the first task still waiting, with d.mu held.
func (d *downloads) queuedLocked() *dlTask {
	for _, t := range d.tasks {
		if st, _, _, _, _ := t.snapshot(); st == dlQueued {
			return t
		}
	}
	return nil
}

func (d *downloads) pick() *dlTask {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.queuedLocked()
}

// run downloads one episode: resolve, decrypt through the loopback proxy,
// then copy the plaintext bytes to disk.
func (d *downloads) run(t *dlTask) {
	svc := d.app.service()
	if svc == nil {
		d.fail(t, "服务还没就绪")
		return
	}
	t.mu.Lock()
	t.state = dlRunning
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	t.mu.Unlock()
	d.app.logf("download start %s %s", t.series, t.label)
	d.app.invalidate()

	defer cancel()
	pb, err := svc.ResolvePlayback(ctx, t.ep.ID)
	if err != nil {
		d.fail(t, classifyText("解析播放地址失败", err))
		return
	}
	key, err := hg.DecodeKeyHex(pb.KeyHex)
	if err != nil {
		d.fail(t, "内容密钥解析失败："+err.Error())
		return
	}
	streams := hg.OrderedStreams(pb, "", false)
	if len(streams) == 0 {
		d.fail(t, "这一集没有可用的流")
		return
	}
	st := streams[0]
	opts := media.StreamOptions{Client: svc.MediaClient()}
	if pb.Protected && len(key) == 16 {
		opts.DecryptKey = key
	}

	dir := filepath.Join(d.dirNow(), t.series)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		d.fail(t, "建目录失败："+err.Error())
		return
	}

	if strings.TrimSpace(pb.AudioURL) != "" {
		opts.DASH = &media.DASHSource{
			Video: media.DASHTrack{
				URLs:       nonEmpty(st.URL, st.BackupURL),
				InitRange:  st.InitRange,
				IndexRange: st.IndexRange,
				Bandwidth:  int(st.Bitrate),
				Codecs:     st.Codec,
				Width:      st.Width,
				Height:     st.Height,
				DecryptKey: opts.DecryptKey,
			},
			Audio: &media.DASHTrack{
				URLs:       nonEmpty(pb.AudioURL, pb.AudioBackupURL),
				InitRange:  pb.AudioInitRange,
				IndexRange: pb.AudioIndexRange,
				DecryptKey: opts.DecryptKey,
			},
			Duration: pb.Duration,
		}
		d.runHLS(ctx, t, dir, st.URL, opts)
		return
	}
	d.runMP4(ctx, t, dir, st.URL, opts)
}

// runMP4 downloads a single-track episode: one request to the decrypting
// proxy, no Range, which it answers with the whole plaintext file.
func (d *downloads) runMP4(ctx context.Context, t *dlTask, dir, source string, opts media.StreamOptions) {
	local, closeProxy, err := media.ExposeProxy(ctx, source, opts, true)
	if err != nil {
		d.fail(t, classifyText("打开解密代理失败", err))
		return
	}
	defer closeProxy()

	path := filepath.Join(dir, fmt.Sprintf("%02d %s.mp4", t.ep.Index, safeName(t.label)))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, local, nil)
	if err != nil {
		d.fail(t, err.Error())
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		d.fail(t, "连不上本地解密代理："+err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		d.fail(t, "解密代理返回 "+resp.Status)
		return
	}
	t.total.Store(resp.ContentLength)
	d.writeBody(ctx, t, resp.Body, path)
}

// runHLS downloads a split-track (video and audio in separate files) episode:
// the proxy bridges DASH to HLS, so its playlist and segments are fetched in
// order and joined into one MPEG-TS file.
func (d *downloads) runHLS(ctx context.Context, t *dlTask, dir, source string, opts media.StreamOptions) {
	local, closeProxy, err := media.ExposeProxy(ctx, source, opts, true)
	if err != nil {
		d.fail(t, classifyText("打开解密代理失败", err))
		return
	}
	defer closeProxy()

	pl, err := httpGet(ctx, local)
	if err != nil {
		d.fail(t, "取播放列表失败："+err.Error())
		return
	}
	segs := playlistSegments(string(pl), local)
	if len(segs) == 0 {
		d.fail(t, "播放列表里没有分片")
		return
	}
	t.total.Store(int64(len(segs)))
	path := filepath.Join(dir, fmt.Sprintf("%02d %s.ts", t.ep.Index, safeName(t.label)))
	f, err := os.Create(path)
	if err != nil {
		d.fail(t, "建文件失败："+err.Error())
		return
	}
	var written, n int64
	for _, seg := range segs {
		select {
		case <-ctx.Done():
			f.Close()
			d.fail(t, "已取消")
			return
		default:
		}
		data, err := httpGet(ctx, seg)
		if err != nil {
			f.Close()
			d.fail(t, "取分片失败："+err.Error())
			return
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			d.fail(t, "写文件失败："+err.Error())
			return
		}
		written += int64(len(data))
		n++
		t.done.Store(n)
		t.mu.Lock()
		t.path = path
		t.mu.Unlock()
		d.app.invalidate()
	}
	if err := f.Close(); err != nil {
		d.fail(t, "关闭文件失败："+err.Error())
		return
	}
	d.finish(t, path, written)
}

// writeBody copies a response body to path, reporting progress as it goes.
func (d *downloads) writeBody(ctx context.Context, t *dlTask, body io.Reader, path string) {
	f, err := os.Create(path)
	if err != nil {
		d.fail(t, "建文件失败："+err.Error())
		return
	}
	var last time.Time
	buf := make([]byte, 256<<10)
	var written int64
	for {
		select {
		case <-ctx.Done():
			f.Close()
			_ = os.Remove(path)
			d.fail(t, "已取消")
			return
		default:
		}
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				d.fail(t, "写文件失败："+werr.Error())
				return
			}
			written += int64(n)
			t.done.Store(written)
			t.mu.Lock()
			t.path = path
			t.mu.Unlock()
			if time.Since(last) > 250*time.Millisecond {
				last = time.Now()
				d.app.invalidate()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			_ = os.Remove(path)
			d.fail(t, "读取失败："+rerr.Error())
			return
		}
	}
	if err := f.Close(); err != nil {
		d.fail(t, "关闭文件失败："+err.Error())
		return
	}
	d.finish(t, path, written)
}

func (d *downloads) finish(t *dlTask, path string, size int64) {
	t.mu.Lock()
	t.state = dlDone
	t.path = path
	t.errMsg = ""
	t.mu.Unlock()
	t.total.Store(size)
	t.done.Store(size)
	d.app.logf("download done %s", path)
	d.app.invalidate()
}

func (d *downloads) fail(t *dlTask, msg string) {
	t.mu.Lock()
	if t.state == dlCanceled {
		t.mu.Unlock()
		d.app.invalidate()
		return
	}
	if strings.Contains(msg, "已取消") {
		t.state = dlCanceled
	} else {
		t.state = dlFailed
	}
	t.errMsg = msg
	t.mu.Unlock()
	d.app.logf("download fail %s: %s", t.label, msg)
	d.app.invalidate()
}

// cancel stops one task, by id.
func (d *downloads) cancel(id int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, t := range d.tasks {
		if t.id != id {
			continue
		}
		t.mu.Lock()
		if t.state == dlQueued {
			t.state = dlCanceled
		}
		cancel := t.cancel
		t.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return
	}
}

// cancelAll stops what is running and drops what is queued.
func (d *downloads) cancelAll() {
	d.mu.Lock()
	tasks := append([]*dlTask(nil), d.tasks...)
	d.mu.Unlock()
	for _, t := range tasks {
		t.mu.Lock()
		st, cancel := t.state, t.cancel
		if st == dlQueued {
			t.state = dlCanceled
		}
		t.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
	d.app.invalidate()
}

// clearDone forgets finished, failed and canceled rows.
func (d *downloads) clearDone() {
	d.mu.Lock()
	kept := d.tasks[:0]
	for _, t := range d.tasks {
		if st, _, _, _, _ := t.snapshot(); st == dlRunning || st == dlQueued {
			kept = append(kept, t)
		}
	}
	d.tasks = kept
	d.mu.Unlock()
	d.app.invalidate()
}

// retryFailed puts failed and canceled tasks back in the queue.
func (d *downloads) retryFailed() int {
	n := 0
	d.mu.Lock()
	for _, t := range d.tasks {
		t.mu.Lock()
		if t.state == dlFailed || t.state == dlCanceled {
			t.state = dlQueued
			t.errMsg = ""
			t.done.Store(0)
			t.total.Store(0)
			n++
		}
		t.mu.Unlock()
	}
	d.mu.Unlock()
	if n > 0 {
		d.start()
	}
	d.app.invalidate()
	return n
}

// counts is how many tasks are running, queued, done, failed, in total.
func (d *downloads) counts() (run, queued, done, failed, total int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	total = len(d.tasks)
	for _, t := range d.tasks {
		st, _, _, _, _ := t.snapshot()
		switch st {
		case dlRunning:
			run++
		case dlQueued:
			queued++
		case dlDone:
			done++
		case dlFailed:
			failed++
		}
	}
	return
}

// pathOf is where one task wrote its file.
func (d *downloads) pathOf(id int64) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, t := range d.tasks {
		if t.id == id {
			_, _, _, _, p := t.snapshot()
			return p
		}
	}
	return ""
}

// stat is where one task stands, by id.
func (d *downloads) stat(id int64) (dlState, int64, int64, string, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, t := range d.tasks {
		if t.id == id {
			return t.snapshot()
		}
	}
	return dlFailed, 0, 0, "任务不存在", ""
}

// enqueueIDs queues episodes and reports the task id of each, in order, so a
// caller can follow them (the merge plugin waits for exactly these).
func (d *downloads) enqueueIDs(series hg.Series, eps []hg.Episode) []int64 {
	name := series.Title
	if name == "" {
		name = "红果短剧"
	}
	name = safeName(name)
	var ids []int64
	added := 0
	d.mu.Lock()
	for _, ep := range eps {
		if ep.ID == "" {
			ids = append(ids, 0)
			continue
		}
		if d.has(ep.ID) {
			ids = append(ids, 0)
			continue
		}
		d.next++
		t := &dlTask{id: d.next, series: name, ep: ep, label: epLabel(ep)}
		d.tasks = append(d.tasks, t)
		ids = append(ids, t.id)
		added++
	}
	d.mu.Unlock()
	if added > 0 {
		d.app.logf("queue %d episodes of %s", added, name)
		d.start()
		d.app.invalidate()
	}
	return ids
}

// list is the tasks as rows, running first, then the newest finished.
func (d *downloads) list() []dlRow {
	d.mu.Lock()
	tasks := append([]*dlTask(nil), d.tasks...)
	d.mu.Unlock()
	rows := make([]dlRow, 0, len(tasks))
	for _, t := range tasks {
		st, done, total, msg, path := t.snapshot()
		r := dlRow{
			ID: t.id, Title: t.label, Series: t.series, State: st,
			Done: done, Total: total, Err: msg, Path: path,
		}
		switch {
		case st == dlDone:
			r.Pct = 1
		case total > 0:
			r.Pct = float32(done) / float32(total)
		case st == dlRunning:
			r.Pct = 0.02
		}
		rows = append(rows, r)
	}
	rank := func(s dlState) int {
		switch s {
		case dlRunning:
			return 0
		case dlQueued:
			return 1
		case dlFailed:
			return 2
		case dlDone:
			return 3
		}
		return 4
	}
	sort.SliceStable(rows, func(i, j int) bool { return rank(rows[i].State) < rank(rows[j].State) })
	return rows
}

func bytesText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// httpGet reads a whole URL, the proxy answering with plaintext.
func httpGet(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// playlistSegments lists the segment URLs of an HLS playlist, relative to base.
func playlistSegments(pl, base string) []string {
	var out []string
	baseDir := base
	if i := strings.LastIndex(base, "/"); i > 0 {
		baseDir = base[:i]
	}
	for _, line := range strings.Split(pl, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
			out = append(out, line)
			continue
		}
		if strings.HasPrefix(line, "/") {
			out = append(out, baseDir+line)
			continue
		}
		out = append(out, baseDir+"/"+line)
	}
	return out
}

// classifyText words an error with the service's own classification.
func classifyText(what string, err error) string {
	info := hg.ClassifyError(err)
	if info.Message != "" {
		return what + "：" + info.Message
	}
	return what + "：" + err.Error()
}
