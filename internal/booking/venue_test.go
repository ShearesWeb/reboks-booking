package booking

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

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

// scriptedSearcher returns pages[i] on the i-th search (the last page repeats)
// and records the add-to-cart call.
type scriptedSearcher struct {
	fakeSearcher
	pages     []string
	errs      []error // errs[i], when non-nil, is returned by the i-th search
	gets      int
	addOK     bool
	addResult string
	addParams string
}

func (s *scriptedSearcher) GetHTML(path string) (string, error) {
	p := s.pages[len(s.pages)-1]
	if s.gets < len(s.pages) {
		p = s.pages[s.gets]
	}
	i := s.gets
	s.gets++
	if i < len(s.errs) && s.errs[i] != nil {
		return "", s.errs[i]
	}
	return p, nil
}

func (s *scriptedSearcher) AddToCart(result, params string) (bool, error) {
	atomic.AddInt32(&s.addCalls, 1)
	s.addResult, s.addParams = result, params
	return s.addOK, nil
}

// Row 4 is a court we did not ask for; row 5 is a 9:30pm (off the hour) start.
const tennisVenueHTML = `<html><body>
<select name="group_activity_filter"></select>
<input type="hidden" id="params" value="732|266|6|2026-11-20|2026-11-20||5|||"/>
<table>
<tr><td>1</td><td>Kent Ridge - Outdoor Tennis Courts</td><td>Tennis Court 4</td><td>2026-11-20</td><td>7:00 pm</td><td>8:00 pm</td></tr>
<tr><td>2</td><td>Kent Ridge - Outdoor Tennis Courts</td><td>Tennis Court 4</td><td>2026-11-20</td><td>8:00 pm</td><td>9:00 pm</td></tr>
<tr><td>3</td><td>Kent Ridge - Outdoor Tennis Courts</td><td>Tennis Court 5</td><td>2026-11-20</td><td>7:00 pm</td><td>8:00 pm</td></tr>
<tr><td>4</td><td>Kent Ridge - Outdoor Tennis Courts</td><td>Tennis Court 9</td><td>2026-11-20</td><td>7:00 pm</td><td>8:00 pm</td></tr>
<tr><td>5</td><td>Kent Ridge - Outdoor Tennis Courts</td><td>Tennis Court 5</td><td>2026-11-20</td><td>9:30 pm</td><td>10:30 pm</td></tr>
</table></body></html>`

const emptyBookingPageHTML = `<html><select name="group_activity_filter"></select><table></table></html>`

func tennisMembers() []shot {
	return []shot{
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19, 20),
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19, 20),
	}
}

func TestFireVenueGroup_oneSearchOneAddAcrossCourts(t *testing.T) {
	s := &scriptedSearcher{pages: []string{tennisVenueHTML}, addOK: true}
	res, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false)
	if err != nil {
		t.Fatal(err)
	}
	if s.gets != 1 || s.addCalls != 1 {
		t.Fatalf("searches=%d adds=%d, want exactly 1 and 1", s.gets, s.addCalls)
	}
	if s.addResult != "1|2|3" {
		t.Fatalf("add result %q, want \"1|2|3\" (never the unwanted court or the 9:30pm row)", s.addResult)
	}
	if s.addParams != "732|266|6|2026-11-20|2026-11-20||5|||" {
		t.Fatalf("add params %q, want the server's blank-court token", s.addParams)
	}
	if !res.Added["Tennis Court 4"][19] || !res.Added["Tennis Court 4"][20] || !res.Added["Tennis Court 5"][19] || res.Added["Tennis Court 5"][20] {
		t.Fatalf("added = %v", res.Added)
	}
	if res.Parsed != 5 || res.Posted != 3 {
		t.Fatalf("parsed=%d posted=%d, want 5 and 3", res.Parsed, res.Posted)
	}
	// Courts 4, 5 and 9 appear in the rows; 4 and 5 are members.
	if res.RowCourts != 3 || res.MatchedCourts != 2 {
		t.Fatalf("rowCourts=%d matchedCourts=%d, want 3 and 2", res.RowCourts, res.MatchedCourts)
	}
}

func TestFireVenueGroup_retriesOnceOnBrokenPage(t *testing.T) {
	s := &scriptedSearcher{pages: []string{`""`, tennisVenueHTML}, addOK: true}
	if _, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false); err != nil {
		t.Fatal(err)
	}
	if s.gets != 2 || s.addCalls != 1 {
		t.Fatalf("searches=%d adds=%d, want one retry then one add", s.gets, s.addCalls)
	}
}

func TestFireVenueGroup_noMemberNameMatchesIsVisible(t *testing.T) {
	m := []shot{vshot(testISO, tennisVenue, tennisAct, "Tennis Court 04", "52", 4, 19)}
	s := &scriptedSearcher{pages: []string{tennisVenueHTML}, addOK: true}
	res, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", m, false)
	if err != nil || s.addCalls != 0 {
		t.Fatalf("err=%v adds=%d, want nothing added", err, s.addCalls)
	}
	if res.Parsed != 5 || res.RowCourts != 3 || res.MatchedCourts != 0 {
		t.Fatalf("parsed=%d rowCourts=%d matchedCourts=%d, want 5, 3, 0", res.Parsed, res.RowCourts, res.MatchedCourts)
	}
}

func TestFireVenueGroup_retriesOnceOnConnectionError(t *testing.T) {
	s := &scriptedSearcher{pages: []string{"", tennisVenueHTML}, errs: []error{errors.New("connection reset by peer")}, addOK: true}
	if _, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false); err != nil {
		t.Fatal(err)
	}
	if s.gets != 2 || s.addCalls != 1 {
		t.Fatalf("searches=%d adds=%d, want one retry then one add", s.gets, s.addCalls)
	}
}

