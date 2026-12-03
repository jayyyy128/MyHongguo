package app

// Merging a downloaded range into files of N episodes each: the pieces come
// from the download queue, the join is ffmpeg's concat demuxer, and the parts
// stay on disk. 1..24 in fives gives 1-5, 6-10, 11-15, 16-20 and 21-24 — the
// last group is whatever is left.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"myhongguo/internal/hg"
)

// mergeGroup is one output file: the episodes from..to, both included.
type mergeGroup struct {
	from, to int
	tasks    []int64
}

// mergeJob is a range being downloaded that will be joined at the end.
type mergeJob struct {
	series string // folder-safe series name
	folder string // <下载目录>\<剧名>
	groups []mergeGroup
}

// planGroups cuts from..to into runs of per episodes.
func planGroups(from, to, per int) []mergeGroup {
	if per < 2 {
		per = 5
	}
	var out []mergeGroup
	for start := from; start <= to; start += per {
		end := start + per - 1
		if end > to {
			end = to
		}
		out = append(out, mergeGroup{from: start, to: end})
	}
	return out
}

// startMergeJob hands a job to the worker, which waits for the downloads and
// then joins each group in turn.
func (a *app) startMergeJob(series hg.Series, from, to int, ids []int64, per int) {
	if len(ids) != to-from+1 {
		a.logf("merge: %d ids for %d episodes, skipped", len(ids), to-from+1)
		return
	}
	name := series.Title
	if name == "" {
		name = "红果短剧"
	}
	name = safeName(name)
	groups := planGroups(from, to, per)
	for i := range groups {
		g := &groups[i]
		for ep := g.from; ep <= g.to; ep++ {
			g.tasks = append(g.tasks, ids[ep-from])
		}
	}
	// A group of one episode has nothing to join.
	kept := groups[:0]
	for _, g := range groups {
		if len(g.tasks) > 1 {
			kept = append(kept, g)
		}
	}
	if len(kept) == 0 {
		a.setStatus("这段只有 1 集，没有需要合并的")
		return
	}
	job := mergeJob{
		series: name,
		folder: filepath.Join(a.dl.dirNow(), name),
		groups: kept,
	}
	a.mergeBusy = true
	a.mergeNote = fmt.Sprintf("等待下载完成，然后合并 %d 段", len(kept))
	a.logf("merge plan %s: %d groups of %d from %d..%d", name, len(kept), per, from, to)
	go a.runMerge(job)
}

// runMerge waits for every piece of the job, then joins the groups that are
// complete. A group with a failed or cancelled piece is reported, not guessed
// at: half a file is worse than none.
func (a *app) runMerge(job mergeJob) {
	defer func() {
		a.post(func() {
			a.mergeBusy = false
			a.invalidate()
		})
	}()
	waitTaskGroup(a, job.groups)

	ff := a.ffmpegReady()
	if ff == "" {
		a.post(func() {
			a.mergeNote = "没有可用的 ffmpeg，合并已跳过"
			a.setStatus("缺少 ffmpeg，合并跳过")
		})
		a.logf("merge: ffmpeg missing")
		return
	}
	outDir := filepath.Join(job.folder, "合并")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		a.logf("merge mkdir %s: %v", outDir, err)
	}

	done, failed := 0, 0
	for _, g := range job.groups {
		var files []string
		for _, id := range g.tasks {
			if st, _, _, _, _ := a.dl.stat(id); st != dlDone {
				files = nil
				break
			}
			p := a.dl.pathOf(id)
			if p == "" {
				files = nil
				break
			}
			files = append(files, p)
		}
		if len(files) < 2 {
			failed++
			a.logf("merge skip %d-%d: pieces missing", g.from, g.to)
			a.post(func() {
				a.mergeNote = fmt.Sprintf("第%d-%d集有文件缺失，已跳过", g.from, g.to)
			})
			continue
		}
		out := filepath.Join(outDir, fmt.Sprintf("%s 第%02d-%02d集.mp4", job.series, g.from, g.to))
		a.post(func() {
			a.mergeNote = fmt.Sprintf("正在合并 第%d-%d集 → %s", g.from, g.to, filepath.Base(out))
		})
		if err := concatWithFFmpeg(ff, files, out); err != nil {
			failed++
			a.logf("merge fail %d-%d: %v", g.from, g.to, err)
			a.post(func() {
				a.mergeNote = fmt.Sprintf("第%d-%d集合并失败：%s", g.from, g.to, shortErr(err))
			})
			continue
		}
		done++
		if fi, err := os.Stat(out); err == nil {
			a.logf("merge done %s (%.1f MB)", filepath.Base(out), float64(fi.Size())/(1<<20))
		}
	}
	a.post(func() {
		switch {
		case done > 0 && failed == 0:
			a.mergeNote = fmt.Sprintf("合并完成，%d 个文件在 %s", done, outDir)
			a.setStatus("合并完成：" + itoa(done) + " 个文件")
		case done > 0:
			a.mergeNote = fmt.Sprintf("合并完成 %d 个，失败 %d 个，见日志", done, failed)
			a.setStatus("合并部分完成")
		default:
			a.mergeNote = "没有合并成功，见日志"
			a.setStatus("合并失败，见日志")
		}
	})
}

// waitTaskGroup blocks until every episode of the job has stopped moving, so
// the join never reads a file still being written.
func waitTaskGroup(a *app, groups []mergeGroup) {
	for {
		pending := false
		for _, g := range groups {
			for _, id := range g.tasks {
				switch st, _, _, _, _ := a.dl.stat(id); st {
				case dlQueued, dlRunning:
					pending = true
				}
			}
		}
		if !pending {
			return
		}
		time.Sleep(700 * time.Millisecond)
	}
}

// concatWithFFmpeg joins files with the concat demuxer. A plain stream copy is
// tried first; if the parts disagree on codec parameters, the same join is
// re-encoded so the user still gets one file.
func concatWithFFmpeg(ff string, files []string, out string) error {
	list, err := os.CreateTemp("", "mh-concat-*.txt")
	if err != nil {
		return err
	}
	listPath := list.Name()
	defer os.Remove(listPath)
	var b strings.Builder
	for _, f := range files {
		p := strings.ReplaceAll(f, `\`, "/")
		b.WriteString("file '")
		b.WriteString(strings.ReplaceAll(p, "'", `'\''`))
		b.WriteString("'\n")
	}
	if _, err := list.WriteString(b.String()); err != nil {
		list.Close()
		return err
	}
	list.Close()

	copyErr := runFFmpeg(ff,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "concat", "-safe", "0", "-i", listPath,
		"-c", "copy", "-movflags", "+faststart", out)
	if copyErr == nil {
		return nil
	}
	os.Remove(out)
	encErr := runFFmpeg(ff,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "concat", "-safe", "0", "-i", listPath,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "20",
		"-c:a", "aac", "-b:a", "192k", "-movflags", "+faststart", out)
	if encErr != nil {
		os.Remove(out)
		return fmt.Errorf("直连失败（%v），重编码也失败（%v）", copyErr, encErr)
	}
	return nil
}

func runFFmpeg(ff string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ff, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 200 {
			msg = msg[len(msg)-200:]
		}
		if msg != "" {
			return fmt.Errorf("%v: %s", err, msg)
		}
		return err
	}
	return nil
}
