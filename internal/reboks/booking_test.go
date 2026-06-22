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
		// empty-valued params must still be present as key=
		"day_filter=",
		"time_filter_from=",
		"time_filter_to=",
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
	// Param order is INSERTION order (matching TS URLSearchParams), NOT
	// alphabetical. Lock the exact ordered query so a future refactor cannot
	// silently re-alphabetize (e.g. by reverting to url.Values.Encode).
	wantURL := "/facilities/group_booking?" +
		"csrf_test_name=abc123" +
		"&group_filter_one=94" +
		"&group_filter_two=108" +
		"&group_activity_filter=284" +
		"&group_venue_filter=9" +
		"&group_subvenue_filter=73" +
		"&day_filter=" +
		"&date_filter_from=" + url.QueryEscape("Sat, 25 Jul 2026") +
		"&date_filter_to=" + url.QueryEscape("Sat, 25 Jul 2026") +
		"&time_filter_from=" +
		"&time_filter_to=" +
		"&search=Search"
	if got != wantURL {
		t.Errorf("ordered URL mismatch:\n got  %q\n want %q", got, wantURL)
	}
}

func TestParseSearchResults(t *testing.T) {
	html := `
        <table id="table_exclusive">
          <thead><tr><th>No</th><th>Venue</th><th>Sub</th><th>Date</th><th>From</th><th>To</th></tr></thead>
          <tbody>
            <tr>
              <td>1</td>
              <td>Swimming Pool</td>
              <td>Lane 5</td>
              <td>2026-07-25</td>
              <td>9:00 am</td>
              <td>10:00 am</td>
            </tr>
            <tr>
              <td>2</td>
              <td>Swimming Pool</td>
              <td>Lane 5</td>
              <td>2026-07-25</td>
              <td>10:00 am</td>
              <td>11:00 am</td>
            </tr>
          </tbody>
        </table>
        <input id="params" name="params" value="732|284|9|2026-07-25|2026-07-25||5|73||" />
      `
	slots, params := ParseSearchResults(html)
	if len(slots) != 2 {
		t.Fatalf("len(slots) = %d, want 2", len(slots))
	}
	if slots[0].RowNum != 1 || slots[0].SubVenue != "Lane 5" || slots[0].TimeFrom != "9:00 am" {
		t.Fatalf("slots[0] = %+v", slots[0])
	}
	if slots[1].RowNum != 2 || slots[1].TimeTo != "11:00 am" {
		t.Fatalf("slots[1] = %+v", slots[1])
	}
	if params != "732|284|9|2026-07-25|2026-07-25||5|73||" {
		t.Fatalf("params = %q", params)
	}
}

func TestParseSearchResultsEmpty(t *testing.T) {
	slots, params := ParseSearchResults("<div>No facility found</div>")
	if len(slots) != 0 {
		t.Fatalf("len(slots) = %d, want 0", len(slots))
	}
	if params != "" {
		t.Fatalf("params = %q, want empty", params)
	}
}
