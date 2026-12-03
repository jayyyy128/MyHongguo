package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"myhongguo/internal/hg"
	"myhongguo/internal/media"
)

// resumePoint is a stopped episode: where it was, so it can be opened again
// from the same second.
type resumePoint struct {
	series hg.Series
	ep     hg.Episode
	pos    time.Duration
}

// player is one episode playing through the local decrypting proxy. Its fields
// are read by the view and written by the goroutine resolving the address, so
// every touch goes through the mutex. Everything that calls into the video
// player itself runs on the UI thread.
type player struct {
	mu sync.Mutex

	series hg.Series
	ep     hg.Episode
	pb     hg.Playback

	loading bool
	err     string

	vp   *ui.VideoPlayer
	live *media.Live

	startAt time.Duration
	vol     float64

	// what the chosen stream is, for the title row
	dimW, dimH int
	codec      string

	cancel context.CancelFunc
	closed bool

	lastSave time.Time
	advanced bool
}

// playView is what the view needs, copied out of the player once per frame.
type playView struct {
	series  hg.Series
	ep      hg.Episode
	pb      hg.Playback
	loading bool
	err     string
	vp      *ui.VideoPlayer
	pos     time.Duration
	dur     time.Duration
	playing bool
	muted   bool
	volume  float64
	dimW    int
	dimH    int
	codec   string
}

func (p *player) snapshot() playView {
	p.mu.Lock()
	v := playView{
		series:  p.series,
		ep:      p.ep,
		pb:      p.pb,
		loading: p.loading,
		err:     p.err,
		vp:      p.vp,
		dimW:    p.dimW,
		dimH:    p.dimH,
		codec:   p.codec,
	}
	vp := p.vp
	p.mu.Unlock()
	if vp != nil {
		v.pos = vp.Position()
		v.dur = vp.Duration()
		v.playing = vp.Playing()
		v.muted = vp.Muted()
		v.volume = vp.Volume()
	}
	if v.dur <= 0 {
		v.dur = v.pb.Duration
	}
	return v
}

func (p *player) episode() hg.Episode {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ep
}

// position is where playback stands, for a resume point.
func (p *player) position() time.Duration {
	p.mu.Lock()
	vp := p.vp
	p.mu.Unlock()
	if vp == nil {
		return 0
	}
	return vp.Position()
}

// pause stops the picture but keeps the stream and its position.
func (p *player) pause() {
	p.mu.Lock()
	vp := p.vp
	p.mu.Unlock()
	if vp != nil && vp.Playing() {
		vp.Pause()
	}
}

func (p *player) toggle() {
	p.mu.Lock()
	vp := p.vp
	p.mu.Unlock()
	if vp == nil {
		return
	}
	if vp.Playing() {
		vp.Pause()
	} else {
		vp.Play()
	}
}

func (p *player) seek(d time.Duration) {
	p.mu.Lock()
	vp := p.vp
	p.mu.Unlock()
	if vp != nil && d >= 0 {
		vp.Seek(d)
	}
}

func (p *player) setVolume(v float64) {
	p.mu.Lock()
	vp := p.vp
	p.mu.Unlock()
	if vp == nil {
		return
	}
	vp.SetVolume(clampVol(v))
	if v > 0 && vp.Muted() {
		vp.SetMuted(false)
	}
}

func (p *player) toggleMute() {
	p.mu.Lock()
	vp := p.vp
	p.mu.Unlock()
	if vp == nil {
		return
	}
	if vp.Muted() {
		vp.SetMuted(false)
		if vp.Volume() <= 0.01 {
			vp.SetVolume(0.8)
		}
		return
	}
	vp.SetMuted(true)
}

