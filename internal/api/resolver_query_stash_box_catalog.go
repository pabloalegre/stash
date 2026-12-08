package api

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/stashapp/stash/internal/manager/config"
	"github.com/stashapp/stash/pkg/models"
	"github.com/stashapp/stash/pkg/stashbox"
)

const (
	defaultCatalogPerPage = 40
	maxCatalogPerPage     = 100
)

// StashBoxCatalog lists the scenes of a local performer or studio on a
// stash-box they are linked to, newest first, and marks the ones that are
// already in the library.
func (r *queryResolver) StashBoxCatalog(ctx context.Context, input StashBoxCatalogInput) (*StashBoxCatalogResult, error) {
	stashIDs, err := r.catalogStashIDs(ctx, input)
	if err != nil {
		return nil, err
	}

	// stash-boxes that are configured and the entity is linked to
	boxes := config.GetInstance().GetStashBoxes()
	remoteIDs := map[string]string{}
	var endpoints []string
	for _, sid := range stashIDs {
		for _, b := range boxes {
			if strings.EqualFold(b.Endpoint, sid.Endpoint) {
				if _, ok := remoteIDs[b.Endpoint]; !ok {
					remoteIDs[b.Endpoint] = sid.StashID
					endpoints = append(endpoints, b.Endpoint)
				}
			}
		}
	}

	if len(endpoints) == 0 {
		return nil, fmt.Errorf("%w: not linked to any configured stash-box; identify or scrape it first", ErrInput)
	}

	endpoint := endpoints[0]
	if input.StashBoxEndpoint != nil && *input.StashBoxEndpoint != "" {
		endpoint = ""
		for _, e := range endpoints {
			if strings.EqualFold(e, *input.StashBoxEndpoint) {
				endpoint = e
			}
		}
		if endpoint == "" {
			return nil, fmt.Errorf("%w: not linked to stash-box %s", ErrInput, *input.StashBoxEndpoint)
		}
	}

	box, err := resolveStashBox(nil, &endpoint)
	if err != nil {
		return nil, err
	}

	page := 1
	if input.Page != nil && *input.Page > 0 {
		page = *input.Page
	}
	perPage := defaultCatalogPerPage
	if input.PerPage != nil && *input.PerPage > 0 {
		perPage = min(*input.PerPage, maxCatalogPerPage)
	}

	filter := stashbox.CatalogFilter{}
	if input.PerformerID != nil {
		filter.PerformerID = remoteIDs[endpoint]
	} else {
		filter.StudioID = remoteIDs[endpoint]
	}

	client := r.newStashBoxClient(*box)
	catalog, err := client.QueryCatalog(ctx, filter, page, perPage)
	if err != nil {
		return nil, fmt.Errorf("querying %s: %w", endpoint, err)
	}

	local, err := r.localScenesByStashID(ctx, endpoint, catalog.Scenes)
	if err != nil {
		return nil, err
	}

	ret := &StashBoxCatalogResult{
		Endpoint:  endpoint,
		Endpoints: endpoints,
		Count:     catalog.Count,
		Scenes:    make([]*StashBoxCatalogScene, 0, len(catalog.Scenes)),
	}

	site := strings.TrimSuffix(strings.TrimSuffix(endpoint, "/"), "/graphql")
	for _, s := range catalog.Scenes {
		cs := &StashBoxCatalogScene{
			RemoteID:   s.ID,
			Title:      s.Title,
			Date:       s.Date,
			Code:       s.Code,
			Duration:   s.Duration,
			Image:      s.Image,
			URL:        s.URL,
			RemoteURL:  site + "/scenes/" + s.ID,
			Studio:     s.Studio,
			Performers: s.Performers,
		}
		if cs.Performers == nil {
			cs.Performers = []string{}
		}
		if id, ok := local[s.ID]; ok {
			idStr := strconv.Itoa(id)
			cs.LocalSceneID = &idStr
			ret.InLibrary++
		}
		ret.Scenes = append(ret.Scenes, cs)
	}

	return ret, nil
}

func (r *queryResolver) catalogStashIDs(ctx context.Context, input StashBoxCatalogInput) ([]models.StashID, error) {
	var ret []models.StashID

	switch {
	case input.PerformerID != nil:
		id, err := strconv.Atoi(*input.PerformerID)
		if err != nil {
			return nil, fmt.Errorf("%w: performer_id: %v", ErrInput, err)
		}
		if err := r.withReadTxn(ctx, func(ctx context.Context) error {
			p, err := r.repository.Performer.Find(ctx, id)
			if err != nil {
				return err
			}
			if p == nil {
				return fmt.Errorf("performer %d not found", id)
			}
			if err := p.LoadStashIDs(ctx, r.repository.Performer); err != nil {
				return err
			}
			ret = p.StashIDs.List()
			return nil
		}); err != nil {
			return nil, err
		}
	case input.StudioID != nil:
		id, err := strconv.Atoi(*input.StudioID)
		if err != nil {
			return nil, fmt.Errorf("%w: studio_id: %v", ErrInput, err)
		}
		if err := r.withReadTxn(ctx, func(ctx context.Context) error {
			s, err := r.repository.Studio.Find(ctx, id)
			if err != nil {
				return err
			}
			if s == nil {
				return fmt.Errorf("studio %d not found", id)
			}
			if err := s.LoadStashIDs(ctx, r.repository.Studio); err != nil {
				return err
			}
			ret = s.StashIDs.List()
			return nil
		}); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%w: performer_id or studio_id must be set", ErrInput)
	}

	return ret, nil
}

// localScenesByStashID maps the stash-box scene IDs that are in the library
// to the local scene ID.
func (r *queryResolver) localScenesByStashID(ctx context.Context, endpoint string, scenes []stashbox.CatalogScene) (map[string]int, error) {
	ret := map[string]int{}
	if len(scenes) == 0 {
		return ret, nil
	}

	ids := make([]*string, len(scenes))
	for i := range scenes {
		ids[i] = &scenes[i].ID
	}

	err := r.withReadTxn(ctx, func(ctx context.Context) error {
		perPage := -1
		result, err := r.repository.Scene.Query(ctx, models.SceneQueryOptions{
			QueryOptions: models.QueryOptions{
				FindFilter: &models.FindFilterType{PerPage: &perPage},
			},
			SceneFilter: &models.SceneFilterType{
				StashIDsEndpoint: &models.StashIDsCriterionInput{
					Endpoint: &endpoint,
					StashIDs: ids,
					Modifier: models.CriterionModifierEquals,
				},
			},
		})
		if err != nil {
			return err
		}
		found, err := result.Resolve(ctx)
		if err != nil {
			return err
		}

		for _, s := range found {
			if err := s.LoadStashIDs(ctx, r.repository.Scene); err != nil {
				return err
			}
			for _, sid := range s.StashIDs.List() {
				if strings.EqualFold(sid.Endpoint, endpoint) {
					ret[sid.StashID] = s.ID
				}
			}
		}
		return nil
	})

	return ret, err
}
