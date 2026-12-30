package identify

import (
	"context"
	"errors"
	"testing"

	"github.com/stashapp/stash/pkg/models"
	"github.com/stashapp/stash/pkg/models/mocks"
	"github.com/stashapp/stash/pkg/utils"
	"github.com/stretchr/testify/assert"
)

const (
	localPhash  int64 = 0x0f0f0f0f0f0f0f0f
	localOshash       = "abcdef0123456789"
)

func phashWithDistance(d int) string {
	// flip the d lowest bits
	return utils.PhashToString(localPhash ^ int64((uint64(1)<<d)-1))
}

func candidate(title string, fps ...*models.StashBoxFingerprint) *models.ScrapedScene {
	return &models.ScrapedScene{Title: &title, Fingerprints: fps}
}

func phashFP(dist int, duration int) *models.StashBoxFingerprint {
	return &models.StashBoxFingerprint{Algorithm: "PHASH", Hash: phashWithDistance(dist), Duration: duration}
}

func oshashFP(hash string, duration int) *models.StashBoxFingerprint {
	return &models.StashBoxFingerprint{Algorithm: "OSHASH", Hash: hash, Duration: duration}
}

func titles(scenes []*models.ScrapedScene) []string {
	var ret []string
	for _, s := range scenes {
		ret = append(ret, *s.Title)
	}
	return ret
}

func TestRankCandidates(t *testing.T) {
	local := &LocalMatchInfo{
		Oshashes:  []string{localOshash},
		Phashes:   []int64{localPhash},
		Durations: []float64{1200},
	}

	tests := []struct {
		name          string
		candidates    []*models.ScrapedScene
		wantOrder     []string
		wantConfident bool
	}{
		{
			"oshash match beats phash match",
			[]*models.ScrapedScene{
				candidate("phash", phashFP(0, 1200)),
				candidate("oshash", oshashFP(localOshash, 1200)),
			},
			[]string{"oshash", "phash"},
			true,
		},
		{
			"phash match beats duration only",
			[]*models.ScrapedScene{
				candidate("duration", phashFP(30, 1200)),
				candidate("phash", phashFP(3, 1500)),
			},
			[]string{"phash", "duration"},
			true,
		},
		{
			"both phash, duration decides",
			[]*models.ScrapedScene{
				candidate("wrong length", phashFP(4, 1500)),
				candidate("right length", phashFP(5, 1202)),
			},
			[]string{"right length", "wrong length"},
			true,
		},
		{
			"much closer phash is confident",
			[]*models.ScrapedScene{
				candidate("far", phashFP(7, 1200)),
				candidate("near", phashFP(1, 1200)),
			},
			[]string{"near", "far"},
			true,
		},
		{
			"similar candidates are not confident",
			[]*models.ScrapedScene{
				candidate("a", phashFP(3, 1200)),
				candidate("b", phashFP(2, 1201)),
			},
			[]string{"b", "a"},
			false,
		},
		{
			"duplicate listing with far more consistent fingerprints wins",
			[]*models.ScrapedScene{
				candidate("copy", oshashFP(localOshash, 1200), phashFP(0, 1200), phashFP(30, 900), phashFP(30, 900), phashFP(30, 900)),
				candidate("main", oshashFP(localOshash, 1200), phashFP(0, 1200), phashFP(1, 1201), phashFP(2, 1199)),
			},
			[]string{"main", "copy"},
			true,
		},
		{
			"no fingerprint match is not confident",
			[]*models.ScrapedScene{
				candidate("a", phashFP(20, 1200)),
				candidate("b", phashFP(25, 900)),
			},
			[]string{"a", "b"},
			false,
		},
		{
			"candidates without fingerprints go last",
			[]*models.ScrapedScene{
				candidate("none"),
				candidate("phash", phashFP(2, 1200)),
			},
			[]string{"phash", "none"},
			true,
		},
		{
			"single candidate is confident",
			[]*models.ScrapedScene{
				candidate("only", phashFP(20, 900)),
			},
			[]string{"only"},
			true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, confident := rankCandidates(local, tt.candidates)
			assert.Equal(t, tt.wantOrder, titles(got))
			assert.Equal(t, tt.wantConfident, confident)
		})
	}
}

func TestRankCandidatesWithoutLocalInfo(t *testing.T) {
	candidates := []*models.ScrapedScene{
		candidate("a", phashFP(0, 1200)),
		candidate("b", phashFP(0, 1200)),
	}

	got, confident := rankCandidates(nil, candidates)
	assert.Equal(t, []string{"a", "b"}, titles(got))
	assert.False(t, confident)
}

