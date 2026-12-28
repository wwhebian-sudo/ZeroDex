package main

import (
	"bytes"
	"image"
	"image/jpeg"
	"io"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

type Camera struct {
	cmd      *exec.Cmd
	mu       sync.RWMutex
	latest   image.Image
	rawJPEG  []byte
	frameSeq uint64
	fps      float64
	errMsg   string
	stop     chan struct{}
	once     sync.Once
}

func startCamera() *Camera {
	c := &Camera{
		stop: make(chan struct{}),
	}
	go c.run()
	return c
}

func (c *Camera) run() {
	for {
		select {
		case <-c.stop:
			return
		default:
		}

		// Capture at 640x340 rotated 180 deg (imx219 mounting orientation).
		// Using 1640:1232:8:P (full-FOV 2x2 binned) + cdn_off cuts startup from ~5.1s to ~2.1s.
		args := []string{
			"-n",
			"-t", "0",
			"--codec", "mjpeg",
			"--mode", "1640:1232:8:P",
			"--width", "640",
			"--height", "340",
			"--framerate", "15",
			"--quality", "75",
			"--denoise", "cdn_off",
			"--rotation", "180",
			"--flush",
			"-o", "-",
		}

		cmd := exec.Command("rpicam-vid", args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			c.setErr("摄像头管道错误")
			time.Sleep(time.Second)
			continue
		}
		if err := cmd.Start(); err != nil {
			c.setErr("rpicam-vid 启动失败")
			time.Sleep(time.Second)
			continue
		}
		c.mu.Lock()
		c.cmd = cmd
		c.errMsg = ""
		c.mu.Unlock()

		c.readMJPEG(stdout)

		_ = cmd.Wait()
		select {
		case <-c.stop:
			return
		default:
			time.Sleep(400 * time.Millisecond)
		}
	}
}

func (c *Camera) setErr(msg string) {
	c.mu.Lock()
	c.errMsg = msg
	c.mu.Unlock()
}

func (c *Camera) readMJPEG(r io.Reader) {
	buf := make([]byte, 0, 256*1024)
	tmp := make([]byte, 32*1024)
	lastTick := time.Now()
	frames := 0

	for {
		select {
		case <-c.stop:
			return
		default:
		}
		n, err := r.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			for {
				soi := bytes.Index(buf, []byte{0xFF, 0xD8})
				if soi < 0 {
					if len(buf) > 2 {
						buf = buf[len(buf)-2:]
					}
					break
				}
				if soi > 0 {
					buf = buf[soi:]
				}
				eoi := bytes.Index(buf[2:], []byte{0xFF, 0xD9})
				if eoi < 0 {
					if len(buf) > 1024*1024 {
						buf = buf[:0]
					}
					break
				}
				end := 2 + eoi + 2
				frameBytes := make([]byte, end)
				copy(frameBytes, buf[:end])
				buf = buf[end:]

				img, decErr := jpeg.Decode(bytes.NewReader(frameBytes))
				if decErr == nil {
					frames++
					now := time.Now()
					c.mu.Lock()
					c.latest = img
					c.rawJPEG = frameBytes
					c.frameSeq++
					if dt := now.Sub(lastTick).Seconds(); dt >= 0.8 {
						c.fps = float64(frames) / dt
						frames = 0
						lastTick = now
					}
					c.mu.Unlock()
				}
			}
		}
		if err != nil {
			return
		}
	}
}

// cropCenter returns a centered sub-image representing the requested zoom factor (>=1.0).
func cropCenter(img image.Image, zoom float32) image.Image {
	if img == nil || zoom <= 1.01 {
		return img
	}
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	cw := int(float32(sw) / zoom)
	ch := int(float32(sh) / zoom)
	if cw < 64 {
		cw = 64
	}
	if ch < 34 {
		ch = 34
	}
	x0 := b.Min.X + (sw-cw)/2
	y0 := b.Min.Y + (sh-ch)/2
	rect := image.Rect(x0, y0, x0+cw, y0+ch)

	type subImager interface {
		SubImage(r image.Rectangle) image.Image
	}
	if si, ok := img.(subImager); ok {
		return si.SubImage(rect)
	}
	out := image.NewRGBA(image.Rect(0, 0, cw, ch))
	for y := 0; y < ch; y++ {
		for x := 0; x < cw; x++ {
			out.Set(x, y, img.At(x0+x, y0+y))
		}
	}
	return out
}

func (c *Camera) Snapshot(zoom float32) (image.Image, []byte, uint64, float64, string) {
	c.mu.RLock()
	img := c.latest
	raw := c.rawJPEG
	seq := c.frameSeq
	fps := c.fps
	errMsg := c.errMsg
	c.mu.RUnlock()
	if img != nil && zoom > 1.01 {
		return cropCenter(img, zoom), nil, seq, fps, errMsg
	}
	return img, raw, seq, fps, errMsg
}

func (c *Camera) Close() {
	c.once.Do(func() {
		close(c.stop)
		c.mu.Lock()
		cmd := c.cmd
		c.cmd = nil
		c.mu.Unlock()
		if cmd != nil && cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			go func() {
				time.Sleep(400 * time.Millisecond)
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}()
		}
	})
}
