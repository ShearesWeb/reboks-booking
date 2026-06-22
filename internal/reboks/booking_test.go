package reboks

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestNormalizeHour(t *testing.T) {
	cases := []struct{ in, want string }{
		{"9:00 am", "9:00"},
		{"10:00 PM", "22:00"},
		{"12:00 am", "0:00"},
		{"12:00 pm", "12:00"},
		{"18:00", "18:00"},
		{"21:00", "21:00"},
		{"not a time", "not a time"},
	}
	for _, c := range cases {
		if got := NormalizeHour(c.in); got != c.want {
			t.Errorf("NormalizeHour(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFormatDateHuman(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Singapore")
	d := time.Date(2026, time.July, 25, 0, 0, 0, 0, loc)
	if got := FormatDateHuman(d); got != "Sat, 25 Jul 2026" {
		t.Fatalf("FormatDateHuman = %q, want %q", got, "Sat, 25 Jul 2026")
	}
	d2 := time.Date(2026, time.August, 5, 0, 0, 0, 0, loc)
	if got := FormatDateHuman(d2); got != "Wed, 05 Aug 2026" {
		t.Fatalf("FormatDateHuman = %q, want %q (zero-padded day)", got, "Wed, 05 Aug 2026")
	}
}

func TestBuildSearchURL(t *testing.T) {
	s := config.Settings{GroupTwo: "108"}
	ids := model.ReboksIDs{ActivityID: "284", VenueID: "9", SubVenueID: "73"}
	got := BuildSearchURL(s, ids, "Sat, 25 Jul 2026", "Sat, 25 Jul 2026", "abc123")
	for _, want := range []string{
		"csrf_test_name=abc123",
		"group_filter_one=94",
		"group_filter_two=108",
		"group_activity_filter=284",
		"group_venue_filter=9",
		"group_subvenue_filter=73",
		"search=Search",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if !strings.HasPrefix(got, "/facilities/group_booking?") {
		t.Errorf("bad path prefix: %q", got)
	}
	// human dates must be URL-encoded into date_filter_from/to
	if !strings.Contains(got, "date_filter_from="+url.QueryEscape("Sat, 25 Jul 2026")) {
		t.Errorf("date_filter_from not encoded: %q", got)
	}
}
