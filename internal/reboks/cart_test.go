package reboks

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestParseCart(t *testing.T) {
	html := `
    <a class="deleteFacility" data-id="2538244" data-booking-id="1659202" data-options='{"activityId":"Swimming","subvenueName":"Swimming Lane 5","bookingAt":"2026-07-26","timeFrom":"09:00:00","timeTo":"10:00:00"}'></a>
    <a class="deleteFacility" data-id="2538245" data-booking-id="1659203" data-options='{"activityId":"Swimming","subvenueName":"Swimming Lane 5","bookingAt":"2026-07-26","timeFrom":"10:00:00","timeTo":"11:00:00"}'></a>
    <a class="deleteFacility" data-id="2538245" data-booking-id="1659203" data-options='{"activityId":"Swimming","subvenueName":"Swimming Lane 5","bookingAt":"2026-07-26","timeFrom":"10:00:00","timeTo":"11:00:00"}'></a>
  `
	items := parseCart(html)
	if len(items) != 2 {
		t.Fatalf("len(items) = %d, want 2 (third row is a dup)", len(items))
	}
	if items[0].Activity != "Swimming" || items[0].SubVenue != "Swimming Lane 5" ||
		items[0].Date != "2026-07-26" || items[0].TimeFrom != "09:00:00" || items[0].TimeTo != "10:00:00" {
		t.Fatalf("items[0] = %+v", items[0])
	}
	if items[1].TimeFrom != "10:00:00" {
		t.Fatalf("items[1] = %+v", items[1])
	}
}

func TestParseCartMalformedSkipped(t *testing.T) {
	html := `<a data-options='{not valid json}'></a><a data-options='{"subvenueName":"X","bookingAt":"d","timeFrom":"t","timeTo":"u","activityId":"a"}'></a>`
	items := parseCart(html)
	if len(items) != 1 {
		t.Fatalf("len(items) = %d, want 1 (malformed skipped)", len(items))
	}
}

func TestParseCartDeletions(t *testing.T) {
	html := `
      <a class="deleteFacility" data-id="2538244" data-booking-id="1659202" data-options='{}'></a>
      <a class="deleteFacility" data-id="2538245" data-booking-id="1659203" data-options='{}'></a>
    `
	dels := parseCartDeletions(html)
	if len(dels) != 2 {
		t.Fatalf("len(dels) = %d, want 2", len(dels))
	}
	if dels[0].itemID != "2538244" || dels[0].bookingID != "1659202" {
		t.Fatalf("dels[0] = %+v", dels[0])
	}
	if dels[1].itemID != "2538245" {
		t.Fatalf("dels[1] = %+v", dels[1])
	}
	if len(parseCartDeletions("<div>empty</div>")) != 0 {
		t.Fatal("empty cart should yield no deletions")
	}
}

func TestClearCartRefetchesCSRFEachDelete(t *testing.T) {
	var gets int32
	var deleteForms []string
	rows := []string{
		`<a class="deleteFacility" data-id="11" data-booking-id="22" data-options='{}'></a>` +
			`<a class="deleteFacility" data-id="33" data-booking-id="44" data-options='{}'></a>`,
		`<a class="deleteFacility" data-id="33" data-booking-id="44" data-options='{}'></a>`,
		`<div>empty</div>`,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&gets, 1)
		// Each /cart GET serves a FRESH, ROTATING csrf token and a cart that has
		// shrunk by one item since the previous GET (2 -> 1 -> 0 deletions).
		csrf := "csrf-" + string(rune('0'+n))
		idx := int(n) - 1
		if idx >= len(rows) {
			idx = len(rows) - 1
		}
		w.Write([]byte(`<input name="csrf_test_name" value="` + csrf + `">` + rows[idx]))
	})
	mux.HandleFunc("/cart/ajax/deleteFacility", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		deleteForms = append(deleteForms, r.PostForm.Encode())
		w.WriteHeader(200)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv)

	n, err := c.ClearCart()
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("deleted = %d, want 2", n)
	}
	if len(deleteForms) != 2 {
		t.Fatalf("delete POSTs = %d, want 2", len(deleteForms))
	}
	// POST #1 must carry the token from GET #1 (csrf-1) deleting the first item;
	// POST #2 must carry the FRESHLY re-fetched token from GET #2 (csrf-2).
	// This proves the CSRF rotates across iterations and the new value is used
	// each time (a stale/cached token would still read csrf-1 on POST #2).
	for _, want := range []string{"csrf_test_name=csrf-1", "booking_id=22", "shopping_cart_item_id=11"} {
		if !strings_Contains(deleteForms[0], want) {
			t.Errorf("delete form #1 %q missing %q", deleteForms[0], want)
		}
	}
	for _, want := range []string{"csrf_test_name=csrf-2", "booking_id=44", "shopping_cart_item_id=33"} {
		if !strings_Contains(deleteForms[1], want) {
			t.Errorf("delete form #2 %q missing %q", deleteForms[1], want)
		}
	}
}

