package main

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

type viewMode int

const (
	modeLive viewMode = iota
	modeResult
	modeGallery
)

// Pokédex-inspired high-contrast dark palette
var (
	colBg       = color.RGBA{10, 14, 22, 255}
	colBar      = color.RGBA{10, 14, 22, 195}
	colCard     = color.RGBA{18, 25, 38, 228}
	colCyan     = color.RGBA{0, 229, 255, 255}
	colAmber    = color.RGBA{255, 196, 0, 255}
	colRed      = color.RGBA{255, 72, 72, 255}
	colGreen    = color.RGBA{56, 232, 130, 255}
	colWhite    = color.RGBA{242, 246, 252, 255}
	colMuted    = color.RGBA{152, 168, 192, 255}
	colBlackDim = color.RGBA{0, 0, 0, 160}
)

var boxPalette = []color.RGBA{
	{0, 229, 255, 255},
	{56, 232, 130, 255},
	{255, 196, 0, 255},
	{255, 102, 178, 255},
	{120, 170, 255, 255},
	{255, 128, 64, 255},
}

type App struct {
	fb      *Framebuffer
	input   *Input
	cam     *Camera
	det     *Detector
	history *History

	mode       viewMode
	running    bool
	statusText string
	statusTil  time.Time
	flashTil   time.Time

	// Camera zoom levels (1.0x - 2.0x lossless on 640x340 capture, 3.0x - 4.0x digital)
	zoomIdx int

	// Result view state
	snapImg  image.Image
	snapDets []Detection
	snapMS   int
	busy     bool

	// Gallery view state
	galIdx int
	galImg image.Image
	galID  string
}

func (a *App) setToast(msg string, dur time.Duration) {
	a.statusText = msg
	a.statusTil = time.Now().Add(dur)
}

func (a *App) currentZoom() float32 {
	levels := []float32{1.0, 1.5, 2.0, 3.0, 4.0}
	if a.zoomIdx < 0 {
		a.zoomIdx = 0
	}
	if a.zoomIdx >= len(levels) {
		a.zoomIdx = len(levels) - 1
	}
	return levels[a.zoomIdx]
}

func (a *App) changeZoom(delta int) {
	const maxIdx = 4
	next := a.zoomIdx + delta
	if next < 0 {
		next = 0
	}
	if next > maxIdx {
		next = maxIdx
	}
	if next != a.zoomIdx {
		a.zoomIdx = next
		a.setToast(fmt.Sprintf("变焦 %.1fx", a.currentZoom()), 1000*time.Millisecond)
	}
}

func (a *App) captureAndRecognize() {
	img, rawJPEG, _, _, camErr := a.cam.Snapshot(a.currentZoom())
	if img == nil {
		if camErr != "" {
			a.setToast(camErr, 2*time.Second)
		} else {
			a.setToast("等待摄像头画面...", 1500*time.Millisecond)
		}
		return
	}

	a.busy = true
	a.flashTil = time.Now().Add(110 * time.Millisecond)
	playShutterSound()
	a.snapImg = img
	a.snapDets = nil
	a.snapMS = 0
	a.mode = modeResult
	a.render()

	t0 := time.Now()
	dets, ms, err := a.det.Detect(img)
	if err != nil {
		a.setToast("识别失败: "+err.Error(), 2500*time.Millisecond)
	}
	if ms == 0 {
		ms = int(time.Since(t0).Milliseconds())
	}

	a.snapDets = dets
	a.snapMS = ms
	a.busy = false

	if len(dets) > 0 {
		a.history.Save(img, rawJPEG, "detect", ms, dets, "", "")
		a.setToast(fmt.Sprintf("识别到 %d 个物体", len(dets)), 1800*time.Millisecond)
	} else {
		a.setToast("未识别到常见物体", 1800*time.Millisecond)
	}
}

