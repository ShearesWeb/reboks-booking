package booking

import "testing"

func TestVenueSearchVenues_emptyByDefault(t *testing.T) {
	t.Setenv("REBOKS_VENUE_SEARCH", "")
	if got := venueSearchVenues(); len(got) != 0 {
		t.Fatalf("got %v, want empty (switch off by default)", got)
	}
}

func TestVenueSearchVenues_trimsAndSplits(t *testing.T) {
	t.Setenv("REBOKS_VENUE_SEARCH", " Kent Ridge - Outdoor Tennis Courts ,, Kent Ridge - Squash Courts ")
	got := venueSearchVenues()
	if len(got) != 2 || !got["Kent Ridge - Outdoor Tennis Courts"] || !got["Kent Ridge - Squash Courts"] {
		t.Fatalf("got %v, want the two venues, trimmed, empty entry dropped", got)
	}
}
