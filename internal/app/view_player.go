package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

// viewPlayer is the picture, the transport under it, and the way back.
func (a *app) viewPlayer(c *ui.Context) {
	p := a.pl
	if p == nil {
		ui.Column(c).Key("no-player").Fill().Center().Gap(10).Children(func() {
			msg := "没有正在播放的剧集"
			if a.resume != nil {
				msg = "已停止：" + cut(a.resume.series.Title, 18) + " · 第" + itoa(a.resume.ep.Index) + "集"
			}
			ui.Text(c, msg).Key("no-player-text").FontSize(14).TextColor(colDim)
			if a.resume != nil {
				if ui.Button(c, "继续播放").Key("no-player-resume").Width(120).Clicked() {
					a.act(command{kind: cmdResume})
				}
			}
			if ui.Button(c, "回到发现").Key("no-player-back").Width(120).Clicked() {
				a.act(command{kind: cmdBack})
			}
		})
		return
	}
	v := p.snapshot()
	ui.Column(c).Key("pl").Fill().Background(ui.RGB(0, 0, 0)).Children(func() {
		a.playerTop(c, v)
		ui.Box(c).Key("pl-stage").Grow(1).Children(func() {
			switch {
			case v.loading:
				ui.Column(c).Key("pl-loading").Fill().Center().Gap(8).Children(func() {
					ui.Spinner(c)
					ui.Text(c, "正在解析地址并解密").Key("pl-loading-text").FontSize(12).TextColor(colDim)
				})
			case v.err != "":
				a.playerError(c, p, v)
			case v.vp != nil:
				ui.Box(c).Key("pl-pic").Fill().Children(func() {
					ui.Video(c, v.vp).Key("pl-video").Fill().Fit(ui.Contain)
				})
			default:
				ui.Column(c).Key("pl-idle").Fill().Center().Children(func() {
					ui.Text(c, "准备中…").TextColor(colDim)
				})
			}
		})
		if v.vp != nil {
			a.playerControls(c, v)
		}
	})
}

// playerTop is where the episode is and the ways out of the player: going back
// returns to the series, it never closes the window.
func (a *app) playerTop(c *ui.Context, v playView) {
	name := v.series.Title
	if name == "" {
		name = a.det.Title
	}
	ui.Row(c).Key("pl-top").FillWidth().Height(56).Padding(14, 0).Gap(10).Children(func() {
		if ui.Button(c, "← 返回剧集").Key("pl-back").Width(108).Clicked() {
			a.act(command{kind: cmdBack})
		}
		ui.Column(c).Key("pl-names").Gap(1).Children(func() {
			ui.Text(c, cut(name, 26)).Key("pl-title").FontSize(14).TextColor(colText)
			line := "第" + itoa(v.ep.Index) + "集"
			if v.dimW > 0 && v.dimH > 0 {
				line += fmt.Sprintf(" · %dx%d", v.dimW, v.dimH)
			}
			ui.Text(c, line).Key("pl-sub").FontSize(11).TextColor(colDim)
		})
		ui.Box(c).Key("pl-top-spring").Grow(1)
		if v.vp != nil {
			if ui.Button(c, "下载本集").Key("pl-dl").Width(100).Clicked() {
				a.act(command{kind: cmdDownload, series: v.series, ep: v.ep})
			}
		}
		if ui.Button(c, "下载列表").Key("pl-dlpage").Width(100).Clicked() {
			a.act(command{kind: cmdNav, page: pageDownloads})
		}
	})
}

// playerError shows what went wrong, with the ways to fix it.
func (a *app) playerError(c *ui.Context, p *player, v playView) {
	ui.Column(c).Key("pl-err").Fill().Center().Padding(24).Gap(12).Children(func() {
		ui.Text(c, v.err).Key("pl-err-text").FontSize(13).TextColor(colWarn)
		if a.hevcHint {
			ui.Row(c).Key("pl-hevc").Gap(8).Children(func() {
				switch {
				case a.hevc.busy:
					ui.Button(c, fmt.Sprintf("安装中… %d%%", a.hevc.pct)).Key("pl-hevc-btn").
						Width(180).Disabled(true)
				case a.hevc.done:
					ui.Text(c, "扩展已装好，重试这一集").Key("pl-hevc-done").FontSize(12).TextColor(colGood)
				default:
					if ui.Button(c, "一键安装 HEVC 扩展").Key("pl-hevc-btn").Width(190).Clicked() {
						a.act(command{kind: cmdHevc})
					}
				}
			})
		}
		ui.Row(c).Key("pl-err-acts").Gap(8).Children(func() {
			if ui.Button(c, "重试").Key("pl-retry").Width(90).Clicked() {
				a.act(command{kind: cmdRetryPlay})
			}
			if ui.Button(c, "返回剧集").Key("pl-todetail").Width(100).Clicked() {
				a.act(command{kind: cmdBack})
			}
		})
	})
}

// playerControls is the transport under the picture: play, the two episodes
// beside it, the position, and the sound.
func (a *app) playerControls(c *ui.Context, v playView) {
	ui.Row(c).Key("pl-ctl").FillWidth().Height(64).Padding(14, 0).Gap(10).Children(func() {
		label := "暂停"
		if !v.playing {
			label = "播放"
		}
		if ui.Button(c, label).Key("pl-toggle").Width(76).Clicked() {
			a.act(command{kind: cmdToggle})
		}
		prevOK, nextOK := false, false
		if prev, ok := a.prevEpisode(v.ep); ok {
			prevOK = true
			if ui.Button(c, "上一集").Key("pl-prev").Width(76).Clicked() {
				a.act(command{kind: cmdPrev, ep: prev})
			}
		}
		if !prevOK {
			ui.Button(c, "上一集").Key("pl-prev-off").Width(76).Disabled(true)
		}
		if next, ok := a.nextEpisode(v.ep); ok {
			nextOK = true
			if ui.Button(c, "下一集").Key("pl-next").Width(76).Clicked() {
				a.act(command{kind: cmdNext, ep: next})
			}
		}
		if !nextOK {
			ui.Button(c, "下一集").Key("pl-next-off").Width(76).Disabled(true)
		}
		a.seek = v.pos.Seconds()
		span := v.dur.Seconds()
		if span <= 0 {
			span = 1
		}
		if ui.Slider(c.Key("pl-seek"), &a.seek, 0, span).Grow(1).Changed() {
			a.act(command{kind: cmdSeek, seek: time.Duration(a.seek * float64(time.Second))})
		}
		ui.Text(c, clock(v.pos)+" / "+clock(v.dur)).Key("pl-time").FontSize(12).TextColor(colDim)

		// the sound: a slider from silent to full, and one button that mutes
		vol := v.volume
		if vol < 0 {
			vol = 0
		}
		a.vol = clampVol(vol)
		if ui.Slider(c.Key("pl-vol"), &a.vol, 0, 1).Width(110).Changed() {
			a.act(command{kind: cmdVolume, vol: a.vol})
		}
		mute := "🔊"
		if v.muted || v.volume <= 0.01 {
			mute = "🔇"
		}
		if ui.Button(c, mute).Key("pl-mute").Width(56).Clicked() {
			a.act(command{kind: cmdMute})
		}
	})
}
