package manager

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/stashapp/stash/internal/identify"
	"github.com/stashapp/stash/pkg/job"
	"github.com/stashapp/stash/pkg/logger"
	"github.com/stashapp/stash/pkg/match"
	"github.com/stashapp/stash/pkg/models"
	"github.com/stashapp/stash/pkg/scene"
	"github.com/stashapp/stash/pkg/scraper"
	"github.com/stashapp/stash/pkg/sliceutil/stringslice"
	"github.com/stashapp/stash/pkg/stashbox"
	"github.com/stashapp/stash/pkg/txn"
)

var ErrInput = errors.New("invalid request input")

type IdentifyJob struct {
	postHookExecutor identify.SceneUpdatePostHookExecutor
	input            identify.Options

	stashBoxes []*models.StashBox
	progress   *job.Progress

	statsMu sync.Mutex
	stats   map[identify.Outcome]int
}

// identifyBatchSize is the number of scenes looked up together in one
// stash-box request. It matches the batch size of the stash-box client.
const identifyBatchSize = 40

func CreateIdentifyJob(input identify.Options) *IdentifyJob {
	return &IdentifyJob{
		postHookExecutor: instance.PluginCache,
		input:            input,
		stashBoxes:       instance.Config.GetStashBoxes(),
	}
}

func (j *IdentifyJob) Execute(ctx context.Context, progress *job.Progress) error {
	j.progress = progress
	j.stats = make(map[identify.Outcome]int)

	// if no sources provided - just return
	if len(j.input.Sources) == 0 {
		return nil
	}

	sources, err := j.getSources()
	if err != nil {
		return err
	}

	defer j.logSummary()

	// if scene ids provided, use those
	// otherwise, batch query for all scenes - ordering by path
	// don't use a transaction to query scenes
	r := instance.Repository
	if err := r.WithDB(ctx, func(ctx context.Context) error {
		if len(j.input.SceneIDs) == 0 {
			return j.identifyAllScenes(ctx, sources)
		}

		sceneIDs, err := stringslice.StringSliceToIntSlice(j.input.SceneIDs)
		if err != nil {
			return fmt.Errorf("invalid scene IDs: %w", err)
		}

		progress.SetTotal(len(sceneIDs))
		var batch []*models.Scene
		for _, id := range sceneIDs {
			if job.IsCancelled(ctx) {
				break
			}

			// find the scene
			var err error
			scene, err := r.Scene.Find(ctx, id)
			if err != nil {
				return fmt.Errorf("finding scene id %d: %w", id, err)
			}

			if scene == nil {
				return fmt.Errorf("scene with id %d not found", id)
			}

			batch = append(batch, scene)
			if len(batch) == identifyBatchSize {
				j.identifyBatch(ctx, batch, sources)
				batch = nil
			}
		}

		j.identifyBatch(ctx, batch, sources)

		return nil
	}); err != nil {
		return fmt.Errorf("error encountered while identifying scenes: %w", err)
	}

	return nil
}

func (j *IdentifyJob) logSummary() {
	j.statsMu.Lock()
	defer j.statsMu.Unlock()

	total := 0
	for _, n := range j.stats {
		total += n
	}

	logger.Infof("Identify finished: %d scenes processed, %d already identified, %d identified, %d without match, %d skipped for multiple matches, %d with errors",
		total,
		j.stats[outcomeAlreadyIdentified],
		j.stats[identify.OutcomeIdentified],
		j.stats[identify.OutcomeNoMatch],
		j.stats[identify.OutcomeMultipleMatches],
		j.stats[identify.OutcomeError],
	)
}

// alreadyIdentified reports whether the scene is already linked to one of
// the stash-box sources of the job. Such scenes are skipped when identifying
// the whole library, so that running Identify again only looks at the scenes
// still missing. Scenes asked for by ID are always identified.
func (j *IdentifyJob) alreadyIdentified(ctx context.Context, s *models.Scene, sources []identify.ScraperSource) bool {
	var endpoints []string
	for _, src := range sources {
		if src.RemoteSite != "" {
			endpoints = append(endpoints, src.RemoteSite)
		}
	}
	if len(endpoints) == 0 {
		return false
	}

	r := instance.Repository
	if err := r.WithReadTxn(ctx, func(ctx context.Context) error {
		return s.LoadStashIDs(ctx, r.Scene)
	}); err != nil {
		logger.Warnf("Could not load stash IDs of %s: %v", s.Path, err)
		return false
	}

	for _, sid := range s.StashIDs.List() {
		if slices.Contains(endpoints, sid.Endpoint) {
			j.statsMu.Lock()
			j.stats[outcomeAlreadyIdentified]++
			j.statsMu.Unlock()
			return true
		}
	}
	return false
}

// outcomeAlreadyIdentified counts scenes skipped because they already have
// a stash ID from one of the sources.
const outcomeAlreadyIdentified identify.Outcome = 100

