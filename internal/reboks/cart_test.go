package reboks

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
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
	mux := http.NewServeMux()
	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&gets, 1)
		// Each /cart GET serves a FRESH csrf token; first GET has one item left,
		// second GET empties the cart.
		csrf := "csrf-" + string(rune('0'+n))
		if n == 1 {
			w.Write([]byte(`<input name="csrf_test_name" value="` + csrf + `">` +
				`<a class="deleteFacility" data-id="11" data-booking-id="22" data-options='{}'></a>`))
			return
		}
		w.Write([]byte(`<input name="csrf_test_name" value="` + csrf + `"><div>empty</div>`))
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
	if n != 1 {
		t.Fatalf("deleted = %d, want 1", n)
	}
	if len(deleteForms) != 1 {
		t.Fatalf("delete POSTs = %d, want 1", len(deleteForms))
	}
	f := deleteForms[0]
	for _, want := range []string{"csrf_test_name=csrf-1", "booking_id=22", "shopping_cart_item_id=11"} {
		if !strings_Contains(f, want) {
			t.Errorf("delete form %q missing %q", f, want)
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
