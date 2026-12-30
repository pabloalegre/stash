package identify

import (
	"context"
	"math"
	"math/bits"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stashapp/stash/pkg/models"
	"github.com/stashapp/stash/pkg/utils"
)

const (
	// maxPhashDistance is the largest hamming distance between two phashes
	// that is still considered a match. It matches the value used by the
	// scene tagger in the UI.
	maxPhashDistance = 8
	// maxDurationDiff is the largest difference, in seconds, between a local
	// file duration and a candidate fingerprint duration that is still
	// considered a match. It matches the value used by the scene tagger.
	maxDurationDiff = 5.0
)

// LocalMatchInfo holds the fingerprints and durations of the local files of
// a scene, used to rank the candidates returned by a source.
type LocalMatchInfo struct {
	Paths     []string
	Oshashes  []string
	Phashes   []int64
	Durations []float64
}

// MatchInfoGetter returns the LocalMatchInfo of a scene.
type MatchInfoGetter interface {
	GetSceneMatchInfo(ctx context.Context, sceneID int) (*LocalMatchInfo, error)
}

// candidateScore describes how well a candidate matches the local files.
type candidateScore struct {
	oshashMatches   int
	phashMatches    int
	phashRatio      float64
	minPhashDist    int
	durationMatches int
	durationRatio   float64
	minDurationDiff float64
	hasFingerprints bool
}

func phashDistance(a, b int64) int {
	return bits.OnesCount64(uint64(a) ^ uint64(b))
}

func scoreCandidate(local *LocalMatchInfo, c *models.ScrapedScene) candidateScore {
	s := candidateScore{
		minPhashDist:    math.MaxInt,
		minDurationDiff: math.MaxFloat64,
	}

	if c == nil || len(c.Fingerprints) == 0 {
		return s
	}
	s.hasFingerprints = true

	phashTotal := 0
	durationTotal := 0

	for _, fp := range c.Fingerprints {
		if fp == nil {
			continue
		}

		switch strings.ToUpper(fp.Algorithm) {
		case "OSHASH":
			if slices.Contains(local.Oshashes, strings.ToLower(fp.Hash)) {
				s.oshashMatches++
			}
		case "PHASH":
			phashTotal++
			h, err := utils.StringToPhash(fp.Hash)
			if err != nil {
				continue
			}
			best := math.MaxInt
			for _, lp := range local.Phashes {
				best = min(best, phashDistance(h, lp))
			}
			s.minPhashDist = min(s.minPhashDist, best)
			if best <= maxPhashDistance {
				s.phashMatches++
			}
		}

		if fp.Duration > 0 && len(local.Durations) > 0 {
			durationTotal++
			best := math.MaxFloat64
			for _, d := range local.Durations {
				best = min(best, math.Abs(float64(fp.Duration)-d))
			}
			s.minDurationDiff = min(s.minDurationDiff, best)
			if best <= maxDurationDiff {
				s.durationMatches++
			}
		}
	}

	if phashTotal > 0 {
		s.phashRatio = float64(s.phashMatches) / float64(phashTotal)
	}
	if durationTotal > 0 {
		s.durationRatio = float64(s.durationMatches) / float64(durationTotal)
	}

	return s
}

// compareScores returns a negative number if a is a better match than b,
// a positive number if b is better and zero if they cannot be told apart.
// Order of priority: exact oshash match > phash matches > phash ratio >
// duration matches > duration ratio > smallest phash distance > smallest
// duration difference.
func compareScores(a, b candidateScore) int {
	if a.hasFingerprints != b.hasFingerprints {
		if a.hasFingerprints {
			return -1
		}
		return 1
	}

	if (a.oshashMatches > 0) != (b.oshashMatches > 0) {
		if a.oshashMatches > 0 {
			return -1
		}
		return 1
	}

	if (a.phashMatches > 0) != (b.phashMatches > 0) {
		if a.phashMatches > 0 {
			return -1
		}
		return 1
	}

	if a.phashRatio != b.phashRatio {
		if a.phashRatio > b.phashRatio {
			return -1
		}
		return 1
	}

	if a.durationMatches != b.durationMatches {
		return b.durationMatches - a.durationMatches
	}

	if a.durationRatio != b.durationRatio {
		if a.durationRatio > b.durationRatio {
			return -1
		}
		return 1
	}

	if a.minPhashDist != b.minPhashDist {
		if a.minPhashDist < b.minPhashDist {
			return -1
		}
		return 1
	}

	if a.minDurationDiff != b.minDurationDiff {
		if a.minDurationDiff < b.minDurationDiff {
			return -1
		}
		return 1
	}

	return 0
}

