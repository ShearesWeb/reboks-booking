package booking

import (
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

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

const (
	tennisVenue = "Kent Ridge - Outdoor Tennis Courts"
	tennisAct   = "Tennis Court 1 to 13 (Halls/RCs)"
	testISO     = "2026-11-20"
)

// vshot builds a per-court shot. subID is the court's REBOKS subvenue id.
func vshot(iso, venue, act, sub, subID string, prio int, hours ...int) shot {
	w := map[int]bool{}
	gh := map[int]bool{}
	for _, h := range hours {
		w[h] = true
		gh[h] = true
	}
	return shot{
		ISO:    iso,
		Human:  "Fri, 20 Nov 2026",
		Group:  bookingGroup{Venue: venue, SubVenue: sub, ReboksActivity: act, Priority: prio, Hours: gh},
		IDs:    model.ReboksIDs{ActivityID: "266", VenueID: "6", SubVenueID: subID},
		Wanted: w,
	}
}

func TestMergeVenueShots_emptySwitchIsIdentity(t *testing.T) {
	in := []shot{
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19, 20),
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19, 20),
	}
	out := mergeVenueShots(in, map[string]bool{})
	if len(out) != 2 || len(out[0].Members) != 0 || len(out[1].Members) != 0 {
		t.Fatalf("empty switch changed the shots: %+v", out)
	}
}

func TestMergeVenueShots_mergesListedVenueKeepsPosition(t *testing.T) {
	in := []shot{
		vshot(testISO, "Kent Ridge - Stadium", "Stadium Field No 1 (Halls/RCs)", "Stadium Field 1", "62", 0, 19),
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19, 20),
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19, 20),
		vshot(testISO, "Kent Ridge - Squash Courts", "Squash Court 1-4 (Halls/RCs)", "Squash Court 1", "141", 5, 17),
	}
	out := mergeVenueShots(in, map[string]bool{tennisVenue: true})
	if len(out) != 3 {
		t.Fatalf("got %d shots, want 3 (stadium, one tennis venue shot, squash)", len(out))
	}
	if out[0].Group.SubVenue != "Stadium Field 1" || out[2].Group.SubVenue != "Squash Court 1" {
		t.Fatalf("other venues moved or changed: %+v", out)
	}
	v := out[1]
	if len(v.Members) != 2 || v.Group.Venue != tennisVenue || v.Group.ReboksActivity != tennisAct || v.Group.Priority != 4 {
		t.Fatalf("venue shot = %+v", v)
	}
	if v.IDs.SubVenueID != "" || v.IDs.ActivityID != "266" || v.IDs.VenueID != "6" {
		t.Fatalf("venue shot IDs = %+v, want empty subvenue id", v.IDs)
	}
	if v.Fallback != "732|266|6|2026-11-20|2026-11-20||5|||" {
		t.Fatalf("fallback params = %q", v.Fallback)
	}
}

func TestMergeVenueShots_leavesSingleCourtAndOtherActivities(t *testing.T) {
	in := []shot{
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19),
		vshot(testISO, tennisVenue, "Tennis (Halls/RCs) - After Hours (Start 9.30pm)", "Tennis Court 5", "53", 4, 21),
	}
	out := mergeVenueShots(in, map[string]bool{tennisVenue: true})
	if len(out) != 2 || len(out[0].Members) != 0 || len(out[1].Members) != 0 {
		t.Fatalf("merged a single-court group or across activities: %+v", out)
	}
}

func TestMergeVenueShots_groupsPerDate(t *testing.T) {
	in := []shot{
		vshot("2026-11-20", tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19),
		vshot("2026-11-20", tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19),
		vshot("2026-11-19", tennisVenue, tennisAct, "Tennis Court 4", "52", 14, 19),
		vshot("2026-11-19", tennisVenue, tennisAct, "Tennis Court 5", "53", 14, 19),
	}
	out := mergeVenueShots(in, map[string]bool{tennisVenue: true})
	if len(out) != 2 || out[0].ISO != "2026-11-20" || out[1].ISO != "2026-11-19" || len(out[0].Members) != 2 || len(out[1].Members) != 2 {
		t.Fatalf("got %+v, want one venue shot per date", out)
	}
}

func TestMergeVenueShots_membersShareWanted(t *testing.T) {
	a := vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19, 20)
	b := vshot(testISO, tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19, 20)
	out := mergeVenueShots([]shot{a, b}, map[string]bool{tennisVenue: true})
	delete(out[0].Members[0].Wanted, 19)
	if a.Wanted[19] {
		t.Fatal("crossing an hour off a member did not reach the original shot's Wanted")
	}
}

func TestMergeVenueShots_doesNotReMergeVenueShots(t *testing.T) {
	a := vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19)
	b := vshot(testISO, tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19)
	once := mergeVenueShots([]shot{a, b}, map[string]bool{tennisVenue: true})
	twice := mergeVenueShots(once, map[string]bool{tennisVenue: true})
	if len(twice) != 1 || len(twice[0].Members) != 2 {
		t.Fatalf("second merge changed the venue shot: %+v", twice)
	}
}

func TestUnmatchedVenues_reportsTypos(t *testing.T) {
	byISO := map[string][]shot{testISO: {vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19)}}
	got := unmatchedVenues(map[string]bool{tennisVenue: true, "Kent Ridge - outdoor tennis courts": true}, byISO)
	if len(got) != 1 || got[0] != "Kent Ridge - outdoor tennis courts" {
		t.Fatalf("got %v, want only the mis-cased name", got)
	}
}
