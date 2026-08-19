package main

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

// canvas paints a white image with a black rectangle of ink at the given bounds.
func canvas(w, h int, ink image.Rectangle) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.White)
		}
	}
	for y := ink.Min.Y; y < ink.Max.Y; y++ {
		for x := ink.Min.X; x < ink.Max.X; x++ {
			img.Set(x, y, color.Black)
		}
	}
	return img
}

func TestTightCropFindsInkBox(t *testing.T) {
	img := canvas(100, 50, image.Rect(40, 20, 60, 30))
	got := TightCrop(img, 0, 128).Bounds()
	want := image.Rect(40, 20, 60, 30)
	if got != want {
		t.Fatalf("bounds = %v, want %v", got, want)
	}
}

func TestTightCropAppliesPadding(t *testing.T) {
	img := canvas(100, 50, image.Rect(40, 20, 60, 30))
	got := TightCrop(img, 5, 128).Bounds()
	want := image.Rect(35, 15, 65, 35)
	if got != want {
		t.Fatalf("bounds = %v, want %v", got, want)
	}
}

func TestTightCropClampsPaddingToImage(t *testing.T) {
	// Ink touching the top-left corner: padding must not escape the image.
	img := canvas(20, 20, image.Rect(0, 0, 4, 4))
	got := TightCrop(img, 6, 128).Bounds()
	want := image.Rect(0, 0, 10, 10)
	if got != want {
		t.Fatalf("bounds = %v, want %v", got, want)
	}
}

func TestTightCropBlankImageReturnsInput(t *testing.T) {
	// No pixel below threshold: returning the input beats returning a 0x0 crop,
	// which would make the upload useless.
	img := canvas(30, 10, image.Rect(0, 0, 0, 0))
	got := TightCrop(img, 4, 128).Bounds()
	if want := img.Bounds(); got != want {
		t.Fatalf("bounds = %v, want %v", got, want)
	}
}

func TestTightCropThresholdSelectsInk(t *testing.T) {
	// Mid-gray ink: below a high threshold, above a low one.
	img := canvas(40, 20, image.Rect(10, 5, 20, 12))
	for y := 5; y < 12; y++ {
		for x := 10; x < 20; x++ {
			img.Set(x, y, color.Gray{Y: 100})
		}
	}
	if got, want := TightCrop(img, 0, 128).Bounds(), image.Rect(10, 5, 20, 12); got != want {
		t.Fatalf("thresh=128: bounds = %v, want %v", got, want)
	}
	if got, want := TightCrop(img, 0, 50).Bounds(), img.Bounds(); got != want {
		t.Fatalf("thresh=50: bounds = %v, want %v (no ink expected)", got, want)
	}
}

func TestEncodePNGRoundTrips(t *testing.T) {
	img := canvas(30, 12, image.Rect(5, 3, 15, 9))
	blob, err := encodePNG(TightCrop(img, 2, 128))
	if err != nil {
		t.Fatalf("encodePNG: %v", err)
	}
	if len(blob) == 0 {
		t.Fatal("encodePNG returned no bytes")
	}
	decoded, format, err := image.Decode(bytes.NewReader(blob))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if format != "png" {
		t.Fatalf("format = %q, want png", format)
	}
	// SubImage keeps parent coordinates; the encoded PNG is normalised to origin.
	if got, want := decoded.Bounds().Dx(), 14; got != want {
		t.Fatalf("width = %d, want %d", got, want)
	}
	if got, want := decoded.Bounds().Dy(), 10; got != want {
		t.Fatalf("height = %d, want %d", got, want)
	}
}

func TestEditDistance(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"", "", 0},
		{"0UpKE", "0UpKE", 0},
		{"OUpKE", "0UpKE", 1}, // the one real SVTRv2 miss: O for zero
		{"nN9H", "8nN9H", 1},  // dropped leading character
		{"isbzQ", "iSbzQ", 1}, // case slip
		{"", "8jggC", 5},      // empty prediction
		{"abc", "cba", 2},
	}
	for _, c := range cases {
		if got := editDistance(c.a, c.b); got != c.want {
			t.Errorf("editDistance(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestScoreVerdicts(t *testing.T) {
	exact := score("a.jpg", "0UpKE", "0UpKE", nil)
	if exact.Exact != 1 || exact.ExactCI != 1 || exact.ExactHomoglyph != 1 || exact.Edit != 0 {
		t.Fatalf("exact match scored %+v", exact)
	}

	caseSlip := score("b.jpg", "iSbzQ", "isbzQ", nil)
	if caseSlip.Exact != 0 || caseSlip.ExactCI != 1 {
		t.Fatalf("case slip scored %+v", caseSlip)
	}

	// O-for-zero fails exactly and case-insensitively, but survives folding.
	homoglyph := score("c.jpg", "0UpKE", "OUpKE", nil)
	if homoglyph.Exact != 0 || homoglyph.ExactCI != 0 || homoglyph.ExactHomoglyph != 1 {
		t.Fatalf("homoglyph scored %+v", homoglyph)
	}

	wrong := score("d.jpg", "8jggC", "Z", nil)
	if wrong.Exact != 0 || wrong.ExactHomoglyph != 0 || wrong.Edit != 5 {
		t.Fatalf("wrong scored %+v", wrong)
	}
}

func TestSummarizeMatchesPythonDefinitions(t *testing.T) {
	// The measured SVTRv2 raw+crop result: 14/15 exact, the miss being O-for-zero,
	// one edit over 75 characters.
	rows := make([]row, 0, 15)
	rows = append(rows, score("0UpKE.jpg", "0UpKE", "OUpKE", nil))
	for _, gt := range []string{
		"4ArFq", "4K4Oc", "8IVsf", "8jggC", "8nN9H", "EeicC", "FHenq",
		"bKsoN", "drMew", "iSbzQ", "jrg4n", "pNBZk", "qWUM2", "qzjTU",
	} {
		rows = append(rows, score(gt+".jpg", gt, gt, nil))
	}
	sum := summarize(rows, "test", true, 20.88)
	if sum.Samples != 15 {
		t.Fatalf("samples = %d, want 15", sum.Samples)
	}
	if sum.ExactMatch != 93.33 {
		t.Errorf("exact_match = %.2f, want 93.33", sum.ExactMatch)
	}
	if sum.ExactMatchHomoglyphFolded != 100 {
		t.Errorf("homoglyph_folded = %.2f, want 100", sum.ExactMatchHomoglyphFolded)
	}
	if sum.TotalEditDistance != 1 {
		t.Errorf("total_edit_distance = %d, want 1", sum.TotalEditDistance)
	}
	if sum.CharAccuracy1MinusNER != 98.67 {
		t.Errorf("char_accuracy = %.2f, want 98.67", sum.CharAccuracy1MinusNER)
	}
}

func TestLabelOf(t *testing.T) {
	cases := map[string]string{
		"data/raw/4K4Oc.jpg":     "4K4Oc",
		"data/pre/4K4Oc.pre.png": "4K4Oc",
		"data/raw/EeicC.jpeg":    "EeicC",
		"data/raw/pNBZk.png":     "pNBZk",
	}
	for in, want := range cases {
		if got := labelOf(in); got != want {
			t.Errorf("labelOf(%q) = %q, want %q", in, got, want)
		}
	}
}
