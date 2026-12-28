package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"syscall"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	screenW = 320
	screenH = 170
)

type DualFace struct {
	latin     font.Face
	latinFont *opentype.Font
	cjk       font.Face
	cjkFont   *opentype.Font
	size      int
}

func (df *DualFace) pick(r rune) font.Face {
	if df.latin != nil {
		if df.latinFont != nil {
			if idx, err := df.latinFont.GlyphIndex(nil, r); err == nil && idx != 0 {
				return df.latin
			}
		} else if r < 128 {
			return df.latin
		}
	}
	if df.cjk != nil {
		if df.cjkFont != nil {
			if idx, err := df.cjkFont.GlyphIndex(nil, r); err == nil && idx != 0 {
				return df.cjk
			}
		} else {
			return df.cjk
		}
	}
	if df.latin != nil {
		return df.latin
	}
	return basicfont.Face7x13
}

type Framebuffer struct {
	file   *os.File
	mmap   []byte
	width  int
	height int
	stride int
	bpp    int
	buf    *image.RGBA
	fb16   []byte

	fontSmall *DualFace
	fontMed   *DualFace
	fontLarge *DualFace
}

func openFramebuffer() (*Framebuffer, error) {
	paths := []string{"/dev/fb_lcd", "/dev/fb0"}
	var f *os.File
	var err error
	for _, p := range paths {
		f, err = os.OpenFile(p, os.O_RDWR, 0)
		if err == nil {
			break
		}
	}
	if f == nil {
		return nil, fmt.Errorf("open framebuffer: %w", err)
	}

	w, h, bpp := screenW, screenH, 16
	stride := w * (bpp / 8)
	size := stride * h

	mmapData, err := syscall.Mmap(int(f.Fd()), 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("mmap framebuffer: %w", err)
	}

	fb := &Framebuffer{
		file:   f,
		mmap:   mmapData,
		width:  w,
		height: h,
		stride: stride,
		bpp:    bpp,
		buf:    image.NewRGBA(image.Rect(0, 0, w, h)),
		fb16:   make([]byte, size),
	}
	fb.loadFonts()
	return fb, nil
}

func loadFirstFont(candidates []string) *opentype.Font {
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		fnt, err := opentype.Parse(data)
		if err == nil {
			return fnt
		}
	}
	return nil
}

func makeDualFace(latinFont, cjkFont *opentype.Font, size int) *DualFace {
	df := &DualFace{latinFont: latinFont, cjkFont: cjkFont, size: size}
	opts := &opentype.FaceOptions{Size: float64(size), DPI: 72, Hinting: font.HintingFull}
	if latinFont != nil {
		if fc, err := opentype.NewFace(latinFont, opts); err == nil {
			df.latin = fc
		}
	}
	if df.latin == nil {
		df.latin = basicfont.Face7x13
	}
	if cjkFont != nil {
		if fc, err := opentype.NewFace(cjkFont, opts); err == nil {
			df.cjk = fc
		}
	}
	return df
}

func (fb *Framebuffer) loadFonts() {
	latin := loadFirstFont([]string{
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
		"/usr/share/fonts/truetype/noto/NotoMono-Regular.ttf",
	})
	cjk := loadFirstFont([]string{
		"/usr/share/fonts/truetype/droid/DroidSansFallbackFull.ttf",
	})
	fb.fontSmall = makeDualFace(latin, cjk, 11)
	fb.fontMed = makeDualFace(latin, cjk, 13)
	fb.fontLarge = makeDualFace(latin, cjk, 16)
}

func (fb *Framebuffer) Close() {
	if fb.mmap != nil {
		_ = syscall.Munmap(fb.mmap)
		fb.mmap = nil
	}
	if fb.file != nil {
		_ = fb.file.Close()
		fb.file = nil
	}
}

func (fb *Framebuffer) Clear(c color.RGBA) {
	draw.Draw(fb.buf, fb.buf.Bounds(), &image.Uniform{C: c}, image.Point{}, draw.Src)
}

func (fb *Framebuffer) FillRect(x, y, w, h int, c color.RGBA) {
	r := image.Rect(x, y, x+w, y+h).Intersect(fb.buf.Bounds())
	if r.Empty() {
		return
	}
	if c.A == 255 {
		draw.Draw(fb.buf, r, &image.Uniform{C: c}, image.Point{}, draw.Src)
	} else {
		draw.Draw(fb.buf, r, &image.Uniform{C: c}, image.Point{}, draw.Over)
	}
}

func (fb *Framebuffer) StrokeRect(x, y, w, h, thick int, c color.RGBA) {
	fb.FillRect(x, y, w, thick, c)
	fb.FillRect(x, y+h-thick, w, thick, c)
	fb.FillRect(x, y, thick, h, c)
	fb.FillRect(x+w-thick, y, thick, h, c)
}

func (fb *Framebuffer) DrawCorners(x, y, w, h, arm, thick int, c color.RGBA) {
	if arm > w/2 {
		arm = w / 2
	}
	if arm > h/2 {
		arm = h / 2
	}
	fb.FillRect(x, y, arm, thick, c)
	fb.FillRect(x, y, thick, arm, c)
	fb.FillRect(x+w-arm, y, arm, thick, c)
	fb.FillRect(x+w-thick, y, thick, arm, c)
	fb.FillRect(x, y+h-thick, arm, thick, c)
	fb.FillRect(x, y+h-arm, thick, arm, c)
	fb.FillRect(x+w-arm, y+h-thick, arm, thick, c)
	fb.FillRect(x+w-thick, y+h-arm, thick, arm, c)
}

