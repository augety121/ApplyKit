package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanSheetPreservesInkAtAllEdges(t *testing.T) {
	ctx := context.Background()
	src := solidJoin(800, 1100, color.White)
	corners := []image.Rectangle{image.Rect(0, 0, 24, 24), image.Rect(776, 0, 800, 24), image.Rect(0, 1076, 24, 1100), image.Rect(776, 1076, 800, 1100)}
	for _, mark := range corners {
		draw.Draw(src, mark, image.Black, image.Point{}, draw.Src)
	}
	src.SetRGBA(400, 550, color.RGBA{255, 0, 0, 255})
	for _, style := range []ScanStyle{scanNatural, scanAged} {
		sheet, err := scanSheet(ctx, src, style, 1, false)
		if err != nil || sheet.Bounds() != src.Bounds() {
			t.Fatal("geometry", err)
		}
		for _, mark := range corners {
			if sheet.RGBAAt(mark.Min.X+12, mark.Min.Y+12).R > 64 {
				t.Fatal("corner mark lost")
			}
		}
		ink := sheet.RGBAAt(400, 550)
		if int(ink.R)-int(ink.G) < 145 {
			t.Fatal("color information lost", ink)
		}
		paper := sheet.RGBAAt(400, 350)
		if style == scanAged && int(paper.R)-int(paper.B) < 20 || style == scanNatural && (paper.R < 245 || paper.B < 245) {
			t.Fatal(style, paper)
		}
	}
	if src.RGBAAt(400, 350).B != 255 {
		t.Fatal("source changed")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := scanSheet(canceled, src, scanNatural, 2, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestScanConversionAllowsGrowthWithoutOriginalFallback(t *testing.T) {
	ctx := context.Background()
	p := mockPDFInput(t, t.TempDir(), 800)
	render := mockPDFRenderer(t, []*image.RGBA{solidJoin(600, 800, color.White), solidJoin(800, 600, color.Black)})
	job := Job{Mode: "pdf-compress", Consent: true, Limit: 100000, Pages: "1", ScanStyle: scanAged}
	r := &Reporter{}
	if err := processPDFCompressWithRenderer(ctx, job, p, t.TempDir(), "", r, render); err != nil {
		t.Fatal(err)
	}
	got := r.Records[0]
	data, err := os.ReadFile(got.Output)
	if err != nil || got.After <= got.Before || int64(len(data)) >= job.Limit || got.Status != "saved" || !strings.Contains(got.Output, "旧纸扫描") {
		t.Fatalf("%+v %v", got, err)
	}
	first := bytes.Index(data, []byte("/MediaBox [0 0 216.0000 288.0000]"))
	last := bytes.Index(data, []byte("/MediaBox [0 0 288.0000 216.0000]"))
	if first < 0 || last <= first || bytes.Count(data, []byte("/Type /Page ")) != 2 {
		t.Fatal("physical page sizes/order")
	}
	job.Limit = 2000
	out := t.TempDir()
	if err := processPDFCompressWithRenderer(ctx, job, p, out, "", r, render); !errors.Is(err, errCannotFit) {
		t.Fatalf("wanted size failure, got %v", err)
	}
	if files, _ := os.ReadDir(out); len(files) != 0 {
		t.Fatal("unexpected fallback", files)
	}
	job.ScanStyle = ""
	if err := processPDFCompressWithRenderer(ctx, job, p, out, "", r, render); err != nil || r.Records[1].Status != "unchanged" {
		t.Fatal("plain compression behavior changed", err)
	}
}

func TestScanPreviewAndJobBoundaries(t *testing.T) {
	s := testApp(t)
	p := joinFixture(t, solidJoin(500, 320, color.White))
	s.previewByKey["sample"] = Preview{Path: p, Page: 1}
	for _, path := range []string{"blob/sample?scanStyle=unknown&mode=pdf-compress", "blob/sample?scanStyle=aged&mode=pdf-images"} {
		if w := requestJSON(t, s, "GET", path, nil); w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
	w := requestJSON(t, s, "GET", "blob/sample?scanStyle=aged&mode=images-pdf&paper=a4&position=1", nil)
	sheet, _, err := image.Decode(w.Body)
	if err != nil || sheet.Bounds().Dx() <= sheet.Bounds().Dy() {
		t.Fatal("landscape A4", err)
	}
	for _, pt := range []image.Point{{X: 5, Y: 5}, {X: 600, Y: 420}} {
		red, _, blue, _ := sheet.At(pt.X, pt.Y).RGBA()
		if int(red)-int(blue) < 4000 {
			t.Fatal("untinted margin or center", pt)
		}
	}
	raw := requestJSON(t, s, "GET", "blob/sample", nil)
	original, _, err := image.Decode(raw.Body)
	if err != nil || original.Bounds() != image.Rect(0, 0, 500, 320) {
		t.Fatal("original preview lost", err)
	}
	for _, mode := range []string{"pdf-images", "image-compress", "pdf-compress"} {
		q := map[string]any{"mode": mode, "inputs": []string{"test"}, "format": "jpg", "amount": "100", "unit": "KB", "scanStyle": "aged", "consent": true}
		if mode == "pdf-compress" {
			q["scanStyle"] = "unexpected"
		}
		if resp := requestJSON(t, s, "POST", "jobs", q); resp.Code != 400 || !strings.Contains(resp.Body.String(), "扫描") {
			t.Fatal(resp.Body.String())
		}
	}
}

func TestScanImagesFitHonorsLimitAndSize(t *testing.T) {
	src := joinFixture(t, solidJoin(400, 250, color.White))
	r := &Reporter{}
	job := Job{Inputs: []string{src}, Mode: "images-pdf", ScanStyle: scanNatural, Paper: "fit", Limit: 100000}
	if err := processImagesPDF(context.Background(), job, t.TempDir(), r); err != nil {
		t.Fatal(err)
	}
	rec := r.Records[0]
	b, err := os.ReadFile(rec.Output)
	if err != nil || int64(len(b)) >= job.Limit || !bytes.Contains(b, []byte("/MediaBox [0 0 144.0000 90.0000]")) || !strings.Contains(filepath.Base(rec.Output), "自然扫描") {
		t.Fatal(rec, err)
	}
}
