package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

type Detection struct {
	Cls   int     `json:"cls"`
	Name  string  `json:"name"`
	Score float32 `json:"score"`
	X1    float32 `json:"x1"` // normalized 0..1 on original frame
	Y1    float32 `json:"y1"`
	X2    float32 `json:"x2"`
	Y2    float32 `json:"y2"`
}

type detResponse struct {
	MS    int         `json:"ms"`
	Boxes []Detection `json:"boxes"`
	Error string      `json:"error,omitempty"`
}

type Detector struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	ready  bool
	errMsg string
}

func newDetector(baseDir string) *Detector {
	d := &Detector{}
	helperPath := filepath.Join(baseDir, "zerodex-det")
	modelPath := filepath.Join(baseDir, "models", "nanodet-plus-m_320.onnx")
	if _, err := os.Stat(helperPath); err != nil {
		d.errMsg = "缺少 zerodex-det"
		return d
	}
	if _, err := os.Stat(modelPath); err != nil {
		d.errMsg = "缺少模型文件"
		return d
	}

	cmd := exec.Command(helperPath, modelPath)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		d.errMsg = err.Error()
		return d
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		d.errMsg = err.Error()
		return d
	}
	if err := cmd.Start(); err != nil {
		d.errMsg = err.Error()
		return d
	}

	rd := bufio.NewReader(stdout)
	line, err := rd.ReadString('\n')
	if err != nil {
		d.errMsg = "检测引擎启动失败"
		_ = cmd.Process.Kill()
		return d
	}
	if len(line) >= 5 && line[:5] == "READY" {
		d.cmd = cmd
		d.stdin = stdin
		d.stdout = rd
		d.ready = true
	} else {
		d.errMsg = line
		_ = cmd.Process.Kill()
	}
	return d
}

func (d *Detector) Ready() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready
}

func (d *Detector) StatusError() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.errMsg
}

// Detect runs NanoDet-Plus-m 320x320 letterbox inference via zerodex-det.
func (d *Detector) Detect(img image.Image) ([]Detection, int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.ready {
		return nil, 0, fmt.Errorf("%s", d.errMsg)
	}
	if img == nil {
		return nil, 0, fmt.Errorf("empty image")
	}

	const inSize = 320
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	scale := float32(inSize) / float32(sw)
	if float32(sh)*scale > float32(inSize) {
		scale = float32(inSize) / float32(sh)
	}
	nw := int(float32(sw) * scale)
	nh := int(float32(sh) * scale)
	padX := (inSize - nw) / 2
	padY := (inSize - nh) / 2

	raw := make([]byte, inSize*inSize*3)
	for i := range raw {
		raw[i] = 114
	}
	for dy := 0; dy < nh; dy++ {
		sy := b.Min.Y + (dy*sh)/nh
		rowOff := (padY + dy) * inSize * 3
		for dx := 0; dx < nw; dx++ {
			sx := b.Min.X + (dx*sw)/nw
			r, g, bl, _ := img.At(sx, sy).RGBA()
			off := rowOff + (padX+dx)*3
			raw[off] = byte(bl >> 8)
			raw[off+1] = byte(g >> 8)
			raw[off+2] = byte(r >> 8)
		}
	}

	t0 := time.Now()
	if _, err := d.stdin.Write(raw); err != nil {
		return nil, 0, err
	}
	line, err := d.stdout.ReadString('\n')
	if err != nil {
		return nil, 0, err
	}
	var resp detResponse
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		return nil, 0, err
	}
	if resp.Error != "" {
		return nil, resp.MS, fmt.Errorf("%s", resp.Error)
	}

	out := make([]Detection, 0, len(resp.Boxes))
	for _, bx := range resp.Boxes {
		x1 := (bx.X1 - float32(padX)) / float32(nw)
		y1 := (bx.Y1 - float32(padY)) / float32(nh)
		x2 := (bx.X2 - float32(padX)) / float32(nw)
		y2 := (bx.Y2 - float32(padY)) / float32(nh)
		if x1 < 0 {
			x1 = 0
		}
		if y1 < 0 {
			y1 = 0
		}
		if x2 > 1 {
			x2 = 1
		}
		if y2 > 1 {
			y2 = 1
		}
		if x2-x1 < 0.02 || y2-y1 < 0.02 {
			continue
		}
		out = append(out, Detection{
			Cls:   bx.Cls,
			Name:  labelZH(bx.Cls),
			Score: bx.Score,
			X1:    x1,
			Y1:    y1,
			X2:    x2,
			Y2:    y2,
		})
	}
	ms := resp.MS
	if ms == 0 {
		ms = int(time.Since(t0).Milliseconds())
	}
	return out, ms, nil
}

func (d *Detector) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stdin != nil {
		_ = d.stdin.Close()
		d.stdin = nil
	}
	if d.cmd != nil && d.cmd.Process != nil {
		_ = d.cmd.Process.Kill()
		_, _ = d.cmd.Process.Wait()
		d.cmd = nil
	}
	d.ready = false
}