// isClearlyBetter reports whether a is a confident pick over b: it must
// match the local files by fingerprint and beat b on a signal that is hard
// to get by chance.
func isClearlyBetter(a, b candidateScore) bool {
	// a must match on a fingerprint, not only on duration
	if a.oshashMatches == 0 && a.phashMatches == 0 {
		return false
	}

	// exact file match against a candidate that has none
	if a.oshashMatches > 0 && b.oshashMatches == 0 {
		return true
	}

	// phash match against a candidate without one
	if a.phashMatches > 0 && b.phashMatches == 0 {
		return true
	}

	// both match on phash: a must also match on duration while b does not
	if a.durationMatches > 0 && b.durationMatches == 0 {
		return true
	}

	// both match on phash and duration: a must be much closer
	if a.minPhashDist <= 2 && b.minPhashDist > maxPhashDistance/2 {
		return true
	}

	// The same video is often listed several times on a stash-box (studio
	// site, ManyVids, PornHub...), and users submit the same file to each
	// copy. Prefer the copy whose fingerprints agree with the file far more
	// consistently.
	if a.durationRatio-b.durationRatio >= minRatioLead || a.phashRatio-b.phashRatio >= minRatioLead {
		return true
	}

	return false
}

// minRatioLead is how much higher the share of matching fingerprints of the
// best candidate must be to pick it over another one that also matches.
const minRatioLead = 0.3

// rankCandidates sorts candidates from best to worst match against the
// local files, and reports whether the first one is a confident pick over
// the second. The input slice is not modified.
func rankCandidates(local *LocalMatchInfo, candidates []*models.ScrapedScene) ([]*models.ScrapedScene, bool) {
	if local == nil || len(candidates) == 0 {
		return candidates, len(candidates) == 1
	}

	type scored struct {
		scene *models.ScrapedScene
		score candidateScore
	}

	list := make([]scored, len(candidates))
	for i, c := range candidates {
		list[i] = scored{scene: c, score: scoreCandidate(local, c)}
	}

	slices.SortStableFunc(list, func(a, b scored) int {
		return compareScores(a.score, b.score)
	})

	ret := make([]*models.ScrapedScene, len(list))
	for i, s := range list {
		ret[i] = s.scene
	}

	if len(list) == 1 {
		return ret, true
	}

	if isClearlyBetter(list[0].score, list[1].score) {
		return ret, true
	}

	// The same video published on several sites (ManyVids, PornHub, OnlyFans)
	// is listed once per site, usually under different titles. When every
	// candidate still in contention matches the file, its name tells which
	// listing it came from.
	var tied []*models.ScrapedScene
	for _, s := range list {
		if s.score.phashMatches == 0 && s.score.oshashMatches == 0 {
			continue
		}
		if s.score.durationMatches == 0 {
			// not certain to be the same video
			return ret, false
		}
		tied = append(tied, s.scene)
	}
	if best := pickByTitle(local, tied); best != nil {
		i := slices.Index(ret, best)
		ret = slices.Insert(slices.Delete(ret, i, i+1), 0, best)
		return ret, true
	}

	return ret, false
}

// minTitleLength is the shortest title, in letters and digits, that is
// specific enough to be recognised in a file name.
const minTitleLength = 12

// pickByTitle returns the only candidate whose whole title appears in the
// name of a local file. If several do, the published duration decides. It
// returns nil if no single candidate stands out.
func pickByTitle(local *LocalMatchInfo, candidates []*models.ScrapedScene) *models.ScrapedScene {
	var named []*models.ScrapedScene
	for _, c := range candidates {
		if c.Title == nil {
			continue
		}
		title := normalize(*c.Title)
		if len(title) < minTitleLength {
			continue
		}
		if slices.ContainsFunc(local.Paths, func(path string) bool {
			return strings.Contains(normalize(filepath.Base(path)), title)
		}) {
			named = append(named, c)
		}
	}

	if len(named) > 1 {
		named = slices.DeleteFunc(named, func(c *models.ScrapedScene) bool {
			return c.Duration == nil || !slices.ContainsFunc(local.Durations, func(d float64) bool {
				return math.Abs(float64(*c.Duration)-d) <= maxDurationDiff
			})
		})
	}

	if len(named) == 1 {
		return named[0]
	}
	return nil
}
