package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"myhongguo/internal/hg"
)

// Layout constants: the sidebar, the page padding, the gap between cards, and
// the narrowest a card may get before the grid takes a column away.
const (
	sideW    float32 = 196
	pagePadX float32 = 22
	cardGap  float32 = 14
	cardMinW float32 = 168
)

// winWidth is the window's content width, in points.
func (a *app) winWidth() float32 {
	if a.win != nil {
		if w, _ := a.win.ContentSize(); w > 0 {
			return float32(w)
		}
	}
	return 1200
}

// winHeight is the window's content height, in points.
func (a *app) winHeight() float32 {
	if a.win != nil {
		if _, h := a.win.ContentSize(); h > 0 {
			return float32(h)
		}
	}
	return 800
}

// gridCols is how many cards fit beside the sidebar at this window width, so
// a maximized window shows a full row instead of five cards and a hole.
func (a *app) gridCols() int {
	avail := a.winWidth() - sideW - pagePadX*2
	if avail < cardMinW {
		return 1
	}
	n := int((avail + cardGap) / (cardMinW + cardGap))
	if n < 1 {
		n = 1
	}
	if n > 9 {
		n = 9
	}
	return n
}

// cardWidth is the card width that fills the row exactly.
func (a *app) cardWidth() float32 {
	n := float32(a.gridCols())
	avail := a.winWidth() - sideW - pagePadX*2
	w := (avail - (n-1)*cardGap) / n
	if w < 120 {
		w = 120
	}
	if w > 260 {
		w = 260
	}
	return w
}

// epCols is how many episode buttons fit in a row.
func (a *app) epCols() int {
	avail := a.winWidth() - sideW - pagePadX*2
	n := int((avail + 8) / (64 + 8))
	if n < 4 {
		n = 4
	}
	if n > 18 {
		n = 18
	}
	return n
}

// sidebar is the fixed left rail: the app, the screens, the download queue.
func (a *app) sidebar(c *ui.Context) {
	ui.Column(c).Key("side").Width(sideW).FillHeight().Padding(14, 14).Gap(6).
		Background(colPanel).Children(func() {
		ui.Text(c, "MyHongguo").FontSize(19).Bold().TextColor(colText)
		ui.Text(c, "红果短剧 · 独立版").FontSize(11).TextColor(colDim)
		ui.Box(c).Key("side-gap").Height(12)

		items := []struct {
			key  string
			name string
			to   pageKind
		}{
			{"nav:discover", "发现", pageDiscover},
			{"nav:track", "历史", pageTrack},
			{"nav:downloads", "下载", pageDownloads},
			{"nav:plugins", "插件", pagePlugins},
		}
		for _, it := range items {
			b := ui.Button(c, it.name).Key(it.key).Width(168)
			if a.here(it.to) {
				b = b.Background(colAccent)
			}
			if b.Clicked() {
				a.act(command{kind: cmdNav, page: it.to})
			}
		}

		ui.Box(c).Key("side-spring").Grow(1)

		// a stopped episode can be picked up again from here
		if ep, ok := a.resumeEpisode(); ok && a.page != pagePlayer {
			if ui.Button(c, "▶ 继续播放 · 第"+itoa(ep.Index)+"集").Key("side-resume").
				Width(168).Clicked() {
				a.act(command{kind: cmdResume})
			}
		}

		// the queue, one line, always the same size so the layout never jumps
		run, queued, done, failed, total := a.dl.counts()
		line := "下载 · 空闲"
		switch {
		case run+queued > 0 && queued > 0:
			line = "下载 · " + itoa(run) + "/" + itoa(run+queued)
		case run > 0:
			line = "下载 · 进行中"
		case done > 0:
			line = "下载 · 完成 " + itoa(done)
		case total > 0:
			line = "下载 · 无任务"
		}
		if failed > 0 {
			line += " · 失败" + itoa(failed)
		}
		if ui.Button(c, line).Key("side-dl").Width(168).Clicked() {
			a.act(command{kind: cmdNav, page: pageDownloads})
		}
		if a.status != "" {
			ui.Text(c, cut(a.status, 22)).Key("side-status").FontSize(11).TextColor(colDim)
		} else {
			ui.Text(c, " ").Key("side-status").FontSize(11).TextColor(colDim)
		}
	})
}

// here reports whether p is the screen shown, or the one the current screen
// was opened from.
func (a *app) here(p pageKind) bool {
	switch p {
	case pageDiscover:
		return a.page == pageDiscover || a.page == pageDetail || a.page == pagePlayer
	}
	return a.page == p
}

// header is a page's title row.
func (a *app) header(c *ui.Context, key, title, sub string) {
	ui.Column(c).Key("hdr:"+key).Padding(pagePadX, 14).Gap(3).Children(func() {
		ui.Text(c, title).FontSize(22).Bold().TextColor(colText)
		if sub != "" {
			ui.Text(c, sub).FontSize(12).TextColor(colDim)
		}
	})
}

// card is one series: its cover, then its title and status. The whole column
// takes the click, not just the picture.
func (a *app) card(c *ui.Context, s hg.Series, i int) {
	// A series can repeat across pages, so its position, not its id, is what
	// keeps every key unique under one parent.
	k := s.ID + "#" + itoa(i)
	w := a.cardWidth()
	h := w * 1.335
	ui.Column(c).Key("card:" + k).Width(w).Gap(6).Children(func() {
		box := ui.Box(c).Key("card-cover:" + k).Width(w).Height(h).Radius(10).
			Clip().Background(colCard).Focusable()
		if box.Clicked() {
			a.act(command{kind: cmdOpenSeries, series: s})
		}
		box.Children(func() {
			if bmp := a.covers.get(s.CoverURL, 480); bmp != nil {
				ui.Image(c, bmp).Key("card-img:" + k).Fill().Fit(ui.Cover)
			} else {
				ui.Box(c).Key("card-wait:" + k).Fill().Center().Children(func() { ui.Spinner(c) })
			}
		})
		if t := strings.TrimSpace(s.Title); t != "" {
			ui.Text(c, t).Key("card-title:" + k).FontSize(13).TextColor(colText).NoWrap()
		}
		meta := s.DisplayStatus()
		if s.Score != "" {
			if meta != "" {
				meta += " · "
			}
			meta += s.Score
		}
		if meta != "" {
			ui.Text(c, meta).Key("card-meta:" + k).FontSize(11).TextColor(colDim).NoWrap()
		}
	})
}

// grid is a row of cards, as many as the window width holds.
func (a *app) grid(c *ui.Context, key string, items []hg.Series) {
	ui.Grid(c).Key(key).Columns(a.gridCols()).Gap(cardGap).Children(func() {
		for i, s := range items {
			a.card(c, s, i)
		}
	})
}

func joinNames(names []string, n int) string {
	out := ""
	for i, s := range names {
		if i >= n {
			break
		}
		if i > 0 {
			out += " / "
		}
		out += s
	}
	return out
}
