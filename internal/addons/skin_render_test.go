package addons

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func fillRect(img *image.NRGBA, x0, y0, w, h int, c color.NRGBA) {
	for y := y0; y < y0+h; y++ {
		for x := x0; x < x0+w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
}

func encodeTestImgPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRenderSkinFrontPreviewModernClassicAndSlim(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	headColor := color.NRGBA{R: 220, G: 180, B: 140, A: 255}
	hatColor := color.NRGBA{R: 255, G: 60, B: 90, A: 255}
	torsoColor := color.NRGBA{R: 40, G: 120, B: 220, A: 255}
	jacketColor := color.NRGBA{R: 20, G: 200, B: 180, A: 180}
	armColor := color.NRGBA{R: 200, G: 150, B: 110, A: 255}
	legColor := color.NRGBA{R: 60, G: 70, B: 110, A: 255}

	fillRect(img, 8, 8, 8, 8, headColor)
	// Hat has patterned opaque+transparent border so it is NOT treated as a solid filler box
	fillRect(img, 40, 8, 6, 6, hatColor)
	fillRect(img, 20, 20, 8, 12, torsoColor)
	fillRect(img, 20, 36, 8, 6, jacketColor)
	fillRect(img, 44, 20, 4, 12, armColor)
	fillRect(img, 36, 52, 4, 12, armColor)
	fillRect(img, 4, 20, 4, 12, legColor)
	fillRect(img, 20, 52, 4, 12, legColor)

	raw := encodeTestImgPNG(t, img)

	// Classic (4px arms)
	outClassic, err := RenderSkinFrontPreviewPNG(raw, false, 256)
	if err != nil {
		t.Fatalf("RenderSkinFrontPreviewPNG(classic) failed: %v", err)
	}
	decC, err := png.Decode(bytes.NewReader(outClassic))
	if err != nil {
		t.Fatal(err)
	}
	if decC.Bounds().Dx() != 128 || decC.Bounds().Dy() != 256 {
		t.Fatalf("expected 128x256 output, got %dx%d", decC.Bounds().Dx(), decC.Bounds().Dy())
	}
	if c := color.NRGBAModel.Convert(decC.At(0, 0)).(color.NRGBA); c.A != 0 {
		t.Fatalf("expected transparent corner (0,0), got %+v", c)
	}
	// Hat pixel at unit (6, 3) -> scaled (48, 24)
	if c := color.NRGBAModel.Convert(decC.At(48, 24)).(color.NRGBA); c != hatColor {
		t.Fatalf("expected hat overlay color %+v at (48,24), got %+v", hatColor, c)
	}
	// Classic right arm outer column x=4 at y=80 must be opaque
	if c := color.NRGBAModel.Convert(decC.At(4, 80)).(color.NRGBA); c != armColor {
		t.Fatalf("expected classic arm color %+v at (4,80), got %+v", armColor, c)
	}

	// Slim (3px arms, outer column 0..7 transparent at torso height)
	outSlim, err := RenderSkinFrontPreviewPNG(raw, true, 256)
	if err != nil {
		t.Fatalf("RenderSkinFrontPreviewPNG(slim) failed: %v", err)
	}
	decS, err := png.Decode(bytes.NewReader(outSlim))
	if err != nil {
		t.Fatal(err)
	}
	if c := color.NRGBAModel.Convert(decS.At(4, 80)).(color.NRGBA); c.A != 0 {
		t.Fatalf("expected transparent outer pixel at (4,80) for slim arm, got %+v", c)
	}
	if c := color.NRGBAModel.Convert(decS.At(12, 80)).(color.NRGBA); c != armColor {
		t.Fatalf("expected slim arm color %+v at (12,80), got %+v", armColor, c)
	}
}

func TestRenderSkinFrontPreviewLegacySolidHatFillerGuard(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	faceColor := color.NRGBA{R: 50, G: 210, B: 90, A: 255}
	armColor := color.NRGBA{R: 60, G: 130, B: 240, A: 255}
	legColor := color.NRGBA{R: 160, G: 80, B: 220, A: 255}
	fillerBlack := color.NRGBA{R: 0, G: 0, B: 0, A: 255}

	fillRect(img, 8, 8, 8, 8, faceColor)
	fillRect(img, 20, 20, 8, 12, color.NRGBA{R: 200, G: 200, B: 200, A: 255})
	fillRect(img, 44, 20, 4, 12, armColor)
	fillRect(img, 4, 20, 4, 12, legColor)
	// Simulate legacy Paint solid opaque filler box over Hat region
	fillRect(img, 40, 8, 8, 8, fillerBlack)

	out, err := RenderSkinFrontPreviewPNG(encodeTestImgPNG(t, img), false, 256)
	if err != nil {
		t.Fatalf("RenderSkinFrontPreviewPNG(legacy) failed: %v", err)
	}
	dec, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if c := color.NRGBAModel.Convert(dec.At(48, 24)).(color.NRGBA); c != faceColor {
		t.Fatalf("expected solid black hat filler skipped so face remains %+v, got %+v", faceColor, c)
	}
	// Mirrored left arm (unit x=12, y=10 -> scaled 100, 80) and left leg (scaled 72, 180)
	if c := color.NRGBAModel.Convert(dec.At(100, 80)).(color.NRGBA); c != armColor {
		t.Fatalf("expected mirrored left arm color %+v at (100,80), got %+v", armColor, c)
	}
	if c := color.NRGBAModel.Convert(dec.At(72, 180)).(color.NRGBA); c != legColor {
		t.Fatalf("expected mirrored left leg color %+v at (72,180), got %+v", legColor, c)
	}
}

func TestRenderSkinFrontPreviewHDBedrock(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	cyan := color.NRGBA{R: 0, G: 230, B: 245, A: 255}
	fillRect(img, 16, 16, 16, 16, cyan)

	out, err := RenderSkinFrontPreviewPNG(encodeTestImgPNG(t, img), false, 256)
	if err != nil {
		t.Fatalf("RenderSkinFrontPreviewPNG(128x128) failed: %v", err)
	}
	dec, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if dec.Bounds().Dx() != 128 || dec.Bounds().Dy() != 256 {
		t.Fatalf("expected 128x256 output, got %dx%d", dec.Bounds().Dx(), dec.Bounds().Dy())
	}
	if c := color.NRGBAModel.Convert(dec.At(48, 24)).(color.NRGBA); c != cyan {
		t.Fatalf("expected HD cyan head at (48,24), got %+v", c)
	}
}