func strings_Contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	}())
}

func TestPruneCartExcept(t *testing.T) {
	// Cart holds a wanted item (Stadium Field 1 @ 19:00) and an unintended one
	// (Outdoor Handball Court 2 @ 07:00 — the row-number-race slot). Prune must
	// delete exactly the handball row and leave the wanted one.
	good := `<a class="deleteFacility" data-id="11" data-booking-id="22" data-options='{"activityId":"a","subvenueName":"Stadium Field 1","bookingAt":"2026-09-14","timeFrom":"19:00:00","timeTo":"20:00:00"}'></a>`
	bad := `<a class="deleteFacility" data-id="33" data-booking-id="44" data-options='{"activityId":"a","subvenueName":"Outdoor Handball Court 2","bookingAt":"2026-09-14","timeFrom":"07:00:00","timeTo":"08:00:00"}'></a>`
	rows := []string{good + bad, good} // after the bad row is deleted, only good remains
	var deleteForms []string
	var gets int32
	mux := http.NewServeMux()
	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&gets, 1)
		idx := int(n) - 1
		if idx >= len(rows) {
			idx = len(rows) - 1
		}
		w.Write([]byte(`<input name="csrf_test_name" value="csrf-` + string(rune('0'+n)) + `">` + rows[idx]))
	})
	mux.HandleFunc("/cart/ajax/deleteFacility", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		deleteForms = append(deleteForms, r.PostForm.Encode())
		w.WriteHeader(200)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv)

	pruned, err := c.PruneCartExcept(func(it model.CartItem) bool {
		return it.SubVenue == "Stadium Field 1"
	})
	if err != nil {
		t.Fatal(err)
	}
	if pruned != 1 {
		t.Fatalf("pruned = %d, want 1 (only the handball row)", pruned)
	}
	if len(deleteForms) != 1 {
		t.Fatalf("delete POSTs = %d, want 1", len(deleteForms))
	}
	for _, want := range []string{"booking_id=44", "shopping_cart_item_id=33"} {
		if !strings_Contains(deleteForms[0], want) {
			t.Errorf("delete form %q missing %q (must target the handball row, not Stadium)", deleteForms[0], want)
		}
	}
}

func TestAddToCartSingleAttemptSucceeds(t *testing.T) {
	var calls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/facilities/group_booking", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(200)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv)
	c.csrf = "tok"
	ok, err := c.AddToCart("1|2", "732|284|9|d|d||5|73||")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("AddToCart returned false")
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestAddToCartSingleAttemptNoInternalRetry(t *testing.T) {
	// Retries are owned by the booking layer's retry queue; the client must
	// issue exactly ONE request per call (a second layer would multiply
	// attempts and hold a firing slot through the backoff).
	var calls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/facilities/group_booking", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(500)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv)
	c.csrf = "tok"
	ok, _ := c.AddToCart("1", "p")
	if ok {
		t.Fatal("AddToCart should report failure on a 500")
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestCheckoutSuccessDetection(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			http.Redirect(w, r, "/cart/success", http.StatusSeeOther)
			return
		}
		w.Write([]byte(`<input name="csrf_test_name" value="checkoutTok">`))
	})
	mux.HandleFunc("/cart/success", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv)
	ok, err := c.Checkout("ShearesHall")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("Checkout success not detected")
	}
}

func TestCheckoutFailureDetection(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			http.Redirect(w, r, "/cart?error=1", http.StatusSeeOther)
			return
		}
		w.Write([]byte(`<input name="csrf_test_name" value="t">`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv)
	ok, err := c.Checkout("x")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("Checkout should report failure when final URL lacks /cart/success")
	}
}

// The prune must say WHAT it deleted. On 2026-09-26 it removed 2 items and the
// log could only say "removed 2", so we could not tell which slot REBOKS had
// actually put in the cart for the stadium add.
func TestPruneCartExcept_logsEachRemovedItem(t *testing.T) {
	stray := `<a class="deleteFacility" data-id="33" data-booking-id="44" data-options='{"activityId":"a","subvenueName":"Stadium Field 1","bookingAt":"2026-11-27","timeFrom":"07:00:00","timeTo":"08:00:00"}'></a>`
	rows := []string{stray, ""}
	var gets int32
	mux := http.NewServeMux()
	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
		idx := int(atomic.AddInt32(&gets, 1)) - 1
		if idx >= len(rows) {
			idx = len(rows) - 1
		}
		w.Write([]byte(`<input name="csrf_test_name" value="csrf">` + rows[idx]))
	})
	mux.HandleFunc("/cart/ajax/deleteFacility", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv)

	var buf bytes.Buffer
	orig := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(orig)

	if _, err := c.PruneCartExcept(func(model.CartItem) bool { return false }); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	for _, want := range []string{"Stadium Field 1", "2026-11-27", "07:00:00"} {
		if !strings.Contains(got, want) {
			t.Errorf("prune log %q missing %q", got, want)
		}
	}
}
