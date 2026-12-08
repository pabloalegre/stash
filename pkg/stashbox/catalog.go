package stashbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/stashapp/stash/pkg/logger"
	"github.com/stashapp/stash/pkg/stashbox/graphql"
)

// CatalogScene is a light view of a stash-box scene, used to list the
// catalog of a performer or studio.
type CatalogScene struct {
	ID         string
	Title      string
	Date       string
	Code       string
	Duration   int
	Image      string
	URL        string
	Studio     string
	Performers []string
}

// CatalogPage is one page of a performer's or studio's catalog.
type CatalogPage struct {
	Count  int
	Scenes []CatalogScene
}

const catalogScenesDocument = `query CatalogScenes ($input: SceneQueryInput!) {
	queryScenes(input: $input) {
		count
		scenes {
			id
			title
			code
			date
			duration
			urls { url type }
			images { url width height }
			studio { name }
			performers { performer { name } }
		}
	}
}
`

type catalogScenesResponse struct {
	QueryScenes struct {
		Count  int `json:"count"`
		Scenes []struct {
			ID       string  `json:"id"`
			Title    *string `json:"title"`
			Code     *string `json:"code"`
			Date     *string `json:"date"`
			Duration *int    `json:"duration"`
			Urls     []struct {
				URL  string `json:"url"`
				Type string `json:"type"`
			} `json:"urls"`
			Images []struct {
				URL    string `json:"url"`
				Width  int    `json:"width"`
				Height int    `json:"height"`
			} `json:"images"`
			Studio *struct {
				Name string `json:"name"`
			} `json:"studio"`
			Performers []struct {
				Performer struct {
					Name string `json:"name"`
				} `json:"performer"`
			} `json:"performers"`
		} `json:"scenes"`
	} `json:"queryScenes"`
}

// CatalogFilter selects whose catalog to list.
type CatalogFilter struct {
	PerformerID string
	StudioID    string
}

// QueryCatalog lists the scenes of a performer or studio on the stash-box,
// newest first.
func (c Client) QueryCatalog(ctx context.Context, filter CatalogFilter, page, perPage int) (*CatalogPage, error) {
	if isThePornDB(c.box.Endpoint) {
		return c.queryCatalogTPDB(ctx, filter, page, perPage)
	}

	var field, id string
	switch {
	case filter.PerformerID != "":
		field, id = "performers", filter.PerformerID
	case filter.StudioID != "":
		field, id = "studios", filter.StudioID
	default:
		return nil, fmt.Errorf("a performer or studio is required")
	}

	input := map[string]any{
		"page":      page,
		"per_page":  perPage,
		"sort":      graphql.SceneSortEnumDate,
		"direction": graphql.SortDirectionEnumDesc,
		// stash-box (StashDB) takes an ID criterion
		field: graphql.MultiIDCriterionInput{
			Value:    []string{id},
			Modifier: graphql.CriterionModifierIncludes,
		},
	}

	var res catalogScenesResponse
	raw, err := c.postCatalog(ctx, input, &res)
	if err != nil && strings.Contains(err.Error(), "String cannot represent") {
		// ThePornDB takes the ID as a plain string
		input[field] = id
		res = catalogScenesResponse{}
		raw, err = c.postCatalog(ctx, input, &res)
	}
	if err != nil {
		return nil, err
	}

	if res.QueryScenes.Count > 0 && len(res.QueryScenes.Scenes) == 0 {
		// diagnose stash-boxes whose answer does not have the expected shape
		if len(raw) > 2000 {
			raw = raw[:2000]
		}
		logger.Warnf("stash-box catalog: %d scenes counted but none returned; answer: %s", res.QueryScenes.Count, raw)
	}

	ret := &CatalogPage{Count: res.QueryScenes.Count}
	for _, s := range res.QueryScenes.Scenes {
		cs := CatalogScene{ID: s.ID}
		if s.Title != nil {
			cs.Title = *s.Title
		}
		if s.Code != nil {
			cs.Code = *s.Code
		}
		if s.Date != nil {
			cs.Date = *s.Date
		}
		if s.Duration != nil {
			cs.Duration = *s.Duration
		}
		for _, u := range s.Urls {
			// prefer the studio's own page
			if cs.URL == "" || u.Type == "STUDIO" {
				cs.URL = u.URL
			}
		}
		// pick the widest landscape image
		best := -1
		for _, img := range s.Images {
			if img.Width >= img.Height && img.Width > best {
				best = img.Width
				cs.Image = img.URL
			}
		}
		if cs.Image == "" && len(s.Images) > 0 {
			cs.Image = s.Images[0].URL
		}
		if s.Studio != nil {
			cs.Studio = s.Studio.Name
		}
		for _, p := range s.Performers {
			cs.Performers = append(cs.Performers, p.Performer.Name)
		}
		ret.Scenes = append(ret.Scenes, cs)
	}

	return ret, nil
}

// postCatalog sends the catalog query with a plain HTTP request and decodes
// the answer with encoding/json, which handles the nested anonymous types
// of catalogScenesResponse. It returns the raw answer for diagnostics.
func (c Client) postCatalog(ctx context.Context, input map[string]any, res *catalogScenesResponse) ([]byte, error) {
	body, err := json.Marshal(map[string]any{
		"operationName": "CatalogScenes",
		"query":         catalogScenesDocument,
		"variables":     map[string]any{"input": input},
	})
	if err != nil {
		return nil, err
	}

	if err := sharedLimiter(c.box.Endpoint, c.maxRequestsPerMinute).Wait(ctx); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.box.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("ApiKey", c.box.APIKey)
	req.Header.Set("User-Agent", userAgent())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var envelope struct {
		Data   *catalogScenesResponse `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return raw, fmt.Errorf("HTTP %d: decoding answer: %w", resp.StatusCode, err)
	}
	if len(envelope.Errors) > 0 {
		var msgs []string
		for _, e := range envelope.Errors {
			msgs = append(msgs, e.Message)
		}
		return raw, fmt.Errorf("%s", strings.Join(msgs, "; "))
	}
	if resp.StatusCode != http.StatusOK {
		return raw, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if envelope.Data != nil {
		*res = *envelope.Data
	}
	return raw, nil
}
