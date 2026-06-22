package reboks

import (
	"testing"
	"time"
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