func TestFireVenueGroup_connectionErrorTwiceIsErrorAfterOneRetry(t *testing.T) {
	boom := errors.New("connection refused")
	s := &scriptedSearcher{pages: []string{""}, errs: []error{boom, boom, boom}, addOK: true}
	_, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false)
	if err == nil || s.gets != 2 || s.addCalls != 0 {
		t.Fatalf("err=%v searches=%d adds=%d, want an error after exactly one retry and no add", err, s.gets, s.addCalls)
	}
}

// A request-level timeout (the HTTP client's 30s cap) reports itself as
// context.DeadlineExceeded even though the run is still live, so it must get
// the immediate retry like any other transport error (Codex P2 on #56).
func TestFireVenueGroup_retriesRequestTimeoutWhileRunIsLive(t *testing.T) {
	for _, reqErr := range []error{
		fmt.Errorf("get: %w", context.DeadlineExceeded),
		fmt.Errorf("get: %w", context.Canceled),
	} {
		t.Run(reqErr.Error(), func(t *testing.T) {
			s := &scriptedSearcher{pages: []string{"", tennisVenueHTML}, errs: []error{reqErr}, addOK: true}
			if _, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false); err != nil {
				t.Fatal(err)
			}
			if s.gets != 2 || s.addCalls != 1 {
				t.Fatalf("searches=%d adds=%d, want one retry then one add", s.gets, s.addCalls)
			}
		})
	}
}

// Only the run ending (its own ctx cancelled or past its deadline) skips the retry.
func TestFireVenueGroup_doesNotRetryWhenRunIsOver(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel2()
	for name, ctx := range map[string]context.Context{"cancelled run": cancelled, "expired run": expired} {
		t.Run(name, func(t *testing.T) {
			s := &scriptedSearcher{pages: []string{tennisVenueHTML}, errs: []error{errors.New("transport closed")}, addOK: true}
			_, err := fireVenueGroup(ctx, s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false)
			if err == nil || s.gets > 1 || s.addCalls != 0 {
				t.Fatalf("err=%v searches=%d adds=%d, want an error, no retry, no add", err, s.gets, s.addCalls)
			}
		})
	}
}

func TestFireVenueGroup_doesNotRetryValidEmptyPage(t *testing.T) {
	s := &scriptedSearcher{pages: []string{emptyBookingPageHTML, tennisVenueHTML}, addOK: true}
	res, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false)
	if err != nil || s.gets != 1 || s.addCalls != 0 || res.Added != nil {
		t.Fatalf("err=%v searches=%d adds=%d added=%v, want one search and nothing added", err, s.gets, s.addCalls, res.Added)
	}
}

func TestFireVenueGroup_brokenTwiceIsError(t *testing.T) {
	s := &scriptedSearcher{pages: []string{`""`, `""`}, addOK: true}
	_, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false)
	if err == nil || s.gets != 2 || s.addCalls != 0 {
		t.Fatalf("err=%v searches=%d adds=%d, want an error after exactly one retry and no add", err, s.gets, s.addCalls)
	}
}

func TestFireVenueGroup_addNotOKAddsNothing(t *testing.T) {
	s := &scriptedSearcher{pages: []string{tennisVenueHTML}, addOK: false}
	res, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false)
	if err == nil || res.Added != nil || s.addCalls != 1 {
		t.Fatalf("err=%v added=%v adds=%d, want an error, nothing added, no retry", err, res.Added, s.addCalls)
	}
}

func TestFireVenueGroup_dryRunNeverAdds(t *testing.T) {
	s := &scriptedSearcher{pages: []string{tennisVenueHTML}, addOK: true}
	res, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), true)
	if err != nil || s.addCalls != 0 || res.Added != nil || res.Posted != 3 {
		t.Fatalf("err=%v adds=%d added=%v posted=%d", err, s.addCalls, res.Added, res.Posted)
	}
}

// A retry or the second pass re-fires a partly booked venue shot: only hours
// still wanted may be sent.
func TestFireVenueGroup_sendsOnlyStillWantedHours(t *testing.T) {
	m := tennisMembers()
	delete(m[0].Wanted, 19) // Court 4 19:00 already booked
	s := &scriptedSearcher{pages: []string{tennisVenueHTML}, addOK: true}
	if _, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", m, false); err != nil {
		t.Fatal(err)
	}
	if s.addResult != "2|3" {
		t.Fatalf("add result %q, want \"2|3\"", s.addResult)
	}
}

func TestApplyVenueAdds_crossesOffPerCourt(t *testing.T) {
	m := tennisMembers()
	done := applyVenueAdds(m, map[string]map[int]bool{"Tennis Court 4": {19: true, 20: true}, "Tennis Court 5": {19: true}})
	if done || len(m[0].Wanted) != 0 || len(m[1].Wanted) != 1 || !m[1].Wanted[20] {
		t.Fatalf("done=%v wanted4=%v wanted5=%v", done, m[0].Wanted, m[1].Wanted)
	}
	if !applyVenueAdds(m, map[string]map[int]bool{"Tennis Court 5": {20: true}}) {
		t.Fatal("want done once every member's Wanted is empty")
	}
}

func TestApplyVenueAdds_duplicateCourtBothCrossedOff(t *testing.T) {
	m := []shot{
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19),
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19),
	}
	if !applyVenueAdds(m, map[string]map[int]bool{"Tennis Court 4": {19: true}}) {
		t.Fatalf("both duplicate members must be crossed off: %v %v", m[0].Wanted, m[1].Wanted)
	}
}