func (a *App) handleKey(code uint16) {
	if a.busy {
		return
	}
	switch a.mode {
	case modeLive:
		switch code {
		case keyEnter, keySpace:
			a.captureAndRecognize()
		case keyF, keyUp, keyEqual:
			a.changeZoom(1)
		case keyX, keyDown, keyMinus:
			a.changeZoom(-1)
		case keyG, keyTab:
			a.mode = modeGallery
			a.galIdx = 0
			a.galID = ""
			a.galImg = nil
		case keyEsc:
			a.running = false
		}
	case modeResult:
		switch code {
		case keyEnter, keySpace, keyR, keyEsc:
			a.mode = modeLive
		case keyG, keyTab:
			a.mode = modeGallery
			a.galIdx = 0
			a.galID = ""
			a.galImg = nil
		}
	case modeGallery:
		switch code {
		case keyF, keyUp, keyZ, keyLeft:
			if a.galIdx > 0 {
				a.galIdx--
			}
		case keyX, keyDown, keyC, keyRight:
			if a.galIdx < len(a.history.records)-1 {
				a.galIdx++
			}
		case keyD, keyBackspace:
			if len(a.history.records) > 0 {
				a.history.Delete(a.galIdx)
				if a.galIdx >= len(a.history.records) && a.galIdx > 0 {
					a.galIdx--
				}
				a.galID = ""
				a.galImg = nil
				a.setToast("已删除记录", 1200*time.Millisecond)
			}
		case keyEnter:
			if len(a.history.records) > 0 {
				rec := a.history.records[a.galIdx]
				a.snapImg = loadJPEGFile(rec.ImagePath)
				a.snapDets = rec.Detections
				a.snapMS = rec.ElapsedMS
				a.mode = modeResult
			}
		case keyEsc, keyG, keyTab:
			a.mode = modeLive
		}
	}
}

func (a *App) drawDetections(dst image.Rectangle, dets []Detection, showLabels bool) {
	w := float32(dst.Dx())
	h := float32(dst.Dy())
	var placed []image.Rectangle
	for i, d := range dets {
		col := boxPalette[d.Cls%len(boxPalette)]
		x1 := dst.Min.X + int(d.X1*w)
		y1 := dst.Min.Y + int(d.Y1*h)
		x2 := dst.Min.X + int(d.X2*w)
		y2 := dst.Min.Y + int(d.Y2*h)
		bw := x2 - x1
		bh := y2 - y1
		if bw < 6 || bh < 6 {
			continue
		}
		a.fb.StrokeRect(x1, y1, bw, bh, 1, col)
		a.fb.DrawCorners(x1, y1, bw, bh, 10, 2, col)
		if showLabels && i < 6 {
			txt := fmt.Sprintf("%s %d%%", d.Name, int(d.Score*100+0.5))
			pw := a.fb.MeasureText(txt, a.fb.fontSmall) + 8
			ph := 14
			lx := x1
			if lx+pw > dst.Max.X-2 {
				lx = dst.Max.X - 2 - pw
			}
			if lx < dst.Min.X+2 {
				lx = dst.Min.X + 2
			}
			ly := y1 - ph
			if ly < dst.Min.Y+19 {
				ly = y1 + 2
			}
			for attempt := 0; attempt < 5; attempt++ {
				cand := image.Rect(lx, ly, lx+pw, ly+ph)
				hit := false
				for _, prev := range placed {
					if cand.Overlaps(prev) {
						ly = prev.Max.Y + 2
						hit = true
						break
					}
				}
				if !hit {
					break
				}
			}
			if ly+ph > dst.Max.Y-22 {
				ly = dst.Max.Y - 22 - ph
			}
			placed = append(placed, image.Rect(lx, ly, lx+pw, ly+ph))
			a.fb.DrawPill(lx, ly, txt, color.RGBA{col.R / 3, col.G / 3, col.B / 3, 235}, colWhite, a.fb.fontSmall)
		}
	}
}

func (a *App) renderLive() {
	z := a.currentZoom()
	img, _, _, fps, camErr := a.cam.Snapshot(z)
	full := image.Rect(0, 0, screenW, screenH)
	if img != nil {
		a.fb.DrawImageScaled(img, full)
	} else {
		a.fb.Clear(colBg)
		msg := "正在启动摄像头..."
		if camErr != "" {
			msg = camErr
		}
		tw := a.fb.MeasureText(msg, a.fb.fontMed)
		a.fb.DrawText((screenW-tw)/2, 74, msg, colCyan, a.fb.fontMed)
	}

	// Viewfinder scanner brackets
	a.fb.DrawCorners(46, 26, screenW-92, screenH-52, 18, 2, colCyan)
	cx, cy := screenW/2, screenH/2
	a.fb.FillRect(cx-6, cy, 5, 1, colAmber)
	a.fb.FillRect(cx+2, cy, 5, 1, colAmber)
	a.fb.FillRect(cx, cy-6, 1, 5, colAmber)
	a.fb.FillRect(cx, cy+2, 1, 5, colAmber)

	// Top status bar
	a.fb.FillRect(0, 0, screenW, 18, colBar)
	a.fb.DrawText(6, 2, "ZERODEX", colCyan, a.fb.fontSmall)
	a.fb.DrawText(72, 2, fmt.Sprintf("图鉴 %d/80", a.history.UniqueSpecies()), colAmber, a.fb.fontSmall)
	a.fb.DrawText(152, 2, fmt.Sprintf("%.1fx", z), colWhite, a.fb.fontSmall)
	if !a.det.Ready() {
		a.fb.DrawTextRight(screenW-6, 2, "加载中...", colAmber, a.fb.fontSmall)
	} else {
		a.fb.DrawTextRight(screenW-6, 2, fmt.Sprintf("%.0f FPS", fps), colGreen, a.fb.fontSmall)
	}

	// Bottom hotkey bar
	a.fb.FillRect(0, screenH-18, screenW, 18, colBar)
	a.fb.DrawText(6, screenH-16, "[Enter] 识别  [F/X] 变焦  [G] 图鉴  [Esc] 退出", colWhite, a.fb.fontSmall)
}

