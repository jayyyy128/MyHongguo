package app

import (
	"github.com/egoist/mygo/ui"

	"myhongguo/internal/hg"
)

// ---- 发现 / 搜索（同一页） ----

// viewDiscover is one page that both browses and searches: the field on top
// only edits text, and nothing is fetched until it is submitted or the 搜索
// button is pressed, so the characters stay where they are typed.
func (a *app) viewDiscover(c *ui.Context) {
	// Enter anywhere on this page runs the query: with an IME or a stray focus
	// ring, the key would otherwise land on whichever button holds focus.
	ui.Column(c).Key("disc-page").Grow(1).FillWidth().Justify(ui.Start).AlignItems(ui.Stretch).
		OnShortcut(0, ui.KeyEnter, func() {
			a.act(command{kind: cmdSearch, q: a.qText})
		}).Children(func() {
		a.discoverBody(c)
	})
}

func (a *app) discoverBody(c *ui.Context) {
	sub := "红果短剧 · 公开接口 + 匿名设备身份"
	if a.searching && a.q != "" {
		sub = "搜索「" + a.q + "」· " + itoa(len(a.res)) + " 个结果"
	}
	a.header(c, "discover", "发现", sub)

	ui.Row(c).Key("disc-search").Padding(pagePadX, 0).Gap(10).Children(func() {
		field := ui.SearchField(c.Key("sfield"), &a.qText).Grow(1).Placeholder("搜索剧名，回车搜索")
		if field.Submitted() {
			a.act(command{kind: cmdSearch, q: a.qText})
		}
		if ui.Button(c, "搜索").Key("sbtn").Width(88).Clicked() {
			a.act(command{kind: cmdSearch, q: a.qText})
		}
		if a.searching {
			if ui.Button(c, "清除").Key("sclear").Width(76).Clicked() {
				a.act(command{kind: cmdClearSearch})
			}
		}
	})

	if !a.searching {
		ui.Row(c).Key("chans").Padding(pagePadX, 10).Gap(8).Children(func() {
			for _, ch := range discoverChannels {
				b := ui.Button(c, ch).Key("ch:" + ch).Width(78)
				if a.ch == ch {
					b = b.Background(colAccent)
				}
				if b.Clicked() {
					a.act(command{kind: cmdChannel, ch: ch})
				}
			}
		})
	}

	if a.searching {
		a.searchResults(c)
		return
	}
	a.discoverList(c)
}

// searchResults is the grid a submitted query produced.
func (a *app) searchResults(c *ui.Context) {
	if a.resBusy {
		ui.Row(c).Key("sbusy").Padding(pagePadX, 10).Gap(8).Children(func() {
			ui.Spinner(c)
			ui.Text(c, " 正在搜索").FontSize(12).TextColor(colDim)
		})
	}
	if a.resErr != "" {
		ui.Text(c, a.resErr).Key("serr").FontSize(12).TextColor(colDim).Padding(pagePadX, 6)
	}
	ui.Box(c).Key("sres-body").Grow(1).Children(func() {
		ui.Scroll(c).Key("sres-scroll").Fill().Padding(pagePadX, 8).Children(func() {
			if len(a.res) == 0 {
				if !a.resBusy && a.resErr == "" {
					ui.Text(c, "输入剧名后按回车，或点「搜索」").FontSize(12).TextColor(colDim)
				}
				return
			}
			a.grid(c, "sgrid", a.res)
		})
	})
}

// discoverList is the channel grid.
func (a *app) discoverList(c *ui.Context) {
	if a.discErr != "" {
		ui.Text(c, a.discErr).Key("disc-err").FontSize(12).TextColor(colWarn).Padding(pagePadX, 8)
	}
	ui.Box(c).Key("disc-body").Grow(1).Children(func() {
		ui.Scroll(c).Key("disc-scroll").Fill().Padding(pagePadX, 8).Children(func() {
			if len(a.disc) == 0 && a.discBusy {
				ui.Row(c).Key("disc-busy").FillWidth().Height(140).Center().Children(func() {
					ui.Spinner(c)
					ui.Text(c, " 正在加载").TextColor(colDim)
				})
				return
			}
			if len(a.disc) == 0 {
				ui.Text(c, "没有内容，点下面的「重新加载」再试").Key("disc-empty").FontSize(12).TextColor(colDim)
				if ui.Button(c, "重新加载").Key("disc-retry").Width(120).Clicked() {
					a.act(command{kind: cmdLoadMore})
				}
				return
			}
			a.grid(c, "disc-grid", a.disc)
			ui.Row(c).Key("disc-more").FillWidth().Padding(0, 18).Center().Children(func() {
				if a.discBusy {
					ui.Row(c).Key("disc-more-busy").Gap(8).Children(func() {
						ui.Spinner(c)
						ui.Text(c, " 加载中").FontSize(12).TextColor(colDim)
					})
					return
				}
				if a.discMore {
					if ui.Button(c, "加载更多").Key("disc-more-btn").Width(120).Clicked() {
						a.act(command{kind: cmdLoadMore})
					}
					return
				}
				ui.Text(c, "已经到底了").FontSize(11).TextColor(colDim)
			})
		})
	})
}