// identifyBatch identifies the scenes in order. Stash-box sources look the
// whole batch up in a single request the first time they are asked about
// one of its scenes.
func (j *IdentifyJob) identifyBatch(ctx context.Context, scenes []*models.Scene, sources []identify.ScraperSource) {
	if len(scenes) == 0 {
		return
	}

	ids := make([]int, len(scenes))
	for i, s := range scenes {
		ids[i] = s.ID
	}

	hasStashBox := false
	for _, src := range sources {
		if sb, ok := src.Scraper.(*stashboxSource); ok {
			sb.setBatch(ids)
			hasStashBox = true
		}
	}

	// stash-box matches mostly on phash: make sure every scene has one
	if hasStashBox {
		j.ensurePhashes(ctx, scenes)
	}

	for _, s := range scenes {
		if job.IsCancelled(ctx) {
			return
		}
		j.identifyScene(ctx, s, sources)
	}
}

// ensurePhashes generates the phash of the video files of scenes that have
// none, so that stash-box can match files that were re-encoded or trimmed.
func (j *IdentifyJob) ensurePhashes(ctx context.Context, scenes []*models.Scene) {
	r := instance.Repository

	var missing []*models.VideoFile
	if err := r.WithReadTxn(ctx, func(ctx context.Context) error {
		for _, s := range scenes {
			if err := s.LoadFiles(ctx, r.Scene); err != nil {
				return err
			}
			for _, f := range s.Files.List() {
				if f.Fingerprints.Get(models.FingerprintTypePhash) == nil && f.Duration > 0 {
					missing = append(missing, f)
				}
			}
		}
		return nil
	}); err != nil {
		logger.Warnf("Could not check scenes for missing phashes: %v", err)
		return
	}

	for _, f := range missing {
		if job.IsCancelled(ctx) {
			return
		}

		task := GeneratePhashTask{
			repository:          r,
			File:                f,
			fileNamingAlgorithm: instance.Config.GetVideoFileNamingAlgorithm(),
		}
		task.Start(ctx)
	}
}

func (j *IdentifyJob) identifyAllScenes(ctx context.Context, sources []identify.ScraperSource) error {
	r := instance.Repository

	// exclude organised
	organised := false
	sceneFilter := scene.FilterFromPaths(j.input.Paths)
	sceneFilter.Organized = &organised

	sort := "path"
	findFilter := &models.FindFilterType{
		Sort: &sort,
	}

	// get the count
	pp := 0
	findFilter.PerPage = &pp
	countResult, err := r.Scene.Query(ctx, models.SceneQueryOptions{
		QueryOptions: models.QueryOptions{
			FindFilter: findFilter,
			Count:      true,
		},
		SceneFilter: sceneFilter,
	})
	if err != nil {
		return fmt.Errorf("error getting scene count: %w", err)
	}

	j.progress.SetTotal(countResult.Count)

	var batch []*models.Scene
	if err := scene.BatchProcess(ctx, r.Scene, sceneFilter, findFilter, func(scene *models.Scene) error {
		if job.IsCancelled(ctx) {
			return nil
		}

		if j.alreadyIdentified(ctx, scene, sources) {
			j.progress.Increment()
			return nil
		}

		batch = append(batch, scene)
		if len(batch) == identifyBatchSize {
			j.identifyBatch(ctx, batch, sources)
			batch = nil
		}
		return nil
	}); err != nil {
		return err
	}

	j.identifyBatch(ctx, batch, sources)
	return nil
}

func (j *IdentifyJob) identifyScene(ctx context.Context, s *models.Scene, sources []identify.ScraperSource) {
	if job.IsCancelled(ctx) {
		return
	}

	var taskError error
	outcome := identify.OutcomeError
	j.progress.ExecuteTask("Identifying "+s.Path, func() {
		r := instance.Repository
		task := identify.SceneIdentifier{
			TxnManager:         r.TxnManager,
			SceneReaderUpdater: r.Scene,
			StudioReaderWriter: r.Studio,
			PerformerCreator:   r.Performer,
			TagFinderCreator:   r.Tag,

			DefaultOptions:              j.input.Options,
			Sources:                     sources,
			SceneUpdatePostHookExecutor: j.postHookExecutor,
			MatchInfoGetter:             sceneMatchInfoGetter{repository: r.Scene},
		}

		outcome, taskError = task.IdentifyWithOutcome(ctx, s)
	})

	if taskError != nil {
		logger.Errorf("Error encountered identifying %s: %v", s.Path, taskError)
	}

	j.statsMu.Lock()
	j.stats[outcome]++
	j.statsMu.Unlock()

	j.progress.Increment()
}