func (a *App) renderResult() {
	full := image.Rect(0, 0, screenW, screenH)
	if a.snapImg != nil {
		a.fb.DrawImageScaled(a.snapImg, full)
	} else {
		a.fb.Clear(colBg)
	}

	if len(a.snapDets) > 0 {
		a.drawDetections(full, a.snapDets, true)
	}

	// Top bar
	a.fb.FillRect(0, 0, screenW, 18, colBar)
	if a.busy {
		a.fb.DrawText(6, 2, "* 正在离线识别...", colAmber, a.fb.fontSmall)
	} else {
		a.fb.DrawText(6, 2, fmt.Sprintf("结果 - %d项", len(a.snapDets)), colGreen, a.fb.fontSmall)
		a.fb.DrawTextRight(screenW-6, 2, fmt.Sprintf("%dms", a.snapMS), colCyan, a.fb.fontSmall)
	}

	// Bottom summary panel
	a.fb.FillRect(0, screenH-20, screenW, 20, colCard)
	if a.busy {
		a.fb.DrawText(6, screenH-17, "本地 NanoDet 识别引擎分析中...", colWhite, a.fb.fontSmall)
	} else if len(a.snapDets) > 0 {
		summary := ""
		maxW := screenW - 76
		for i, d := range a.snapDets {
			part := fmt.Sprintf("%s %d%%", d.Name, int(d.Score*100+0.5))
			next := part
			if i > 0 {
				next = summary + " / " + part
			}
			if a.fb.MeasureText(next, a.fb.fontSmall) > maxW {
				if i == 0 {
					summary = part
				}
				break
			}
			summary = next
		}
		a.fb.DrawText(6, screenH-17, summary, colCyan, a.fb.fontSmall)
		a.fb.DrawTextRight(screenW-6, screenH-17, "[Enter] 重拍", colWhite, a.fb.fontSmall)
	} else {
		a.fb.DrawText(6, screenH-17, "未检测到目标  [Enter] 重拍  [G] 图鉴", colWhite, a.fb.fontSmall)
	}
}

