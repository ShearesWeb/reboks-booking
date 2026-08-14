package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// TightCrop returns img cropped to the bounding box of its "ink" — pixels whose
// luminance is below thresh — grown by pad pixels on every side.
//
// This is the single highest-impact step in captcha recognition here. A
// scene-text recognizer is trained on tight word crops; fed the full REBOKS
// captcha frame with its wide margins the glyphs come out tiny after the
// aspect-ratio resize, and accuracy collapses. See ../README.md for the numbers.
//
// If no pixel is below thresh (a blank or inverted image) the input bounds are
// returned unchanged, so the caller never ends up with a zero-sized image.
func TightCrop(img image.Image, pad int, thresh uint8) image.Image {
	b := img.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X-1, b.Min.Y-1

	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if luminance(img.At(x, y)) >= thresh {
				continue
			}
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
		}
	}
	if maxX < minX || maxY < minY {
		return img
	}

	box := image.Rect(minX-pad, minY-pad, maxX+1+pad, maxY+1+pad).Intersect(b)
	// SubImage shares pixels with the parent; that is fine, nothing mutates it.
	if sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	}); ok {
		return sub.SubImage(box)
	}
	out := image.NewRGBA(box)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			out.Set(x, y, img.At(x, y))
		}
	}
	return out
}

// luminance collapses a colour to the 8-bit grayscale value that Go's
// color.GrayModel uses, matching PIL's `convert("L")` closely enough that the Go
// and Python crops agree on these samples.
func luminance(c color.Color) uint8 {
	return color.GrayModel.Convert(c).(color.Gray).Y
}

// encodePNG re-encodes an image for upload. OCR.space is told the filename is
// captcha.png, so PNG keeps the declared type honest and avoids stacking a
// second lossy JPEG generation on top of the one REBOKS already served.
func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