func (j *IdentifyJob) getSources() ([]identify.ScraperSource, error) {
	var ret []identify.ScraperSource
	for _, source := range j.input.Sources {
		// get scraper source
		stashBox, err := j.getStashBox(source.Source)
		if err != nil {
			return nil, err
		}

		var src identify.ScraperSource
		if stashBox != nil {
			matcher := match.SceneRelationships{
				PerformerFinder: instance.Repository.Performer,
				TagFinder:       instance.Repository.Tag,
				StudioFinder:    instance.Repository.Studio,
			}

			src = identify.ScraperSource{
				Name: "stash-box: " + stashBox.Endpoint,
				Scraper: &stashboxSource{
					Client:                 stashbox.NewClient(*stashBox, stashbox.ExcludeTagPatterns(instance.Config.GetScraperExcludeTagPatterns())),
					endpoint:               stashBox.Endpoint,
					txnManager:             instance.Repository.TxnManager,
					sceneFingerprintGetter: instance.SceneService,
					matcher:                matcher,
					matchInfo:              sceneMatchInfoGetter{repository: instance.Repository.Scene},
				},
				RemoteSite: stashBox.Endpoint,
			}
		} else {
			scraperID := *source.Source.ScraperID
			s := instance.ScraperCache.GetScraper(scraperID)
			if s == nil {
				return nil, fmt.Errorf("%w: scraper with id %q", models.ErrNotFound, scraperID)
			}
			src = identify.ScraperSource{
				Name: s.Name,
				Scraper: scraperSource{
					cache:     instance.ScraperCache,
					scraperID: scraperID,
				},
			}
		}

		src.Options = source.Options
		ret = append(ret, src)
	}

	return ret, nil
}

func (j *IdentifyJob) getStashBox(src *scraper.Source) (*models.StashBox, error) {
	if src.ScraperID != nil {
		return nil, nil
	}

	// must be stash-box
	if src.StashBoxIndex == nil && src.StashBoxEndpoint == nil {
		return nil, fmt.Errorf("%w: stash_box_index or stash_box_endpoint or scraper_id must be set", ErrInput)
	}

	return resolveStashBox(j.stashBoxes, *src)
}

func resolveStashBox(sb []*models.StashBox, source scraper.Source) (*models.StashBox, error) {
	if source.StashBoxIndex != nil {
		index := source.StashBoxIndex
		if *index < 0 || *index >= len(sb) {
			return nil, fmt.Errorf("%w: invalid stash_box_index: %d", models.ErrScraperSource, *index)
		}

		return sb[*index], nil
	}

	if source.StashBoxEndpoint != nil {
		var ret *models.StashBox
		endpoint := *source.StashBoxEndpoint
		for _, b := range sb {
			if strings.EqualFold(endpoint, b.Endpoint) {
				ret = b
			}
		}

		if ret == nil {
			return nil, fmt.Errorf(`%w: stash-box with endpoint "%s"`, models.ErrNotFound, endpoint)
		}

		return ret, nil
	}

	// neither stash-box inputs were provided, so assume it is a scraper

	return nil, nil
}

type stashboxSource struct {
	*stashbox.Client
	endpoint string

	txnManager             models.TxnManager
	sceneFingerprintGetter sceneFingerprintGetter
	matcher                match.SceneRelationships
	// matchInfo is used to search by file name when no fingerprint matches
	matchInfo identify.MatchInfoGetter

	mu sync.Mutex
	// batch holds the scene IDs of the batch being identified
	batch []int
	// cache holds the stash-box results of scenes already looked up in
	// the current batch
	cache map[int][]*models.ScrapedScene
}

type sceneFingerprintGetter interface {
	GetScenesFingerprints(ctx context.Context, ids []int) ([]models.Fingerprints, error)
}

// setBatch sets the scene IDs that will be identified next, so that they
// can be looked up in a single request.
func (s *stashboxSource) setBatch(ids []int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.batch = ids
	s.cache = nil
}

// lookup returns the stash-box results for the scene, querying the whole
// current batch at once on the first call.
func (s *stashboxSource) lookup(ctx context.Context, sceneID int) ([]*models.ScrapedScene, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cache != nil {
		if res, ok := s.cache[sceneID]; ok {
			return res, nil
		}
	}

	ids := []int{sceneID}
	if s.cache == nil && slices.Contains(s.batch, sceneID) {
		ids = s.batch
	}

	results, err := s.query(ctx, ids)
	if err != nil && len(ids) > 1 {
		// the batch failed: fall back to this scene alone
		logger.Warnf("stash-box batch lookup failed, retrying scene %d alone: %v", sceneID, err)
		ids = []int{sceneID}
		results, err = s.query(ctx, ids)
	}
	if err != nil {
		return nil, fmt.Errorf("error querying stash-box using scene ID %d: %w", sceneID, err)
	}

	if s.cache == nil {
		s.cache = make(map[int][]*models.ScrapedScene)
	}
	for i, id := range ids {
		if i < len(results) {
			s.cache[id] = results[i]
		}
	}

	return s.cache[sceneID], nil
}

