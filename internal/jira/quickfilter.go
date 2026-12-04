package jira

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// QuickFilter is a board quick filter. JQL is kept exactly as Jira returns it.
type QuickFilter struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	JQL  string `json:"jql"`
}

type quickFilterResponse struct {
	StartAt    int           `json:"startAt"`
	MaxResults int           `json:"maxResults"`
	IsLast     bool          `json:"isLast"`
	Values     []QuickFilter `json:"values"`
}

// FetchQuickFilters returns all quick filters of the board.
func (c *Client) FetchQuickFilters(boardID int) ([]QuickFilter, error) {
	var all []QuickFilter
	for startAt := 0; ; {
		u := fmt.Sprintf("%s/rest/agile/1.0/board/%d/quickfilter?startAt=%d&maxResults=50",
			c.BaseURL, boardID, startAt)
		var resp quickFilterResponse
		if err := c.getJSON(u, &resp); err != nil {
			return nil, fmt.Errorf("quick filters (offset %d): %w", startAt, err)
		}
		all = append(all, resp.Values...)
		if resp.IsLast || len(resp.Values) == 0 {
			return all, nil
		}
		startAt += len(resp.Values)
	}
}

// FetchKeysByJQL returns the keys of the board issues matching jql.
// The board endpoint already scopes the search to the board.
func (c *Client) FetchKeysByJQL(boardID int, jql string) ([]string, error) {
	var all []string
	for startAt := 0; ; startAt += 50 {
		u := fmt.Sprintf(
			"%s/rest/agile/1.0/board/%d/issue?startAt=%d&maxResults=50&fields=key&jql=%s",
			c.BaseURL, boardID, startAt, url.QueryEscape(jql))
		var resp boardIssuesResponse
		if err := c.getJSON(u, &resp); err != nil {
			return nil, fmt.Errorf("quick filter issues (offset %d): %w", startAt, err)
		}
		for _, iss := range resp.Issues {
			all = append(all, iss.Key)
		}
		if len(all) >= resp.Total || len(resp.Issues) == 0 {
			return all, nil
		}
	}
}

// MatchQuickFilter finds a quick filter by exact name (case-insensitive) or numeric id.
func MatchQuickFilter(filters []QuickFilter, nameOrID string) (QuickFilter, bool) {
	id, idErr := strconv.Atoi(nameOrID)
	for _, f := range filters {
		if strings.EqualFold(f.Name, nameOrID) || (idErr == nil && f.ID == id) {
			return f, true
		}
	}
	return QuickFilter{}, false
}
