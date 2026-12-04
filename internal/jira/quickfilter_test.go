package jira

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchQuickFilters_Paginates(t *testing.T) {
	fake := newFakeJira()
	defer fake.close()

	fake.handle("GET /rest/agile/1.0/board/1/quickfilter", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("startAt") == "0" {
			jsonResponse(w, quickFilterResponse{Values: []QuickFilter{{ID: 1, Name: "A", JQL: `statusCategory = "Done" OR x = 1`}}})
			return
		}
		jsonResponse(w, quickFilterResponse{StartAt: 1, IsLast: true, Values: []QuickFilter{{ID: 2, Name: "B", JQL: "y = 2"}}})
	})

	got, err := fake.client().FetchQuickFilters(1)
	require.NoError(t, err)
	is := assert.New(t)
	is.Len(got, 2)
	is.Equal(`statusCategory = "Done" OR x = 1`, got[0].JQL)
	is.Equal("B", got[1].Name)
}

func TestFetchKeysByJQL_PassesJQLAndPaginates(t *testing.T) {
	fake := newFakeJira()
	defer fake.close()

	const jql = `a = "b" OR (c CHANGED DURING (-2w, now()))`
	fake.handle("GET /rest/agile/1.0/board/1/issue", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, jql, r.URL.Query().Get("jql"))
		startAt, _ := strconv.Atoi(r.URL.Query().Get("startAt"))
		var issues []issue
		for i := startAt; i < min(startAt+50, 60); i++ {
			issues = append(issues, issue{Key: "P-" + strconv.Itoa(i)})
		}
		jsonResponse(w, boardIssuesResponse{Total: 60, Issues: issues})
	})

	keys, err := fake.client().FetchKeysByJQL(1, jql)
	require.NoError(t, err)
	assert.Len(t, keys, 60)
}

func TestMatchQuickFilter(t *testing.T) {
	is := assert.New(t)
	fs := []QuickFilter{{ID: 18953, Name: "Recent"}, {ID: 7, Name: "Mine"}}
	f, ok := MatchQuickFilter(fs, "recent")
	is.True(ok)
	is.Equal(18953, f.ID)
	f, ok = MatchQuickFilter(fs, "7")
	is.True(ok)
	is.Equal("Mine", f.Name)
	_, ok = MatchQuickFilter(fs, "nope")
	is.False(ok)
}
