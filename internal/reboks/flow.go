package reboks

import "net/url"

const profileSupplementaryPath = "/profile/supplementary"

// SelectGroup performs the group-selection POST. CodeIgniter rotates the csrf
// after every POST, so GET the page first to scrape a fresh token, then POST it
// with the group sid.
func (c *Client) SelectGroup(sid string) error {
	if _, err := c.GetHTML(profileSupplementaryPath); err != nil {
		return err
	}
	_, err := c.PostHTML(profileSupplementaryPath, url.Values{
		"csrf_test_name": {c.CSRF()},
		"sid":            {sid},
	})
	return err
}

// InitExclusiveSession ports initExclusiveSession: GET the exclusive-booking page
// (establishes the exclusive session + refreshes csrf).
func (c *Client) InitExclusiveSession() error {
	_, err := c.GetHTML(groupExclusivePath)
	return err
}
