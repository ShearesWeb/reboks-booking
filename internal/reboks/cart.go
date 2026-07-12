package reboks

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

var cartOptsRe = regexp.MustCompile(`data-options='(\{[^']+\})'`)

type cartOpts struct {
	ActivityID   string `json:"activityId"`
	SubvenueName string `json:"subvenueName"`
	BookingAt    string `json:"bookingAt"`
	TimeFrom     string `json:"timeFrom"`
	TimeTo       string `json:"timeTo"`
}

// parseCart ports parseCart: extract data-options JSON, dedup by
// subvenueName|bookingAt|timeFrom, skip malformed JSON.
func parseCart(html string) []model.CartItem {
	var items []model.CartItem
	seen := map[string]bool{}
	for _, m := range cartOptsRe.FindAllStringSubmatch(html, -1) {
		var o cartOpts
		if err := json.Unmarshal([]byte(m[1]), &o); err != nil {
			continue
		}
		key := o.SubvenueName + "|" + o.BookingAt + "|" + o.TimeFrom
		if seen[key] {
			continue
		}
		seen[key] = true
		items = append(items, model.CartItem{
			Activity: o.ActivityID,
			SubVenue: o.SubvenueName,
			Date:     o.BookingAt,
			TimeFrom: o.TimeFrom,
			TimeTo:   o.TimeTo,
		})
	}
	return items
}

// GetCart ports getCart: GET /cart then parse.
func (c *Client) GetCart() ([]model.CartItem, error) {
	html, err := c.GetHTML("/cart")
	if err != nil {
		return nil, err
	}
	return parseCart(html), nil
}

var cartDelRe = regexp.MustCompile(`class="deleteFacility"\s+data-id="(\d+)"\s+data-booking-id="(\d+)"`)

type cartDeletion struct {
	itemID    string
	bookingID string
}

func parseCartDeletions(html string) []cartDeletion {
	var dels []cartDeletion
	for _, m := range cartDelRe.FindAllStringSubmatch(html, -1) {
		dels = append(dels, cartDeletion{itemID: m[1], bookingID: m[2]})
	}
	return dels
}

// ClearCart ports clearCart: re-fetch /cart (refreshes csrf) before EACH delete
// POST; stop on empty cart or the 500-guard. Returns count. A non-2xx delete is
// an ERROR, not a silent break: items left in the cart get checked out with the
// next run's bookings, so the caller must know the clear was incomplete.
func (c *Client) ClearCart() (int, error) {
	deleted := 0
	for guard := 0; guard < 500; guard++ {
		html, err := c.GetHTML("/cart")
		if err != nil {
			return deleted, err
		}
		dels := parseCartDeletions(html)
		if len(dels) == 0 {
			break
		}
		d := dels[0]
		res, _, err := c.post("/cart/ajax/deleteFacility", url.Values{
			"csrf_test_name":        {c.CSRF()},
			"booking_id":            {d.bookingID},
			"shopping_cart_item_id": {d.itemID},
		})
		if err != nil {
			return deleted, err
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return deleted, fmt.Errorf("clear cart: delete item %s: status %d (cart not empty)", d.itemID, res.StatusCode)
		}
		deleted++
	}
	return deleted, nil
}

// AddToCart GETs the add-to-cart URL built from the current csrf; success =
// res.ok. Single attempt: the booking layer's retry queue owns retries, so a
// second retry layer here would multiply attempts (3x3=9) and hold a firing
// slot through the backoff.
func (c *Client) AddToCart(resultRows, params string) (bool, error) {
	return c.Get(BuildAddToCartURL(c.CSRF(), resultRows, params))
}

// Checkout ports checkout: refresh csrf via GET /cart, POST /cart with
// {csrf_test_name, remark, pay:"SUBMIT NOW"} following redirects; success =
// final URL contains /cart/success.
func (c *Client) Checkout(remark string) (bool, error) {
	if _, err := c.GetHTML("/cart"); err != nil {
		return false, err
	}
	final, err := c.PostFollowRedirect("/cart", url.Values{
		"csrf_test_name": {c.CSRF()},
		"remark":         {remark},
		"pay":            {"SUBMIT NOW"},
	})
	if err != nil {
		return false, err
	}
	return strings.Contains(final, "/cart/success"), nil
}
