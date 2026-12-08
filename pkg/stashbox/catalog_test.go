package stashbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stashapp/stash/pkg/models"
	"github.com/stretchr/testify/assert"
)

func TestQueryCatalog(t *testing.T) {
	var gotVars map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(b, &req)
		gotVars = req.Variables
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"queryScenes":{"count":2,"scenes":[
			{"id":"a","title":"First","code":"X1","date":"2026-01-02","duration":1800,
			 "urls":[{"url":"https://other.example/a","type":"FANSITE"},{"url":"https://studio.example/a","type":"STUDIO"}],
			 "images":[{"url":"https://img/portrait","width":400,"height":600},{"url":"https://img/wide","width":1280,"height":720}],
			 "studio":{"name":"Studio"},"performers":[{"performer":{"name":"Jane"}}]},
			{"id":"b","title":null,"date":null,"duration":null,"urls":[],"images":[],"studio":null,"performers":[]}
		]}}}`))
	}))
	defer srv.Close()

	c := NewClient(models.StashBox{Endpoint: srv.URL, APIKey: "k"})
	page, err := c.QueryCatalog(context.Background(), CatalogFilter{PerformerID: "p1"}, 2, 40)
	if !assert.NoError(t, err) {
		return
	}

	input := gotVars["input"].(map[string]any)
	assert.Equal(t, float64(2), input["page"])
	assert.Equal(t, "DATE", input["sort"])
	assert.Equal(t, "DESC", input["direction"])
	assert.Equal(t, []any{"p1"}, input["performers"].(map[string]any)["value"])
	assert.Nil(t, input["studios"])

	assert.Equal(t, 2, page.Count)
	assert.Equal(t, CatalogScene{
		ID: "a", Title: "First", Code: "X1", Date: "2026-01-02", Duration: 1800,
		Image: "https://img/wide", URL: "https://studio.example/a", Studio: "Studio", Performers: []string{"Jane"},
	}, page.Scenes[0])
	assert.Equal(t, CatalogScene{ID: "b"}, page.Scenes[1])

	_, err = c.QueryCatalog(context.Background(), CatalogFilter{}, 1, 40)
	assert.Error(t, err)
}

func TestQueryCatalogStringIDFallback(t *testing.T) {
	var calls []any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Variables map[string]map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(b, &req)
		v := req.Variables["input"]["studios"]
		calls = append(calls, v)
		w.Header().Set("Content-Type", "application/json")
		if _, ok := v.(string); !ok {
			_, _ = w.Write([]byte(`{"errors":[{"message":"Variable \"$input\" got invalid value at \"input.studios\"; String cannot represent a non string value"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"queryScenes":{"count":1,"scenes":[{"id":"x","title":"T"}]}}}`))
	}))
	defer srv.Close()

	c := NewClient(models.StashBox{Endpoint: srv.URL})
	page, err := c.QueryCatalog(context.Background(), CatalogFilter{StudioID: "s1"}, 1, 10)
	if assert.NoError(t, err) {
		assert.Equal(t, 1, page.Count)
	}
	assert.Len(t, calls, 2)
	assert.Equal(t, "s1", calls[1])
}

func TestQueryCatalogThePornDB(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path + "?" + r.URL.RawQuery
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"data":[{"id":"s1","title":"T","date":"2026-11-30","duration":1338,"url":"https://site/x","image":"https://img/x","site":{"name":"Site"},"performers":[{"name":"Sweetie Fox"}]},{"id":"s2","title":null,"duration":null}],"meta":{"total":2069}}`))
	}))
	defer srv.Close()

	c := NewClient(models.StashBox{Endpoint: "https://theporndb.net/graphql", APIKey: "k"})
	c.tpdbAPIBase = srv.URL

	page, err := c.QueryCatalog(context.Background(), CatalogFilter{PerformerID: "p-1"}, 2, 20)
	if !assert.NoError(t, err) {
		return
	}
	assert.Equal(t, "/performers/p-1/scenes?page=2&per_page=20", gotPath)
	assert.Equal(t, "Bearer k", gotAuth)
	assert.Equal(t, 2069, page.Count)
	assert.Equal(t, CatalogScene{ID: "s1", Title: "T", Date: "2026-11-30", Duration: 1338, URL: "https://site/x", Image: "https://img/x", Studio: "Site", Performers: []string{"Sweetie Fox"}}, page.Scenes[0])
	assert.Equal(t, CatalogScene{ID: "s2"}, page.Scenes[1])

	_, err = c.QueryCatalog(context.Background(), CatalogFilter{StudioID: "st"}, 1, 10)
	assert.NoError(t, err)
	assert.Equal(t, "/sites/st/scenes?page=1&per_page=10", gotPath)
}

func TestQueryCatalogThePornDBLargePage(t *testing.T) {
	// 60 scenes in pages of 25; ask for the second page of 40 (items 40-59)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := strconv.Atoi(r.URL.Query().Get("page"))
		assert.Equal(t, "25", r.URL.Query().Get("per_page"))
		var items []string
		for i := (p - 1) * 25; i < min(p*25, 60); i++ {
			items = append(items, fmt.Sprintf(`{"id":"s%d"}`, i))
		}
		_, _ = fmt.Fprintf(w, `{"data":[%s],"meta":{"total":60}}`, strings.Join(items, ","))
	}))
	defer srv.Close()

	c := NewClient(models.StashBox{Endpoint: "https://theporndb.net/graphql"})
	c.tpdbAPIBase = srv.URL
	page, err := c.QueryCatalog(context.Background(), CatalogFilter{PerformerID: "p"}, 2, 40)
	if !assert.NoError(t, err) {
		return
	}
	assert.Equal(t, 60, page.Count)
	if assert.Len(t, page.Scenes, 20) {
		assert.Equal(t, "s40", page.Scenes[0].ID)
		assert.Equal(t, "s59", page.Scenes[19].ID)
	}
}
