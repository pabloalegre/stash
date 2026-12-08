package stashbox

import (
	"context"
	"encoding/json"
	"fmt"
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
	err := c.client.Client.Post(ctx, "CatalogScenes", catalogScenesDocument, &res, map[string]any{"input": input})
	if err != nil && strings.Contains(err.Error(), "String cannot represent") {
		// ThePornDB takes the ID as a plain string
		input[field] = id
		res = catalogScenesResponse{}
		err = c.client.Client.Post(ctx, "CatalogScenes", catalogScenesDocument, &res, map[string]any{"input": input})
	}
	if err != nil {
		return nil, err
	}

	if res.QueryScenes.Count > 0 && len(res.QueryScenes.Scenes) == 0 {
		// diagnose stash-boxes whose answer does not have the expected shape
		raw := map[string]any{}
		_ = c.client.Client.Post(ctx, "CatalogScenes", catalogScenesDocument, &raw, map[string]any{"input": input})
		b, _ := json.Marshal(raw)
		if len(b) > 2000 {
			b = b[:2000]
		}
		logger.Warnf("stash-box catalog: %d scenes counted but none returned; answer: %s", res.QueryScenes.Count, b)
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