// attach takes the opened stream, once the address and key are resolved.
func (p *player) attach(live *media.Live, vp *ui.VideoPlayer, pb hg.Playback) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		if live != nil {
			live.Close()
		}
		return
	}
	p.loading = false
	p.err = ""
	p.pb = pb
	p.live = live
	p.vp = vp
	start := p.startAt
	vol := p.vol
	p.mu.Unlock()
	if vp == nil {
		p.fail("系统播放器不可用（需要 Windows 上的 Media Foundation）")
		return
	}
	// sound on, at the volume the user left it: a muted start looks like a
	// broken player.
	vp.SetMuted(false)
	if vol <= 0.01 {
		vol = 0.8
	}
	vp.SetVolume(clampVol(vol))
	if start > time.Second {
		vp.Seek(start)
	}
	vp.Play()
}

func (p *player) fail(msg string) {
	p.mu.Lock()
	p.loading = false
	p.err = msg
	p.mu.Unlock()
}

// close stops the stream and writes where it got to.
func (p *player) close(hist *hg.HistoryStore) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	cancel, vp, live := p.cancel, p.vp, p.live
	series, ep := p.series, p.ep
	p.vp, p.live = nil, nil
	p.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if vp != nil {
		if hist != nil {
			if pos := vp.Position(); pos > 0 {
				_ = hist.RecordProgress(series, ep, pos)
			}
		}
		vp.Close()
	}
	if live != nil {
		live.Close()
	}
}

// tickPlayer keeps the position saved and moves on when an episode ends. It
// runs on the UI thread, from the app's loop.
func (a *app) tickPlayer() bool {
	p := a.pl
	if p == nil {
		return false
	}
	p.mu.Lock()
	vp, ep, series, advanced := p.vp, p.ep, p.series, p.advanced
	p.mu.Unlock()
	if vp == nil {
		return false
	}
	if pos := vp.Position(); pos > 0 && time.Since(p.lastSave) > 5*time.Second {
		p.lastSave = time.Now()
		if a.hist != nil {
			_ = a.hist.RecordProgressAsync(series, ep, pos)
		}
	}
	if vp.Ended() && !advanced {
		p.mu.Lock()
		p.advanced = true
		p.mu.Unlock()
		if next, ok := a.nextEpisode(ep); ok {
			a.logf("auto next %s", next.Title)
			a.playEpisode(a.det, next)
		}
	}
	return true
}

// resumeEpisode is the episode the sidebar offers to continue: the one still
// open, or the one that was stopped.
func (a *app) resumeEpisode() (hg.Episode, bool) {
	if a.pl != nil {
		return a.pl.episode(), true
	}
	if a.resume != nil {
		return a.resume.ep, true
	}
	return hg.Episode{}, false
}

// stopPlayback closes the player and remembers where it was. Playback only
// lives on the player page: a video surface shown on another page is a native
// handle the engine stops laying out, which is what used to take the window
// down with it.
func (a *app) stopPlayback() {
	p := a.pl
	if p == nil {
		return
	}
	pos := p.position()
	a.resume = &resumePoint{series: p.series, ep: p.ep, pos: pos}
	a.logf("stop playback at %v (%s)", pos, epLabel(p.ep))
	a.closePlayer()
}

// playEpisode opens an episode: resolve its address, take the content key,
// then let the media layer fetch and decrypt it.
func (a *app) playEpisode(s hg.Series, ep hg.Episode) {
	if ep.ID == "" {
		return
	}
	if s.ID == "" {
		s = a.det
	}
	a.closePlayer()
	a.hevcHint = false
	start := time.Duration(0)
	if r := a.resume; r != nil && r.ep.ID == ep.ID {
		start = r.pos
	}
	a.resume = nil
	p := &player{series: s, ep: ep, loading: true, startAt: start, vol: a.vol}
	a.pl = p
	if a.page != pagePlayer {
		a.back = append(a.back, a.page)
		if len(a.back) > 32 {
			a.back = a.back[len(a.back)-32:]
		}
		a.page = pagePlayer
	}
	a.logf("play %s %s (%s) from %v", s.Title, epLabel(ep), ep.ID, start)
	go a.resolve(p)
}