// ---- 追剧 ----

func (a *app) viewTrack(c *ui.Context) {
	a.header(c, "track", "历史", "看过的剧按时间排在前面，进度只存在本机")
	if a.hist == nil {
		ui.Text(c, "历史文件打不开").Key("track-none").TextColor(colWarn).Padding(pagePadX, 0)
		return
	}
	ui.Box(c).Key("track-body").Grow(1).Children(func() {
		ui.Scroll(c).Key("track-scroll").Fill().Padding(pagePadX, 8).Children(func() {
			if len(a.tFavs) > 0 {
				ui.Text(c, "收藏").Key("track-fav-title").FontSize(15).Bold().TextColor(colText).Padding(0, 8)
				ui.Grid(c).Key("fav-grid").Columns(a.gridCols()).Gap(cardGap).Children(func() {
					for _, e := range a.tFavs {
						a.trackCard(c, e)
					}
				})
				ui.Box(c).Key("track-gap").Height(18)
			}
			ui.Text(c, "最近观看").Key("track-recent-title").FontSize(15).Bold().TextColor(colText).Padding(0, 8)
			if len(a.tRecent) == 0 {
				ui.Text(c, "还没有看过的剧").Key("track-empty").FontSize(12).TextColor(colDim).Padding(0, 6)
				return
			}
			ui.Grid(c).Key("recent-grid").Columns(a.gridCols()).Gap(cardGap).Children(func() {
				for _, e := range a.tRecent {
					a.trackCard(c, e)
				}
			})
		})
	})
}

// trackCard is a history entry as a card, with its progress under the title.
func (a *app) trackCard(c *ui.Context, e hg.WatchEntry) {
	w := a.cardWidth()
	h := w * 1.335
	chars := max(8, int(w/13))
	ui.Column(c).Key("tc:" + e.SeriesID).Width(w).Gap(6).Children(func() {
		box := ui.Box(c).Key("tc-cover:" + e.SeriesID).Width(w).Height(h).Radius(10).
			Clip().Background(colCard).Focusable()
		if box.Clicked() {
			a.act(command{kind: cmdOpenSeries, series: hg.Series{
				ID: e.SeriesID, Title: e.Title, CoverURL: e.CoverURL, EpisodeCount: e.EpisodeCount,
			}})
		}
		box.Children(func() {
			if bmp := a.covers.get(e.CoverURL, 480); bmp != nil {
				ui.Image(c, bmp).Key("tc-img:" + e.SeriesID).Fill().Fit(ui.Cover)
			} else {
				ui.Box(c).Key("tc-wait:" + e.SeriesID).Fill().Center().Children(func() { ui.Spinner(c) })
			}
		})
		ui.Text(c, cut(e.Title, chars)).Key("tc-title:" + e.SeriesID).FontSize(13).TextColor(colText)
		line := "看至第" + itoa(e.EpisodeIndex) + "集"
		if e.Position > 0 {
			line += " · " + clock(e.Position)
		}
		if e.Favorited {
			line += " · 追"
		}
		ui.Text(c, line).Key("tc-meta:" + e.SeriesID).FontSize(11).TextColor(colDim)
	})
}

// ---- 详情 ----

