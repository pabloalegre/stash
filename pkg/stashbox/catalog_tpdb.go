package stashbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ThePornDB's stash-box endpoint does not implement queryScenes: it answers
// with a count and no scenes. Its REST API lists a performer's or site's
// scenes, newest first, with the same IDs and API key.
const tpdbAPIBase = "https://api.theporndb.net"

func isThePornDB(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "theporndb.net" || strings.HasSuffix(host, ".theporndb.net")
}

type tpdbScenesResponse struct {
	Data []struct {
		ID       string  `json:"id"`
		Title    *string `json:"title"`
		Date     *string `json:"date"`
		Duration *int    `json:"duration"`
		URL      *string `json:"url"`
		Image    *string `json:"image"`
		Site     *struct {
			Name string `json:"name"`
		} `json:"site"`
		Performers []struct {
			Name string `json:"name"`
		} `json:"performers"`
	} `json:"data"`
	Meta struct {
		Total int `json:"total"`
	} `json:"meta"`
}

// tpdbMaxPerPage is the largest page ThePornDB's REST API accepts.
const tpdbMaxPerPage = 25

// queryCatalogTPDB returns the requested page, fetching as many of
// ThePornDB's smaller pages as it covers.
func (c Client) queryCatalogTPDB(ctx context.Context, filter CatalogFilter, page, perPage int) (*CatalogPage, error) {
	if perPage <= tpdbMaxPerPage {
		return c.queryCatalogTPDBPage(ctx, filter, page, perPage)
	}

	start := (page - 1) * perPage
	end := start + perPage
	ret := &CatalogPage{}
	for p := start/tpdbMaxPerPage + 1; (p-1)*tpdbMaxPerPage < end; p++ {
		part, err := c.queryCatalogTPDBPage(ctx, filter, p, tpdbMaxPerPage)
		if err != nil {
			return nil, err
		}
		ret.Count = part.Count
		for i, s := range part.Scenes {
			idx := (p-1)*tpdbMaxPerPage + i
			if idx >= start && idx < end {
				ret.Scenes = append(ret.Scenes, s)
			}
		}
		if len(part.Scenes) < tpdbMaxPerPage {
			break
		}
	}
	return ret, nil
}

func (c Client) queryCatalogTPDBPage(ctx context.Context, filter CatalogFilter, page, perPage int) (*CatalogPage, error) {
	var path string
	switch {
	case filter.PerformerID != "":
		path = "/performers/" + url.PathEscape(filter.PerformerID) + "/scenes"
	case filter.StudioID != "":
		path = "/sites/" + url.PathEscape(filter.StudioID) + "/scenes"
	default:
		return nil, fmt.Errorf("a performer or studio is required")
	}

	q := url.Values{}
	q.Set("page", strconv.Itoa(page))
	q.Set("per_page", strconv.Itoa(perPage))

	if err := sharedLimiter(c.box.Endpoint, c.maxRequestsPerMinute).Wait(ctx); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.tpdbBase()+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.box.APIKey)
	req.Header.Set("User-Agent", userAgent())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ThePornDB API: HTTP %d", resp.StatusCode)
	}

	var res tpdbScenesResponse
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("ThePornDB API: decoding answer: %w", err)
	}

	ret := &CatalogPage{Count: res.Meta.Total}
	for _, s := range res.Data {
		cs := CatalogScene{ID: s.ID}
		if s.Title != nil {
			cs.Title = *s.Title
		}
		if s.Date != nil {
			cs.Date = *s.Date
		}
		if s.Duration != nil {
			cs.Duration = *s.Duration
		}
		if s.URL != nil {
			cs.URL = *s.URL
		}
		if s.Image != nil {
			cs.Image = *s.Image
		}
		if s.Site != nil {
			cs.Studio = s.Site.Name
		}
		for _, p := range s.Performers {
			cs.Performers = append(cs.Performers, p.Name)
		}
		ret.Scenes = append(ret.Scenes, cs)
	}

	return ret, nil
}

// tpdbBase is the REST API base; tests point it at a fake server.
func (c Client) tpdbBase() string {
	if c.tpdbAPIBase != "" {
		return c.tpdbAPIBase
	}
	return tpdbAPIBase
}