// resolve turns an episode into a playing stream.
func (a *app) resolve(p *player) {
	svc := a.service()
	if svc == nil {
		a.post(func() { p.fail("服务还没就绪，稍后再试") })
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	p.cancel = cancel
	p.mu.Unlock()
	defer cancel()

	pb, err := svc.ResolvePlayback(ctx, p.ep.ID)
	if err != nil {
		a.logf("resolve error: %v", err)
		a.post(func() { p.fail(classifyText("解析播放地址失败", err)) })
		return
	}
	key, err := hg.DecodeKeyHex(pb.KeyHex)
	if err != nil {
		a.post(func() { p.fail("内容密钥解析失败：" + err.Error()) })
		return
	}
	streams := hg.OrderedStreams(pb, "", false)
	if len(streams) == 0 {
		a.post(func() { p.fail("这一集没有可播放的流") })
		return
	}
	st := streams[0]
	p.mu.Lock()
	p.dimW, p.dimH, p.codec = st.Width, st.Height, st.Codec
	p.mu.Unlock()
	opts := media.StreamOptions{Client: svc.MediaClient()}
	if pb.Protected && len(key) == 16 {
		opts.DecryptKey = key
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
	}
	a.logf("stream %s protected=%v keylen=%d dash=%v codec=%s %dx%d", hostOf(st.URL),
		pb.Protected, len(key), opts.DASH != nil, st.Codec, st.Width, st.Height)
	live, err := media.OpenVideoWithOptions(ctx, st.URL, opts)
	if err != nil {
		a.logf("open video error: %v", err)
		a.post(func() { p.fail(a.classify("打开视频流失败", err)) })
		return
	}
	vp := live.Player()
	a.post(func() {
		if a.pl != p {
			live.Close()
			return
		}
		p.attach(live, vp, pb)
		if a.hist != nil && vp != nil {
			_ = a.hist.RecordProgress(p.series, p.ep, 0)
		}
	})
}

// closePlayer stops what is playing, if anything.
func (a *app) closePlayer() {
	p := a.pl
	if p == nil {
		return
	}
	a.pl = nil
	p.close(a.hist)
}

// nextEpisode is the episode after ep in the current series.
func (a *app) nextEpisode(ep hg.Episode) (hg.Episode, bool) {
	for i, e := range a.eps {
		if e.ID == ep.ID && i+1 < len(a.eps) {
			return a.eps[i+1], true
		}
	}
	return hg.Episode{}, false
}

// prevEpisode is the episode before ep in the current series.
func (a *app) prevEpisode(ep hg.Episode) (hg.Episode, bool) {
	for i, e := range a.eps {
		if e.ID == ep.ID && i > 0 {
			return a.eps[i-1], true
		}
	}
	return hg.Episode{}, false
}

// installHEVC installs Microsoft's free HEVC extension, then calls retry.
func (a *app) installHEVC(retry func()) {
	if a.hevc.busy {
		return
	}
	a.hevc = hevcFix{busy: true}
	a.logf("hevc install start")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
		defer cancel()
		_, err := media.InstallHEVC(ctx, func(pct int) {
			a.post(func() { a.hevc.pct = pct })
		})
		a.post(func() {
			if err != nil {
				a.hevc = hevcFix{failed: true}
				a.setStatus("HEVC 扩展安装失败：" + err.Error())
				a.logf("hevc error: %v", err)
				return
			}
			a.hevc = hevcFix{done: true}
			a.logf("hevc installed")
			if retry != nil {
				retry()
			}
		})
	}()
}

// classify words an error, and notes when a missing HEVC decoder is the cause.
func (a *app) classify(what string, err error) string {
	info := hg.ClassifyError(err)
	a.hevcHint = info.CanInstallCodec
	if info.Message != "" {
		return what + "：" + info.Message
	}
	return what + "：" + err.Error()
}

func nonEmpty(urls ...string) []string {
	out := make([]string, 0, len(urls))
	for _, u := range urls {
		if strings.TrimSpace(u) != "" {
			out = append(out, u)
		}
	}
	return out
}

// hostOf is a URL's host, for the log.
func hostOf(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		if j := strings.IndexAny(rest, "/?#"); j >= 0 {
			return rest[:j]
		}
		return rest
	}
	return u
}
