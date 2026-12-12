package main

import (
	"context"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
)

// The empty value keeps jobs from older versions on the original path.
type ScanStyle string

const (
	scanNatural ScanStyle = "natural"
	scanAged    ScanStyle = "aged"
)

func (style ScanStyle) validate(mode string) error {
	if style == "" {
		return nil
	}
	if style != scanNatural && style != scanAged {
		return fmt.Errorf("请选择自然扫描或旧纸扫描")
	}
	if mode != "pdf-compress" && mode != "images-pdf" {
		return fmt.Errorf("仿扫描效果仅用于导出 PDF")
	}
	return nil
}

func (style ScanStyle) label() string {
	if style == scanAged {
		return "旧纸扫描"
	}
	return "自然扫描"
}

// Render paper, ink and scanner texture in a single pass. Fit the rotated
// footprint inside the sheet so a table touching the edge is never trimmed.
// For image-to-A4, tint the entire sheet, including its 18 pt print margins.
func scanSheet(ctx context.Context, src *image.RGBA, style ScanStyle, page int, a4 bool) (*image.RGBA, error) {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	w, h := sw, sh
	areaW, areaH := float64(w), float64(h)
	if a4 {
		pw, ph := 595.276, 841.890
		if sw > sh {
			pw, ph = ph, pw
		}
		density := float64(min(3508, max(1200, sw, sh))) / max(pw, ph)
		w, h = int(math.Round(pw*density)), int(math.Round(ph*density))
		areaW, areaH = (pw-36)*density, (ph-36)*density
	}
	// A stable, page-specific tilt and repeatable texture for re-exports.
	rng := rand.New(rand.NewPCG(uint64(page), 0x5343414e))
	tilt := 0.0025 + rng.Float64()*0.002
	if page%2 == 0 {
		tilt = -tilt
	}
	paper := [3]int{252, 254, 251}
	ink, grain, shade := 10, 3, 5.0
	if style == scanAged {
		paper = [3]int{246, 235, 213}
		ink, grain, shade = 21, 6, 19
		tilt *= 1.45
	}
	sin, cos := math.Sincos(tilt)
	scale := math.Min(areaW/(float64(sw)*cos+float64(sh)*math.Abs(sin)), areaH/(float64(sh)*cos+float64(sw)*math.Abs(sin)))
	dx, dy := cos/scale, -sin/scale
	cx, cy := float64(w-1)/2, float64(h-1)/2
	// Soft, asymmetric shading along the sheet and faint scanner bands.
	edges := make([]float64, w)
	for x := range edges {
		u := (float64(x) + 0.5) / float64(w)
		edges[x] = shade*(math.Exp(-u*35)+0.52*math.Exp((u-1)*42)) + float64(grain)*0.28*math.Sin(13*u+float64(page))
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		if y%32 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		v := (float64(y) + 0.5) / float64(h)
		row := shade*(0.40*math.Exp(-v*50)+0.58*math.Exp((v-1)*35)) + float64(grain)*0.24*math.Sin(23*v+float64(page)) + rng.Float64() - 0.5
		sx := float64(sw-1)/2 - cx*dx - (float64(y)-cy)*dy
		sy := float64(sh-1)/2 - cx*dy + (float64(y)-cy)*dx
		for x := 0; x < w; x++ {
			c := [3]int{255, 255, 255}
			if sx >= -0.5 && sy >= -0.5 && sx < float64(sw)-0.5 && sy < float64(sh)-0.5 {
				// Bilinear sampling softens ink edges without blurring fine print twice.
				ix, iy := int(sx), int(sy)
				fx, fy := int(max(0, sx-float64(ix))*256), int(max(0, sy-float64(iy))*256)
				a := iy*src.Stride + ix*4
				b := iy*src.Stride + min(ix+1, sw-1)*4
				step := src.Stride
				if iy+1 == sh {
					step = 0
				}
				for k := range c {
					top := int(src.Pix[a+k])*(256-fx) + int(src.Pix[b+k])*fx
					bottom := int(src.Pix[a+step+k])*(256-fx) + int(src.Pix[b+step+k])*fx
					c[k] = (top*(256-fy) + bottom*fy + 32768) >> 16
				}
			}
			variation := int(math.Round((rng.Float64()+rng.Float64()-1)*float64(grain) - edges[x] - row))
			off := y*dst.Stride + 4*x
			for k, value := range c {
				tone := ink + (value*(paper[k]-ink)+127)/255 + variation
				dst.Pix[off+k] = uint8(min(255, max(0, tone)))
			}
			dst.Pix[off+3] = 255
			sx += dx
			sy += dy
		}
	}
	return dst, nil
}
