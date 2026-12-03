package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

// viewDownloads is the queue: what is going, what is done, what failed, and
// where the files go.
func (a *app) viewDownloads(c *ui.Context) {
	d := a.dl
	run, queued, done, failed, total := d.counts()
	dir := d.dirNow()
	sub := dir
	if total > 0 {
		sub = fmt.Sprintf("%s · 共 %d 个任务，完成 %d，失败 %d", dir, total, done, failed)
		if run+queued > 0 {
			sub += fmt.Sprintf("，进行 %d", run+queued)
		}
	}
	a.header(c, "downloads", "下载", sub)

	ui.Row(c).Key("dl-acts").Padding(pagePadX, 0).Gap(8).Children(func() {
		if ui.Button(c, "选择文件夹").Key("dl-pick").Width(110).Clicked() {
			a.act(command{kind: cmdPickDir})
		}
		if ui.Button(c, "打开文件夹").Key("dl-open").Width(110).Clicked() {
			a.act(command{kind: cmdOpenFolder})
		}
		if ui.Button(c, "全部取消").Key("dl-cancel").Width(100).Disabled(run+queued == 0).Clicked() {
			a.act(command{kind: cmdCancelAll})
		}
		if ui.Button(c, "重试失败").Key("dl-retry").Width(100).Disabled(failed == 0).Clicked() {
			a.act(command{kind: cmdRetryFailed})
		}
		if ui.Button(c, "清除已完成").Key("dl-clear").Width(110).Disabled(done == 0).Clicked() {
			a.act(command{kind: cmdClearDone})
		}
	})
	ui.Text(c, "文件保存到："+dir).Key("dl-dir").FontSize(11).TextColor(colDim).
		Padding(pagePadX, 8)

	rows := d.list()
	ui.Box(c).Key("dl-body").Grow(1).Children(func() {
		ui.Scroll(c).Key("dl-scroll").Fill().Padding(pagePadX, 4).Children(func() {
			if len(rows) == 0 {
				ui.Column(c).Key("dl-empty").Gap(6).Children(func() {
					ui.Text(c, "还没有下载任务。").Key("dl-empty-1").FontSize(13).TextColor(colText)
					ui.Text(c, "在剧集页填好起止集数点「下载这一段」，或在播放页点「下载本集」，解密后的成片会写到上面那个目录。").
						Key("dl-empty-2").FontSize(12).TextColor(colDim)
				})
				return
			}
			ui.Column(c).Key("dl-list").FillWidth().Gap(8).Children(func() {
				for _, r := range rows {
					a.dlRow(c, r)
				}
			})
		})
	})
}

// dlRow is one task: what it is, how far it got, and what can be done to it.
func (a *app) dlRow(c *ui.Context, r dlRow) {
	id := itoa(int(r.ID))
	barW := min(280, max(120, a.winWidth()-sideW-(a.winWidth()*0.5)))
	ui.Row(c).Key("dl-row:"+id).FillWidth().Padding(12, 10).Gap(12).
		Background(colPanel).Radius(8).Children(func() {
		ui.Column(c).Key("dl-info:" + id).Width(400).Gap(3).Children(func() {
			ui.Text(c, cut(r.Series+" · "+r.Title, 42)).Key("dl-name:" + id).FontSize(13).TextColor(colText)
			line := r.State.String()
			switch r.State {
			case dlRunning:
				if r.Total > 0 {
					pct := r.Done * 100 / max(r.Total, 1)
					line = fmt.Sprintf("%s / %s · %d%%", bytesText(r.Done), bytesText(r.Total), pct)
				} else {
					line = "下载中 " + bytesText(r.Done)
				}
			case dlQueued:
				line = "等待中"
			case dlDone:
				line = "完成 · " + bytesText(r.Done)
			case dlFailed:
				line = "失败：" + r.Err
			case dlCanceled:
				line = "已取消"
			}
			ui.Text(c, cut(line, 88)).Key("dl-state:" + id).FontSize(11).TextColor(colDim)
		})
		ui.Box(c).Key("dl-bar:" + id).Width(barW).Height(6).Radius(3).
			Background(colCard).Children(func() {
			w := barW * min(max(r.Pct, 0), 1)
			if w > 0 {
				ui.Box(c).Key("dl-bar-fill:" + id).Width(w).Height(6).Radius(3).Background(colAccent)
			}
		})
		ui.Box(c).Key("dl-spring:" + id).Grow(1)
		switch r.State {
		case dlQueued, dlRunning:
			if ui.Button(c, "取消").Key("dl-x:" + id).Width(64).Clicked() {
				a.act(command{kind: cmdCancelTask, task: r.ID})
			}
		case dlDone:
			if ui.Button(c, "打开位置").Key("dl-p:" + id).Width(88).Clicked() {
				a.act(command{kind: cmdReveal, task: r.ID})
			}
		case dlFailed, dlCanceled:
			if ui.Button(c, "重试").Key("dl-r:" + id).Width(64).Clicked() {
				a.act(command{kind: cmdRetryFailed})
			}
		}
	})
}
