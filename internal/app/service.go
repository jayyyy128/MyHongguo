package app

import (
	"bytes"
	"fmt"
	"image"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/gen2brain/h265/heic"
)

// The window's palette: one dark theme, no light one to keep the code small.
var (
	colBg     ui.Color = ui.RGB(15, 16, 19)
	colPanel  ui.Color = ui.RGB(21, 22, 26)
	colCard   ui.Color = ui.RGB(31, 32, 37)
	colText   ui.Color = ui.RGB(236, 236, 241)
	colDim    ui.Color = ui.RGB(138, 140, 150)
	colAccent ui.Color = ui.RGB(240, 68, 82)
	colWarn   ui.Color = ui.RGB(232, 176, 82)
	colGood   ui.Color = ui.RGB(96, 200, 132)
)

// readAll is the bytes as a reader, for image.Decode.
func readAll(b []byte) *bytes.Reader { return bytes.NewReader(b) }

// coverCache keeps decoded covers in memory, a bounded number of them, and
// loads the rest a few at a time.
type coverCache struct {
	mu    sync.Mutex
	m     map[string]*ui.Bitmap
	bad   map[string]bool
	busy  map[string]bool
	order []string
	fetch func(url string) ([]byte, error)
	post  func()
}

const coverKeep = 120

func newCoverCache(fetch func(string) ([]byte, error), post func()) *coverCache {
	return &coverCache{
		m:     map[string]*ui.Bitmap{},
		bad:   map[string]bool{},
		busy:  map[string]bool{},
		fetch: fetch,
		post:  post,
	}
}

// get returns the cover at url, nil while it loads or if it failed; asking
// starts the load.
func (cc *coverCache) get(url string, edge int) *ui.Bitmap {
	if url == "" {
		return nil
	}
	key := fmt.Sprintf("%s@%d", url, edge)
	cc.mu.Lock()
	if b, ok := cc.m[key]; ok {
		cc.mu.Unlock()
		return b
	}
	if cc.bad[key] || cc.busy[key] {
		cc.mu.Unlock()
		return nil
	}
	cc.busy[key] = true
	cc.mu.Unlock()
	go func() {
		data, err := cc.fetch(url)
		var bmp *ui.Bitmap
		if err == nil {
			if img, derr := decodeCover(data, edge); derr == nil && img != nil {
				bmp = ui.NewBitmap(img)
			}
		}
		cc.mu.Lock()
		delete(cc.busy, key)
		if bmp == nil {
			cc.bad[key] = true
		} else {
			cc.m[key] = bmp
			cc.order = append(cc.order, key)
			for len(cc.order) > coverKeep {
				old := cc.order[0]
				cc.order = cc.order[1:]
				delete(cc.m, old)
			}
		}
		cc.mu.Unlock()
		if bmp != nil && cc.post != nil {
			cc.post()
		}
	}()
	return nil
}

// decodeHEIC decodes an HEIC/HEIF cover in pure Go, as Hongguo serves them.
func decodeHEIC(data []byte, maxEdge int) (image.Image, error) {
	cfg, err := heic.DecodeConfig(readAll(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 24<<20 {
		return nil, fmt.Errorf("heic: bad dimensions %dx%d", cfg.Width, cfg.Height)
	}
	img, err := heic.Decode(readAll(data))
	if err != nil {
		return nil, err
	}
	return scaleCover(img, maxEdge), nil
}
