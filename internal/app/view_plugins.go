package app

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/ui"
)

// viewPlugins lists the optional extras. Nothing here is required: the app
// browses, plays and downloads without any of them, and a plugin only starts
// asking for disk when the user installs it.
func (a *app) viewPlugins(c *ui.Context) {
	sub := "用一个装一个；不装也能正常看剧、下载"
	if a.st.MergePlugin {
		sub = "已安装：集数合并"
	}
	a.header(c, "plugins", "插件", sub)

	ui.Box(c).Key("plug-body").Grow(1).Children(func() {
		ui.Scroll(c).Key("plug-scroll").Fill().Padding(pagePadX, 8).Children(func() {
			ui.Column(c).Key("plug-list").FillWidth().Gap(12).Children(func() {
				a.mergePluginCard(c)
			})
		})
	})
}

// mergePluginCard is the 集数合并 entry: its own state, its dependency, and
// the switches that decide what the detail page does.
func (a *app) mergePluginCard(c *ui.Context) {
	installed := a.st.MergePlugin
	ui.Column(c).Key("plug-merge").FillWidth().Padding(16, 14).Gap(8).
		Background(colPanel).Radius(10).Children(func() {
		ui.Row(c).Key("plug-merge-head").FillWidth().Gap(10).Children(func() {
			ui.Text(c, "集数合并").Key("plug-merge-name").FontSize(16).Bold().TextColor(colText)
			if installed {
				ui.Text(c, "已安装").Key("plug-merge-state").FontSize(11).TextColor(colGood)
			} else {
				ui.Text(c, "未安装").Key("plug-merge-state").FontSize(11).TextColor(colDim)
			}
		})
		ui.Text(c, "把下载下来的连续集数用 ffmpeg 合成一个文件，省得手动拼接。").
			Key("plug-merge-desc").FontSize(12).TextColor(colDim)
		ui.Text(c, "例：下载第 1–24 集、每 5 集合并 → 1-5、6-10、11-15、16-20、21-24 共 5 个文件；"+
			"最后一段有几集合几集，不补齐。").
			Key("plug-merge-eg").FontSize(12).TextColor(colDim)
		ui.Text(c, "合并结果写到：<下载目录>\\<剧名>\\合并\\，原始分集文件保留不删。").
			Key("plug-merge-out").FontSize(12).TextColor(colDim)

		// dependency line: found, downloading, or missing
		ff := a.findFFmpeg()
		switch {
		case a.ffBusy.Load():
			total := a.ffTotal.Load()
			done := a.ffDone.Load()
			pct := 0.0
			if total > 0 {
				pct = float64(done) / float64(total)
			}
			line := fmt.Sprintf("依赖 ffmpeg：正在下载 %s / %s", mb(done), mb(total))
			if total <= 0 {
				line = fmt.Sprintf("依赖 ffmpeg：正在下载 %s", mb(done))
			}
			ui.Text(c, line).Key("plug-merge-ff").FontSize(12).TextColor(colWarn)
			ui.Box(c).Key("plug-merge-bar").Width(320).Height(6).Radius(3).Children(func() {
				ui.Progress(c, pct).Key("plug-merge-prog").Fill()
			})
		case ff != "":
			ui.Text(c, "依赖 ffmpeg：已就绪 · "+ff).Key("plug-merge-ff").FontSize(12).TextColor(colGood)
		case installed:
			ui.Text(c, "依赖 ffmpeg：未检测到，可点「重新检测」或「安装 ffmpeg」").
				Key("plug-merge-ff").FontSize(12).TextColor(colWarn)
		default:
			ui.Text(c, "依赖 ffmpeg：安装插件时自动检测，缺了就自动下载（国内镜像 29–37 MB，全程不需要梯子）").
				Key("plug-merge-ff").FontSize(12).TextColor(colDim)
		}
		if ff == "" {
			ui.Text(c, "下载源（全部国内）：华为云 / 清华 / 阿里云 PyPI 的 ffmpeg 9.0 wheel · 37 MB，"+
				"npmmirror 的 ffmpeg 6.1 / 6.0 gz · 29–30 MB。五个源并行测速取最快，低于 0.8 MB/s 的不启动。").
				Key("plug-merge-src").FontSize(11).TextColor(colDim)
		}
		if a.ffNote != "" {
			ui.Text(c, a.ffNote).Key("plug-merge-note").FontSize(11).TextColor(colDim)
		}

		ui.Row(c).Key("plug-merge-acts").FillWidth().Gap(8).Children(func() {
			if !installed {
				if ui.Button(c, "安装插件").Key("plug-install").Width(110).Clicked() {
					a.act(command{kind: cmdPluginInstall})
				}
			} else {
				if ui.Button(c, "卸载插件").Key("plug-uninstall").Width(110).Clicked() {
					a.act(command{kind: cmdPluginUninstall})
				}
				if ff == "" && !a.ffBusy.Load() {
					if ui.Button(c, "安装 ffmpeg").Key("plug-ffget").Width(120).Clicked() {
						a.act(command{kind: cmdFFmpegInstall})
					}
				}
				if ui.Button(c, "重新检测").Key("plug-ffcheck").Width(100).Disabled(a.ffBusy.Load()).Clicked() {
					a.act(command{kind: cmdFFmpegCheck})
				}
			}
		})

		// what the detail page will do by default, and how big one file is
		if installed {
			ui.Row(c).Key("plug-merge-opts").FillWidth().Gap(10).Children(func() {
				cb := ui.Checkbox(c.Key("plug-defon"), &a.st.MergeOn, "剧集页默认勾选「下载后合并」")
				if cb.Changed() {
					a.act(command{kind: cmdSaveSettings})
				}
				ui.Text(c, "每").Key("plug-per-l").FontSize(12).TextColor(colDim)
				f := ui.TextInput(c.Key("plug-per"), &a.mergePerS).Width(64)
				// Submit only: applying on every keystroke turns "10" into 1
				// and then 0 while it is being typed. The value in the box is
				// also read at download time, so an uncommitted edit still wins.
				if f.Submitted() {
					a.act(command{kind: cmdSetMergePer})
				}
				ui.Text(c, "集合成一个文件").Key("plug-per-r").FontSize(12).TextColor(colDim)
			})
		}

		if a.mergeBusy || a.mergeNote != "" {
			ui.Text(c, a.mergeNote).Key("plug-merge-run").FontSize(12).TextColor(colText)
		}
		ui.Text(c, "合并用的 ffmpeg 参数：concat 直连优先，音画参数不一致时自动改重编码（libx264 + aac）。").
			Key("plug-merge-how").FontSize(11).TextColor(colDim)
	})
}

// mb formats a byte count for the progress line.
func mb(n int64) string {
	if n <= 0 {
		return "0 MB"
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// mergeOutDir is where merged files land for a series, shown in messages.
func (a *app) mergeOutDir(series string) string {
	return filepath.Join(a.dl.dirNow(), safeName(series), "合并")
}