func (fb *Framebuffer) DrawImageScaled(src image.Image, dst image.Rectangle) {
	if src == nil {
		return
	}
	sb := src.Bounds()
	sw := sb.Dx()
	sh := sb.Dy()
	dw := dst.Dx()
	dh := dst.Dy()
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	dstPix := fb.buf.Pix
	dstStride := fb.buf.Stride

	// Fast path for JPEG-decoded *image.YCbCr (handles both full frame and SubImage zoom crops)
	if yimg, ok := src.(*image.YCbCr); ok {
		yStride := yimg.YStride
		cStride := yimg.CStride
		yPix := yimg.Y
		cbPix := yimg.Cb
		crPix := yimg.Cr
		rx := yimg.Rect.Min.X
		ry := yimg.Rect.Min.Y
		sr := yimg.SubsampleRatio

		for dy := 0; dy < dh; dy++ {
			ty := dst.Min.Y + dy
			if ty < 0 || ty >= fb.height {
				continue
			}
			sy := sb.Min.Y + (dy*sh)/dh
			yRow := (sy - ry) * yStride
			var cy int
			switch sr {
			case image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio440:
				cy = (sy - ry) >> 1
			default:
				cy = sy - ry
			}
			cRow := cy * cStride
			rowOff := ty * dstStride
			for dx := 0; dx < dw; dx++ {
				tx := dst.Min.X + dx
				if tx < 0 || tx >= fb.width {
					continue
				}
				sx := sb.Min.X + (dx*sw)/dw
				yy := int32(yPix[yRow+(sx-rx)])
				var cx int
				switch sr {
				case image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio422:
					cx = (sx - rx) >> 1
				default:
					cx = sx - rx
				}
				cb := int32(cbPix[cRow+cx]) - 128
				cr := int32(crPix[cRow+cx]) - 128

				// Integer BT.601 YCbCr -> RGB conversion (matches Go stdlib image/color)
				r := yy + ((91881*cr + 32768) >> 16)
				g := yy - ((22554*cb + 46802*cr + 32768) >> 16)
				b := yy + ((116130*cb + 32768) >> 16)
				if r < 0 {
					r = 0
				} else if r > 255 {
					r = 255
				}
				if g < 0 {
					g = 0
				} else if g > 255 {
					g = 255
				}
				if b < 0 {
					b = 0
				} else if b > 255 {
					b = 255
				}
				off := rowOff + tx*4
				dstPix[off] = uint8(r)
				dstPix[off+1] = uint8(g)
				dstPix[off+2] = uint8(b)
				dstPix[off+3] = 255
			}
		}
		return
	}

	for dy := 0; dy < dh; dy++ {
		ty := dst.Min.Y + dy
		if ty < 0 || ty >= fb.height {
			continue
		}
		sy := sb.Min.Y + (dy*sh)/dh
		rowOff := ty * dstStride
		for dx := 0; dx < dw; dx++ {
			tx := dst.Min.X + dx
			if tx < 0 || tx >= fb.width {
				continue
			}
			sx := sb.Min.X + (dx*sw)/dw
			r, g, b, _ := src.At(sx, sy).RGBA()
			off := rowOff + tx*4
			dstPix[off] = uint8(r >> 8)
			dstPix[off+1] = uint8(g >> 8)
			dstPix[off+2] = uint8(b >> 8)
			dstPix[off+3] = 255
		}
	}
}

func (fb *Framebuffer) MeasureText(text string, df *DualFace) int {
	if df == nil {
		df = fb.fontSmall
	}
	var total fixed.Int26_6
	for _, r := range text {
		fc := df.pick(r)
		if adv, ok := fc.GlyphAdvance(r); ok {
			total += adv
		}
	}
	return total.Ceil()
}

func (fb *Framebuffer) DrawText(x, y int, text string, c color.RGBA, df *DualFace) {
	if df == nil {
		df = fb.fontSmall
	}
	asc := df.latin.Metrics().Ascent
	if df.cjk != nil && df.cjk.Metrics().Ascent > asc {
		asc = df.cjk.Metrics().Ascent
	}
	dot := fixed.P(x, y+asc.Ceil())
	src := image.NewUniform(c)

	runes := []rune(text)
	i := 0
	for i < len(runes) {
		fc := df.pick(runes[i])
		j := i + 1
		for j < len(runes) && df.pick(runes[j]) == fc {
			j++
		}
		d := &font.Drawer{
			Dst:  fb.buf,
			Src:  src,
			Face: fc,
			Dot:  dot,
		}
		d.DrawString(string(runes[i:j]))
		dot = d.Dot
		i = j
	}
}

func (fb *Framebuffer) DrawTextRight(rightX, y int, text string, c color.RGBA, df *DualFace) {
	w := fb.MeasureText(text, df)
	fb.DrawText(rightX-w, y, text, c, df)
}

func (fb *Framebuffer) DrawPill(x, y int, text string, bg, fg color.RGBA, df *DualFace) int {
	tw := fb.MeasureText(text, df)
	ph := 14
	if df == fb.fontMed {
		ph = 16
	} else if df == fb.fontLarge {
		ph = 19
	}
	pw := tw + 8
	fb.FillRect(x, y, pw, ph, bg)
	fb.DrawText(x+4, y+1, text, fg, df)
	return pw
}

func (fb *Framebuffer) Present() {
	pix := fb.buf.Pix
	out := fb.fb16
	n := fb.width * fb.height
	for i := 0; i < n; i++ {
		p := i * 4
		r := uint16(pix[p])
		g := uint16(pix[p+1])
		b := uint16(pix[p+2])
		v := ((r & 0xF8) << 8) | ((g & 0xFC) << 3) | (b >> 3)
		o := i * 2
		out[o] = byte(v)
		out[o+1] = byte(v >> 8)
	}
	copy(fb.mmap, out)
}
