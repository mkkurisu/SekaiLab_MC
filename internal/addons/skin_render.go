package addons

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
)

// RenderSkinFrontPreviewPNG composes the front-facing character sprite (with hat/jacket/sleeve/pant overlays)
// from a standard Minecraft skin texture PNG and scales it cleanly using nearest-neighbor interpolation.
func RenderSkinFrontPreviewPNG(rawPNG []byte, slim bool, targetHeight int) ([]byte, error) {
	if len(rawPNG) == 0 {
		return nil, fmt.Errorf("empty skin PNG")
	}
	img, err := png.Decode(bytes.NewReader(rawPNG))
	if err != nil {
		return nil, fmt.Errorf("invalid PNG image: %w", err)
	}

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	isModern := w >= 64 && w == h
	isLegacy := w >= 64 && w == h*2
	if !isModern && !isLegacy {
		return nil, fmt.Errorf("unsupported skin dimensions: %dx%d", w, h)
	}

	unit := w / 64
	if unit < 1 {
		unit = 1
	}

	canvasW := 16 * unit
	canvasH := 32 * unit
	canvas := image.NewNRGBA(image.Rect(0, 0, canvasW, canvasH))

	armW := 4
	rightArmDstX := 0
	if slim {
		armW = 3
		rightArmDstX = 1
	}

	// Base body parts
	blitSkinRegion(canvas, img, 8*unit, 8*unit, 8*unit, 8*unit, 4*unit, 0, false, true)
	blitSkinRegion(canvas, img, 20*unit, 20*unit, 8*unit, 12*unit, 4*unit, 8*unit, false, true)
	blitSkinRegion(canvas, img, 44*unit, 20*unit, armW*unit, 12*unit, rightArmDstX*unit, 8*unit, false, true)
	blitSkinRegion(canvas, img, 4*unit, 20*unit, 4*unit, 12*unit, 4*unit, 20*unit, false, true)

	if isModern {
		blitSkinRegion(canvas, img, 36*unit, 52*unit, armW*unit, 12*unit, 12*unit, 8*unit, false, true)
		blitSkinRegion(canvas, img, 20*unit, 52*unit, 4*unit, 12*unit, 8*unit, 20*unit, false, true)
	} else {
		blitSkinRegion(canvas, img, 44*unit, 20*unit, armW*unit, 12*unit, 12*unit, 8*unit, true, true)
		blitSkinRegion(canvas, img, 4*unit, 20*unit, 4*unit, 12*unit, 8*unit, 20*unit, true, true)
	}

	// Overlay layers (skip solid-opaque filler boxes left by legacy editors)
	drawOverlayIfValid(canvas, img, 40*unit, 8*unit, 8*unit, 8*unit, 4*unit, 0)
	if isModern {
		drawOverlayIfValid(canvas, img, 20*unit, 36*unit, 8*unit, 12*unit, 4*unit, 8*unit)
		drawOverlayIfValid(canvas, img, 44*unit, 36*unit, armW*unit, 12*unit, rightArmDstX*unit, 8*unit)
		drawOverlayIfValid(canvas, img, 52*unit, 52*unit, armW*unit, 12*unit, 12*unit, 8*unit)
		drawOverlayIfValid(canvas, img, 4*unit, 36*unit, 4*unit, 12*unit, 4*unit, 20*unit)
		drawOverlayIfValid(canvas, img, 4*unit, 52*unit, 4*unit, 12*unit, 8*unit, 20*unit)
	}

	if targetHeight <= 0 {
		targetHeight = 256
	}
	if targetHeight < 32 {
		targetHeight = 32
	}
	targetW := targetHeight / 2

	scaled := image.NewNRGBA(image.Rect(0, 0, targetW, targetHeight))
	for y := 0; y < targetHeight; y++ {
		sy := (y * canvasH) / targetHeight
		for x := 0; x < targetW; x++ {
			sx := (x * canvasW) / targetW
			scaled.SetNRGBA(x, y, canvas.NRGBAAt(sx, sy))
		}
	}

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, scaled); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func drawOverlayIfValid(dst *image.NRGBA, src image.Image, srcX, srcY, w, h, dstX, dstY int) {
	if isSolidOpaqueFiller(src, srcX, srcY, w, h) {
		return
	}
	blitSkinRegion(dst, src, srcX, srcY, w, h, dstX, dstY, false, false)
}

func isSolidOpaqueFiller(src image.Image, srcX, srcY, w, h int) bool {
	b := src.Bounds()
	var first color.NRGBA
	haveFirst := false
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBAModel.Convert(src.At(b.Min.X+srcX+x, b.Min.Y+srcY+y)).(color.NRGBA)
			if c.A != 255 {
				return false
			}
			if !haveFirst {
				first = c
				haveFirst = true
			} else if c.R != first.R || c.G != first.G || c.B != first.B {
				return false
			}
		}
	}
	return haveFirst
}

func blitSkinRegion(dst *image.NRGBA, src image.Image, srcX, srcY, w, h, dstX, dstY int, mirrorX, opaqueBase bool) {
	b := src.Bounds()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sx := srcX + x
			if mirrorX {
				sx = srcX + (w - 1 - x)
			}
			c := color.NRGBAModel.Convert(src.At(b.Min.X+sx, b.Min.Y+srcY+y)).(color.NRGBA)
			if c.A == 0 {
				continue
			}
			dx, dy := dstX+x, dstY+y
			if opaqueBase {
				dst.SetNRGBA(dx, dy, color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255})
				continue
			}
			dst.SetNRGBA(dx, dy, alphaOver(dst.NRGBAAt(dx, dy), c))
		}
	}
}

func alphaOver(bg, fg color.NRGBA) color.NRGBA {
	if fg.A == 255 || bg.A == 0 {
		return fg
	}
	fa := uint32(fg.A)
	ba := uint32(bg.A)
	invFa := 255 - fa
	outA := fa + (ba*invFa+127)/255
	if outA == 0 {
		return color.NRGBA{}
	}
	blend := func(fc, bc uint8) uint8 {
		num := uint32(fc)*fa*255 + uint32(bc)*ba*invFa
		den := outA * 255
		return uint8((num + den/2) / den)
	}
	return color.NRGBA{
		R: blend(fg.R, bg.R),
		G: blend(fg.G, bg.G),
		B: blend(fg.B, bg.B),
		A: uint8(outA),
	}
}