func (a *App) renderGallery() {
	a.fb.Clear(colBg)
	a.fb.FillRect(0, 0, screenW, 20, color.RGBA{18, 28, 46, 255})
	a.fb.DrawText(6, 3, "ZERODEX 图鉴相册", colCyan, a.fb.fontSmall)
	a.fb.DrawTextRight(screenW-6, 3, fmt.Sprintf("已收集 %d/80 | %d条", a.history.UniqueSpecies(), len(a.history.records)), colAmber, a.fb.fontSmall)

	if len(a.history.records) == 0 {
		msg := "还没有识别记录，按 Esc 返回拍照吧"
		tw := a.fb.MeasureText(msg, a.fb.fontSmall)
		a.fb.DrawText((screenW-tw)/2, 78, msg, colMuted, a.fb.fontSmall)
		return
	}

	sel := a.history.records[a.galIdx]
	if a.galID != sel.ID {
		a.galID = sel.ID
		a.galImg = loadJPEGFile(sel.ImagePath)
	}

	thumbRect := image.Rect(6, 26, 166, 111)
	if a.galImg != nil {
		a.fb.DrawImageScaled(a.galImg, thumbRect)
		a.drawDetections(thumbRect, sel.Detections, false)
	} else {
		a.fb.FillRect(thumbRect.Min.X, thumbRect.Min.Y, thumbRect.Dx(), thumbRect.Dy(), colCard)
	}
	a.fb.StrokeRect(thumbRect.Min.X, thumbRect.Min.Y, thumbRect.Dx(), thumbRect.Dy(), 1, colCyan)

	if len(sel.Detections) > 0 {
		summary := ""
		for i, d := range sel.Detections {
			part := fmt.Sprintf("%s %d%%", d.Name, int(d.Score*100+0.5))
			next := part
			if i > 0 {
				next = summary + " / " + part
			}
			if a.fb.MeasureText(next, a.fb.fontSmall) > 160 {
				if i == 0 {
					summary = part
				}
				break
			}
			summary = next
		}
		a.fb.DrawText(6, 116, summary, colGreen, a.fb.fontSmall)
	} else {
		a.fb.DrawText(6, 116, "无目标", colMuted, a.fb.fontSmall)
	}
	a.fb.DrawText(6, 132, fmt.Sprintf("%s | %dms", sel.Timestamp, sel.ElapsedMS), colMuted, a.fb.fontSmall)

	start := 0
	const maxRows = 6
	if a.galIdx >= maxRows {
		start = a.galIdx - maxRows + 1
	}
	for i := 0; i < maxRows && start+i < len(a.history.records); i++ {
		idx := start + i
		r := a.history.records[idx]
		y := 26 + i*20
		if idx == a.galIdx {
			a.fb.FillRect(174, y, 140, 18, color.RGBA{0, 96, 128, 255})
			a.fb.StrokeRect(174, y, 140, 18, 1, colCyan)
		} else {
			a.fb.FillRect(174, y, 140, 18, colCard)
		}
		lbl := "未命中"
		if len(r.Detections) > 0 {
			lbl = fmt.Sprintf("%s %d%%", r.Detections[0].Name, int(r.Detections[0].Score*100+0.5))
		}
		a.fb.DrawText(179, y+2, lbl, colWhite, a.fb.fontSmall)
	}

	a.fb.FillRect(0, screenH-18, screenW, 18, colBar)
	a.fb.DrawText(6, screenH-16, "[F/X] 选择  [Enter] 查看  [D] 删除  [Esc] 返回", colWhite, a.fb.fontSmall)
}

func (a *App) render() {
	switch a.mode {
	case modeLive:
		a.renderLive()
	case modeResult:
		a.renderResult()
	case modeGallery:
		a.renderGallery()
	}

	if a.statusText != "" && time.Now().Before(a.statusTil) {
		tw := a.fb.MeasureText(a.statusText, a.fb.fontSmall)
		x := (screenW - tw - 12) / 2
		y := 22
		a.fb.FillRect(x, y, tw+12, 16, colBlackDim)
		a.fb.StrokeRect(x, y, tw+12, 16, 1, colAmber)
		a.fb.DrawText(x+6, y+2, a.statusText, colAmber, a.fb.fontSmall)
	}

	if time.Now().Before(a.flashTil) {
		a.fb.FillRect(0, 0, screenW, screenH, color.RGBA{255, 255, 255, 160})
	}

	a.fb.Present()
}

func main() {
	// Spawn camera immediately so libcamera initializes in parallel with fonts and model loading.
	cam := startCamera()
	defer cam.Close()

	exe, err := os.Executable()
	baseDir := "/usr/share/ZeroDex"
	if err == nil {
		dir := filepath.Dir(exe)
		if _, stErr := os.Stat(filepath.Join(dir, "models")); stErr == nil {
			baseDir = dir
		}
	}

	det := &Detector{}
	go func() {
		loaded := newDetector(baseDir)
		det.mu.Lock()
		det.cmd = loaded.cmd
		det.stdin = loaded.stdin
		det.stdout = loaded.stdout
		det.ready = loaded.ready
		det.errMsg = loaded.errMsg
		det.mu.Unlock()
	}()
	defer det.Close()

	fb, err := openFramebuffer()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ZeroDex fb error: %v\n", err)
		os.Exit(1)
	}
	defer fb.Close()

	in, err := openInput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ZeroDex input warning: %v\n", err)
	} else {
		defer in.Close()
	}

	app := &App{
		fb:      fb,
		input:   in,
		cam:     cam,
		det:     det,
		history: openHistory(),
		mode:    modeLive,
		running: true,
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	ticker := time.NewTicker(66 * time.Millisecond) // ~15Hz UI loop
	defer ticker.Stop()

	for app.running {
		select {
		case <-sigCh:
			app.running = false
		case <-ticker.C:
			if app.input != nil {
				for {
					code, ok := app.input.Poll()
					if !ok {
						break
					}
					app.handleKey(code)
				}
			}
			app.render()
		}
	}
}
