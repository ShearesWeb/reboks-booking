package notify

import (
	"strings"
	"testing"
)

func tierNames(ts []OCRTier) string {
	names := make([]string, len(ts))
	for i, t := range ts {
		names[i] = t.Name
	}
	return strings.Join(names, ",")
}

func TestBuildTiers(t *testing.T) {
	cases := []struct{ engine, key, want string }{
		{"svtrv2", "k", "svtrv2,ocrspace"}, // default: full cascade
		{"svtrv2", "", "svtrv2"},           // no key -> svtrv2 only
		{"ocrspace", "k", "ocrspace"},      // rollback with key -> ocrspace only
		{"ocrspace", "", ""},               // rollback, no key -> human-only
	}
	for _, c := range cases {
		if got := tierNames(BuildTiers(c.engine, "127.0.0.1:8760", c.key, 5)); got != c.want {
			t.Errorf("engine=%q key?=%v: got %q want %q", c.engine, c.key != "", got, c.want)
		}
	}
}