type mockMatchInfoGetter struct {
	info *LocalMatchInfo
}

func (g mockMatchInfoGetter) GetSceneMatchInfo(ctx context.Context, sceneID int) (*LocalMatchInfo, error) {
	return g.info, nil
}

func TestSceneIdentifier_scrapeScene_ranking(t *testing.T) {
	const sceneID = 1
	boolTrue := true
	boolFalse := false

	local := &LocalMatchInfo{
		Phashes:   []int64{localPhash},
		Durations: []float64{1200},
	}

	clear := []*models.ScrapedScene{
		candidate("far", phashFP(20, 900)),
		candidate("best", phashFP(1, 1200)),
	}
	ambiguous := []*models.ScrapedScene{
		candidate("a", phashFP(3, 1200)),
		candidate("b", phashFP(2, 1201)),
	}

	tests := []struct {
		name      string
		results   []*models.ScrapedScene
		skip      *bool
		getter    MatchInfoGetter
		wantTitle string
		wantMulti bool
	}{
		{"skip on: clear best is used", clear, &boolTrue, mockMatchInfoGetter{local}, "best", false},
		{"skip on: ambiguous is skipped", ambiguous, &boolTrue, mockMatchInfoGetter{local}, "", true},
		{"skip on: no local info is skipped", clear, &boolTrue, nil, "", true},
		{"skip off: best ranked is used", ambiguous, &boolFalse, mockMatchInfoGetter{local}, "b", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := mocks.NewDatabase()
			identifier := SceneIdentifier{
				TxnManager:      db,
				DefaultOptions:  &MetadataOptions{SkipMultipleMatches: tt.skip},
				MatchInfoGetter: tt.getter,
				Sources: []ScraperSource{{
					Name: "test",
					Scraper: mockSceneScraper{
						results: map[int][]*models.ScrapedScene{sceneID: tt.results},
					},
				}},
			}

			res, err := identifier.scrapeScene(testCtx, &models.Scene{ID: sceneID, Path: "a.mp4"})

			var multi *MultipleMatchesFoundError
			assert.Equal(t, tt.wantMulti, errors.As(err, &multi))
			if tt.wantTitle == "" {
				assert.Nil(t, res)
				return
			}
			if assert.NotNil(t, res) {
				assert.Equal(t, tt.wantTitle, *res.result.Title)
			}
		})
	}
}

// The same video listed on several sites is picked by the file's name.
func TestRankCandidatesByTitle(t *testing.T) {
	withDuration := func(s *models.ScrapedScene, d int) *models.ScrapedScene {
		s.Duration = &d
		return s
	}
	local := &LocalMatchInfo{
		Paths:     []string{"/video/Sweetie Fox 2/107 - Sexy Fox POW Blowjob&Deepthroat.mp4"},
		Phashes:   []int64{localPhash},
		Durations: []float64{230},
	}

	ranked, confident := rankCandidates(local, []*models.ScrapedScene{
		candidate("Solo School Girl", phashFP(0, 230)),
		candidate("Sexy Fox Pow Blowjob&Deepthroat", phashFP(0, 230)),
	})
	assert.True(t, confident)
	assert.Equal(t, []string{"Sexy Fox Pow Blowjob&Deepthroat", "Solo School Girl"}, titles(ranked))

	// same title on both sites: the published length decides
	ranked, confident = rankCandidates(local, []*models.ScrapedScene{
		withDuration(candidate("Sexy Fox Pow Blowjob & Deepthroat", phashFP(0, 230)), 210),
		withDuration(candidate("Sexy Fox Pow Blowjob&Deepthroat", phashFP(0, 230)), 229),
	})
	assert.True(t, confident)
	assert.Equal(t, "Sexy Fox Pow Blowjob&Deepthroat", *ranked[0].Title)

	// no title in the name, or a phash match of another length: not sure
	_, confident = rankCandidates(local, []*models.ScrapedScene{
		candidate("Solo School Girl", phashFP(0, 230)),
		candidate("Another Long Title", phashFP(0, 230)),
	})
	assert.False(t, confident)
	_, confident = rankCandidates(local, []*models.ScrapedScene{
		candidate("Sexy Fox Pow Blowjob&Deepthroat", phashFP(0, 500)),
		candidate("Solo School Girl", phashFP(0, 500)),
	})
	assert.False(t, confident)
}