func (a *app) viewDetail(c *ui.Context) {
	s := a.det
	ui.Row(c).Key("dhead").FillWidth().Padding(pagePadX, 16).Gap(18).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Key("dcover").Width(150).Height(200).Radius(10).Clip().Background(colCard).Children(func() {
			if bmp := a.covers.get(s.CoverURL, 640); bmp != nil {
				ui.Image(c, bmp).Key("dcover-img").Fill().Fit(ui.Cover)
			} else {
				ui.Box(c).Key("dcover-wait").Fill().Center().Children(func() { ui.Spinner(c) })
			}
		})
		ui.Column(c).Key("dinfo").Grow(1).Gap(8).Children(func() {
			ui.Row(c).Key("dtitle-row").FillWidth().Gap(12).Children(func() {
				ui.Text(c, s.Title).Key("dtitle").FontSize(22).Bold().TextColor(colText)
				ui.Box(c).Key("dtitle-spring").Grow(1)
				if ui.Button(c, "← 返回").Key("dback").Width(96).Clicked() {
					a.act(command{kind: cmdBack})
				}
			})
			meta := s.DisplayStatus()
			if s.Score != "" {
				if meta != "" {
					meta += " · "
				}
				meta += s.Score
			}
			if s.Category != "" {
				meta += " · " + s.Category
			}
			if len(s.Actors) > 0 {
				meta += " · " + cut(joinNames(s.Actors, 3), 30)
			}
			if meta != "" {
				ui.Text(c, meta).Key("dmeta").FontSize(12).TextColor(colDim)
			}
			if s.Abstract != "" {
				ui.Text(c, cut(s.Abstract, 140)).Key("dabs").FontSize(12).TextColor(colDim)
			}
			ui.Row(c).Key("dacts").Gap(8).Children(func() {
				if a.epsBusy && len(a.eps) == 0 {
					ui.Row(c).Key("dbusy").Gap(6).Children(func() {
						ui.Spinner(c)
						ui.Text(c, "读取剧集").TextColor(colDim).FontSize(12)
					})
					return
				}
				if len(a.eps) == 0 {
					if ui.Button(c, "重新加载剧集").Key("dreload").Width(140).Clicked() {
						a.act(command{kind: cmdRetryDetail})
					}
					return
				}
				first := a.eps[0]
				label := "▶ 播放第1集"
				if ent, ok := a.hist.Get(s.ID); ok {
					for _, ep := range a.eps {
						if ep.ID == ent.EpisodeID {
							first = ep
							label = "▶ 继续第" + itoa(ep.Index) + "集"
						}
					}
				}
				if ui.Button(c, label).Key("dplay").Width(130).Clicked() {
					a.act(command{kind: cmdPlay, series: s, ep: first})
				}
				// Download a range instead of the whole series: two numbers,
				// both ends included, typed by hand. 1 and 20 takes 1..20.
				ui.Text(c, "下载").Key("dlrange-l").FontSize(12).TextColor(colDim).NoWrap()
				f := ui.TextInput(c.Key("dlfrom"), &a.fromEpS).Width(64)
				if f.Submitted() {
					a.act(command{kind: cmdDownloadRange})
				}
				ui.Text(c, "到").Key("dlrange-m").FontSize(12).TextColor(colDim).NoWrap()
				t := ui.TextInput(c.Key("dlto"), &a.toEpS).Width(64)
				if t.Submitted() {
					a.act(command{kind: cmdDownloadRange})
				}
				ui.Text(c, "集").Key("dlrange-u").FontSize(12).TextColor(colDim).NoWrap()
				if ui.Button(c, "下载这一段").Key("dlrange").Width(112).Clicked() {
					a.act(command{kind: cmdDownloadRange})
				}
				if ui.Button(c, "全部 "+itoa(len(a.eps))).Key("dlall").Width(96).Clicked() {
					a.act(command{kind: cmdRangeAll})
				}
				// 集数合并, when installed: join the range into files of N.
				if a.st.MergePlugin {
					cb := ui.Checkbox(c.Key("dlmerge"), &a.st.MergeOn, "下载后合并")
					if cb.Changed() {
						a.act(command{kind: cmdSaveSettings})
					}
					ui.Text(c, "每").Key("dlper-l").FontSize(12).TextColor(colDim).NoWrap()
					pf := ui.TextInput(c.Key("dlper"), &a.mergePerS).Width(56)
					if pf.Submitted() {
						a.act(command{kind: cmdSetMergePer})
					}
					ui.Text(c, "集一段").Key("dlper-r").FontSize(12).TextColor(colDim).NoWrap()
				}
			})
		})
	})
	if a.epsErr != "" {
		ui.Text(c, a.epsErr).Key("derr").FontSize(12).TextColor(colWarn).Padding(pagePadX, 0)
	}
	ui.Box(c).Key("dbody").Grow(1).Children(func() {
		ui.Scroll(c).Key("dscroll").Fill().Padding(pagePadX, 8).Children(func() {
			ui.Row(c).Key("ephead").FillWidth().Padding(0, 6).Gap(12).Children(func() {
				ui.Text(c, "选集 · 共"+itoa(len(a.eps))+"集").Key("epcount").FontSize(15).Bold().TextColor(colText)
				if a.epLimit < len(a.eps) {
					if ui.Button(c, "显示全部").Key("epexpand").Width(100).Clicked() {
						a.act(command{kind: cmdExpandEps})
					}
					ui.Text(c, "已显示前 "+itoa(a.epLimit)+" 集").Key("ephint").FontSize(11).TextColor(colDim)
				}
			})
			limit := a.epLimit
			if limit <= 0 || limit > len(a.eps) {
				limit = len(a.eps)
			}
			ui.Grid(c).Key("epgrid").Columns(a.epCols()).Gap(8).Children(func() {
				for i, ep := range a.eps {
					if i >= limit {
						break
					}
					b := ui.Button(c, itoa(ep.Index)).Key("ep:" + ep.ID).Width(64)
					if cur := a.currentEpID(); cur != "" && cur == ep.ID {
						b = b.Background(colAccent)
					}
					if b.Clicked() {
						a.act(command{kind: cmdPlay, series: s, ep: ep})
					}
				}
			})
		})
	})
}

// currentEpID is the episode the player is on, if any.
func (a *app) currentEpID() string {
	if a.pl == nil {
		return ""
	}
	return a.pl.episode().ID
}
