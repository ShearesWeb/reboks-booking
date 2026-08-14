package main

import "strings"

// homoglyphs folds glyph pairs that are near-identical in the REBOKS captcha
// font. The folded score is a diagnostic ceiling, NOT a usable accuracy: the
// solver has to type its answer back to REBOKS, which does not accept a
// homoglyph. Kept identical to captcha_util.py so the two harnesses agree.
var homoglyphs = strings.NewReplacer(
	"O", "0", "o", "0", "D", "0", "Q", "0",
	"I", "1", "l", "1", "i", "1", "L", "1",
	"S", "5", "s", "5",
	"Z", "2", "z", "2",
	"B", "8",
	"G", "6",
)

func fold(s string) string { return strings.ToLower(homoglyphs.Replace(s)) }

// editDistance is Levenshtein over runes, iterative two-row form.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(min(prev[j]+1, cur[j-1]+1), prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

// row is one sample's verdict.
type row struct {
	File           string `json:"file"`
	GT             string `json:"gt"`
	Pred           string `json:"pred"`
	Err            string `json:"err,omitempty"`
	Exact          int    `json:"exact"`
	ExactCI        int    `json:"exact_ci"`
	ExactHomoglyph int    `json:"exact_homoglyph"`
	Edit           int    `json:"edit"`
	Len            int    `json:"len"`
}

func score(file, gt, pred string, err error) row {
	r := row{File: file, GT: gt, Pred: pred, Len: len([]rune(gt))}
	if err != nil {
		r.Err = err.Error()
	}
	if pred == gt {
		r.Exact = 1
	}
	if strings.EqualFold(pred, gt) {
		r.ExactCI = 1
	}
	if fold(pred) == fold(gt) {
		r.ExactHomoglyph = 1
	}
	r.Edit = editDistance(pred, gt)
	return r
}

// summary mirrors captcha_util.summarize so SVTRv2 and OCR.space are compared on
// exactly the same definitions.
type summary struct {
	Engine                    string  `json:"engine"`
	Crop                      bool    `json:"crop"`
	Samples                   int     `json:"samples"`
	Errors                    int     `json:"errors"`
	ExactMatch                float64 `json:"exact_match"`
	ExactMatchCaseInsensitive float64 `json:"exact_match_case_insensitive"`
	ExactMatchHomoglyphFolded float64 `json:"exact_match_homoglyph_folded"`
	CharAccuracy1MinusNER     float64 `json:"char_accuracy_1_minus_ner"`
	TotalEditDistance         int     `json:"total_edit_distance"`
	MeanLatencyMS             float64 `json:"mean_latency_ms"`
}

func summarize(rows []row, engine string, crop bool, meanLatencyMS float64) summary {
	s := summary{Engine: engine, Crop: crop, Samples: len(rows), MeanLatencyMS: round2(meanLatencyMS)}
	var chars, edits int
	for _, r := range rows {
		s.ExactMatch += float64(r.Exact)
		s.ExactMatchCaseInsensitive += float64(r.ExactCI)
		s.ExactMatchHomoglyphFolded += float64(r.ExactHomoglyph)
		chars += r.Len
		edits += r.Edit
		if r.Err != "" {
			s.Errors++
		}
	}
	n := float64(len(rows))
	s.ExactMatch = round2(100 * s.ExactMatch / n)
	s.ExactMatchCaseInsensitive = round2(100 * s.ExactMatchCaseInsensitive / n)
	s.ExactMatchHomoglyphFolded = round2(100 * s.ExactMatchHomoglyphFolded / n)
	s.CharAccuracy1MinusNER = round2(100 * (1 - float64(edits)/float64(chars)))
	s.TotalEditDistance = edits
	return s
}

func round2(f float64) float64 {
	return float64(int(f*100+0.5*sign(f))) / 100
}

func sign(f float64) float64 {
	if f < 0 {
		return -1
	}
	return 1
}