func (s *stashboxSource) query(ctx context.Context, ids []int) ([][]*models.ScrapedScene, error) {
	var fps []models.Fingerprints
	if err := txn.WithReadTxn(ctx, s.txnManager, func(ctx context.Context) error {
		var err error
		fps, err = s.sceneFingerprintGetter.GetScenesFingerprints(ctx, ids)
		return err
	}); err != nil {
		return nil, fmt.Errorf("error getting scene fingerprints: %w", err)
	}

	return s.FindScenesByFingerprints(ctx, fps)
}

func (s *stashboxSource) ScrapeScenes(ctx context.Context, sceneID int) ([]*models.ScrapedScene, error) {
	results, err := s.lookup(ctx, sceneID)
	if err != nil {
		return nil, err
	}

	if len(results) == 0 {
		results, err = s.searchByFilename(ctx, sceneID)
		if err != nil {
			return nil, err
		}
	}

	if err := txn.WithReadTxn(ctx, s.txnManager, func(ctx context.Context) error {
		for _, ret := range results {
			if err := s.matcher.MatchRelationships(ctx, ret, s.endpoint); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("error matching scene relationships: %w", err)
	}

	if len(results) > 0 {
		return results, nil
	}

	return nil, nil
}

// searchByFilename searches stash-box by the studio, date, performers and
// title read from the file name, and keeps only the results that agree with
// the name and the file's duration.
func (s *stashboxSource) searchByFilename(ctx context.Context, sceneID int) ([]*models.ScrapedScene, error) {
	if s.matchInfo == nil {
		return nil, nil
	}

	var info *identify.LocalMatchInfo
	if err := txn.WithReadTxn(ctx, s.txnManager, func(ctx context.Context) error {
		var err error
		info, err = s.matchInfo.GetSceneMatchInfo(ctx, sceneID)
		return err
	}); err != nil {
		return nil, fmt.Errorf("error getting scene files: %w", err)
	}

	for _, path := range info.Paths {
		parsed := identify.ParseFilename(path)
		for _, q := range parsed.Queries() {
			candidates, err := s.QueryScene(ctx, q)
			if err != nil {
				return nil, fmt.Errorf("error searching stash-box for %q: %w", q, err)
			}

			matches := identify.MatchFilenameCandidates(parsed, info.Durations, candidates)
			if len(matches) > 0 {
				logger.Infof("No fingerprint match for %s; matched by file name (search %q) on %s", path, q, s.endpoint)
				return matches, nil
			}
		}
	}

	return nil, nil
}

func (s *stashboxSource) String() string {
	return fmt.Sprintf("stash-box %s", s.endpoint)
}

// sceneMatchInfoGetter returns the fingerprints and durations of a scene's
// files, used to rank stash-box candidates.
type sceneMatchInfoGetter struct {
	repository models.SceneReader
}

func (g sceneMatchInfoGetter) GetSceneMatchInfo(ctx context.Context, sceneID int) (*identify.LocalMatchInfo, error) {
	s, err := g.repository.Find(ctx, sceneID)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, fmt.Errorf("scene with id %d not found", sceneID)
	}

	if err := s.LoadFiles(ctx, g.repository); err != nil {
		return nil, err
	}

	ret := &identify.LocalMatchInfo{}
	for _, f := range s.Files.List() {
		ret.Paths = append(ret.Paths, f.Path)
		if v := f.Fingerprints.Get(models.FingerprintTypeOshash); v != nil {
			if h, ok := v.(string); ok {
				ret.Oshashes = append(ret.Oshashes, strings.ToLower(h))
			}
		}
		if v := f.Fingerprints.Get(models.FingerprintTypePhash); v != nil {
			if h, ok := v.(int64); ok {
				ret.Phashes = append(ret.Phashes, h)
			}
		}
		if f.Duration > 0 {
			ret.Durations = append(ret.Durations, f.Duration)
		}
	}

	return ret, nil
}

type scraperSource struct {
	cache     *scraper.Cache
	scraperID string
}

func (s scraperSource) ScrapeScenes(ctx context.Context, sceneID int) ([]*models.ScrapedScene, error) {
	content, err := s.cache.ScrapeID(ctx, s.scraperID, sceneID, scraper.ScrapeContentTypeScene)
	if err != nil {
		return nil, err
	}

	// don't try to convert nil return value
	if content == nil {
		return nil, nil
	}

	if scene, ok := content.(models.ScrapedScene); ok {
		return []*models.ScrapedScene{&scene}, nil
	}

	return nil, errors.New("could not convert content to scene")
}

func (s scraperSource) String() string {
	return fmt.Sprintf("scraper %s", s.scraperID)
}
