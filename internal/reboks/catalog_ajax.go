package reboks

import "strings"

type idName = struct {
	ID   string
	Name string
}

// GetCategories: /facilities/ajax/getGroupFilterLevelTwoByFilterOne/{groupOneID}.
func (c *Client) GetCategories(groupOneID string) ([]idName, error) {
	var resp struct {
		Categories []struct {
			CategoryID   string `json:"category_id"`
			CategoryName string `json:"category_name"`
		} `json:"categories"`
	}
	if err := c.GetJSON("/facilities/ajax/getGroupFilterLevelTwoByFilterOne/"+groupOneID, &resp); err != nil {
		return nil, err
	}
	out := make([]idName, 0, len(resp.Categories))
	for _, x := range resp.Categories {
		out = append(out, idName{ID: x.CategoryID, Name: strings.TrimSpace(x.CategoryName)})
	}
	return out, nil
}

// GetActivities: /facilities/ajax/getGroupActivityByFilterTwo/{categoryID}.
func (c *Client) GetActivities(categoryID string) ([]idName, error) {
	var resp struct {
		Activities []struct {
			ActivityID string `json:"activity_id"`
			Name       string `json:"name"`
		} `json:"activities"`
	}
	if err := c.GetJSON("/facilities/ajax/getGroupActivityByFilterTwo/"+categoryID, &resp); err != nil {
		return nil, err
	}
	out := make([]idName, 0, len(resp.Activities))
	for _, x := range resp.Activities {
		out = append(out, idName{ID: x.ActivityID, Name: strings.TrimSpace(x.Name)})
	}
	return out, nil
}

// GetVenues: /ajax/getVenues/{activityID}.
func (c *Client) GetVenues(activityID string) ([]idName, error) {
	var resp struct {
		Venues []struct {
			VenueID string `json:"venue_id"`
			Name    string `json:"name"`
		} `json:"venues"`
	}
	if err := c.GetJSON("/ajax/getVenues/"+activityID, &resp); err != nil {
		return nil, err
	}
	out := make([]idName, 0, len(resp.Venues))
	for _, x := range resp.Venues {
		out = append(out, idName{ID: x.VenueID, Name: strings.TrimSpace(x.Name)})
	}
	return out, nil
}

// GetSubVenues: /facilities/ajax/getSubvenueVenue/{venueID}/{activityID}.
func (c *Client) GetSubVenues(venueID, activityID string) ([]idName, error) {
	var resp struct {
		Venues []struct {
			VenueID string `json:"venue_id"`
			Name    string `json:"name"`
		} `json:"venues"`
	}
	if err := c.GetJSON("/facilities/ajax/getSubvenueVenue/"+venueID+"/"+activityID, &resp); err != nil {
		return nil, err
	}
	out := make([]idName, 0, len(resp.Venues))
	for _, x := range resp.Venues {
		out = append(out, idName{ID: x.VenueID, Name: strings.TrimSpace(x.Name)})
	}
	return out, nil
}
