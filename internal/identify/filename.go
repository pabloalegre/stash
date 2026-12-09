package identify

import (
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/stashapp/stash/pkg/models"
)

// FilenameInfo is what can be read from a scene's file name, such as
// "Studio - 2023-05-03 - Performer A, Performer B - Title (2160p).mp4" or
// "Studio.23.05.03.Performer.Title.XXX.1080p.mp4".
type FilenameInfo struct {
	Studio     string
	Date       string // YYYY-MM-DD
	Performers []string
	Title      string
	// Cleaned is the whole name without extension, quality tags and separators.
	Cleaned string
}

var (
	// a bracketed group: (2160p), [1080p], {XXX}
	bracketRE = regexp.MustCompile(`[\(\[\{]([^\)\]\}]*)[\)\]\}]`)
	// quality, codec and release tags that are not part of a title
	qualityRE = regexp.MustCompile(`(?i)\b(\d{3,4}p|4k|uhd|hd|sd|xxx|web-?dl|webrip|hevc|x26[45]|h\.?26[45]|av1|mp4|mkv|full version|1080|2160|720)\b`)
	// a trailing release group: "-GROUP"
	releaseGroupRE = regexp.MustCompile(`-[A-Za-z0-9]+$`)
	// 2023-05-03 or 2023.05.03 or 2023_05_03
	longDateRE = regexp.MustCompile(`\b((?:19|20)\d{2})[-._ ](0[1-9]|1[0-2])[-._ ](0[1-9]|[12]\d|3[01])\b`)
	// 23.05.03, as in scene release names
	shortDateRE = regexp.MustCompile(`\b(\d{2})\.(0[1-9]|1[0-2])\.(0[1-9]|[12]\d|3[01])\b`)
	// separators between performer names
	performerSplitRE = regexp.MustCompile(`\s*(?:,|&|\+|\band\b|\bet\b|\by\b)\s*`)
	spacesRE         = regexp.MustCompile(`\s+`)
	// "--", or a dash with a space on one side only
	doubleDashRE    = regexp.MustCompile(`\s*-{2,}\s*`)
	spaceBeforeDash = regexp.MustCompile(`(\S)\s+-(\S)`)
	spaceAfterDash  = regexp.MustCompile(`(\S)-\s+(\S)`)
)

// ParseFilename reads the studio, date, performers and title from a path.
func ParseFilename(path string) FilenameInfo {
	name := filepath.Base(filepath.ToSlash(path))
	name = strings.TrimSuffix(name, filepath.Ext(name))

	// drop bracketed groups that only hold quality tags; keep the others
	name = bracketRE.ReplaceAllStringFunc(name, func(m string) string {
		inner := bracketRE.FindStringSubmatch(m)[1]
		if strings.TrimSpace(qualityRE.ReplaceAllString(inner, "")) == "" {
			return " "
		}
		return " " + inner + " "
	})
	name = strings.ReplaceAll(name, "_", " ")

	var info FilenameInfo

	// scene release style: words joined by dots, no spaces
	if !strings.Contains(strings.TrimSpace(name), " ") && strings.Count(name, ".") >= 2 {
		name = releaseGroupRE.ReplaceAllString(name, "")
		if m := shortDateRE.FindStringSubmatchIndex(name); m != nil {
			info.Date = "20" + name[m[2]:m[3]] + "-" + name[m[4]:m[5]] + "-" + name[m[6]:m[7]]
			info.Studio = cleanWords(strings.ReplaceAll(name[:m[0]], ".", " "))
			info.Title = cleanWords(strings.ReplaceAll(name[m[1]:], ".", " "))
			info.Cleaned = cleanWords(info.Studio + " " + info.Title)
			return info
		}
		name = strings.ReplaceAll(name, ".", " ")
	}

	// words joined by hyphens, no spaces: "Performer-Name-Title-2026-11-02"
	if !strings.Contains(strings.TrimSpace(name), " ") && strings.Count(name, "-") >= 2 {
		date := longDateRE.FindString(name)
		name = longDateRE.ReplaceAllString(name, " ")
		name = strings.NewReplacer("-", " ", ".", " ").Replace(name) + " " + date
	}

	// "a--b" and "a -b" are used as separators too
	name = doubleDashRE.ReplaceAllString(name, " - ")
	name = spaceBeforeDash.ReplaceAllString(name, "$1 - $2")
	name = spaceAfterDash.ReplaceAllString(name, "$1 - $2")

	// "Studio - date - performers - title"
	parts := strings.Split(name, " - ")
	dateIdx := -1
	for i, p := range parts {
		if m := longDateRE.FindStringSubmatch(p); m != nil {
			info.Date = m[1] + "-" + m[2] + "-" + m[3]
			if strings.TrimSpace(longDateRE.ReplaceAllString(p, "")) == "" {
				dateIdx = i
			}
			break
		}
	}

	if dateIdx >= 0 {
		info.Studio = cleanWords(strings.Join(parts[:dateIdx], " "))
		rest := parts[dateIdx+1:]
		if len(rest) >= 2 {
			info.Performers = splitPerformers(rest[0])
			info.Title = cleanWords(strings.Join(rest[1:], " "))
		} else if len(rest) == 1 {
			info.Title = cleanWords(rest[0])
		}
	} else if len(parts) >= 2 {
		info.Studio = cleanWords(parts[0])
		info.Title = cleanWords(strings.Join(parts[1:], " "))
	} else {
		info.Title = cleanWords(longDateRE.ReplaceAllString(name, " "))
	}

	info.Cleaned = cleanWords(longDateRE.ReplaceAllString(strings.Join(parts, " "), " "))
	if len(info.Performers) == 0 {
		if n := trailingName(info.Title); n != "" {
			info.Performers = []string{n}
		}
	}
	return info
}

// nameWordRE is a capitalised word, as in a person's name.
var nameWordRE = regexp.MustCompile(`^\p{Lu}[\p{Ll}'’]+$`)

// trailingName returns the last run of two or three capitalised words in s,
// such as "Monica Mavi" in "Gran casting porno con la española Monica Mavi".
// Titles often end with the performer's name.
func trailingName(s string) string {
	ws := strings.Fields(s)
	end := len(ws)
	start := end
	for start > 0 && nameWordRE.MatchString(ws[start-1]) {
		start--
	}
	n := end - start
	if n < 2 || start == 0 {
		// not a name, or the whole title is capitalised
		return ""
	}
	if n > 3 {
		start = end - 3
	}
	return strings.Join(ws[start:end], " ")
}

func cleanWords(s string) string {
	s = qualityRE.ReplaceAllString(s, " ")
	s = strings.Trim(spacesRE.ReplaceAllString(s, " "), " -.,")
	return s
}

func splitPerformers(s string) []string {
	var ret []string
	for _, p := range performerSplitRE.Split(s, -1) {
		if p = cleanWords(p); p != "" {
			ret = append(ret, p)
		}
	}
	return ret
}

// Queries returns the text searches to try on stash-box, best first.
func (f FilenameInfo) Queries() []string {
	var ret []string
	add := func(words ...string) {
		q := cleanWords(strings.Join(words, " "))
		if len(q) >= 6 && !slices.Contains(ret, q) {
			ret = append(ret, q)
		}
	}

	if f.Studio != "" && f.Date != "" {
		add(append([]string{f.Studio, f.Date}, f.Performers...)...)
	}
	if f.Date == "" && len(f.Performers) > 0 {
		// titles are often translated on the stash-box; names are not
		add(f.Performers...)
	}
	if short := shortTitle(f.Title); short != "" {
		// a long name is often a title followed by a list of tags
		add(short)
	}
	if f.Title != "" {
		add(append(append([]string{f.Studio}, f.Performers...), f.Title)...)
		// the title alone, when it is long enough to be specific
		if len(strings.Fields(f.Title)) >= 3 {
			add(f.Title)
		}
	}
	if len(ret) == 0 {
		add(f.Cleaned)
	}

	// at most three searches per scene, to be gentle with the stash-box server
	if len(ret) > 3 {
		ret = ret[:3]
	}
	return ret
}

// noiseWords are prefixes uploaders add that are not part of a title.
var noiseWords = map[string]bool{
	"new": true, "onlyfans": true, "leaked": true, "leak": true, "premium": true,
	"exclusive": true, "full": true, "video": true, "xxx": true,
}

// shortTitle returns the first words of a long title, without leading
// noise words, or "" if the title is already short.
func shortTitle(title string) string {
	const maxWords = 8
	ws := strings.Fields(title)
	for len(ws) > 0 && noiseWords[strings.ToLower(ws[0])] {
		ws = ws[1:]
	}
	if len(ws) <= maxWords {
		return ""
	}
	return strings.Join(ws[:maxWords], " ")
}

// normalize lowercases s, strips accents and keeps only letters and digits.
func normalize(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	s, _, _ = transform.String(t, s)
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func words(s string) []string {
	var ret []string
	for _, w := range strings.Fields(s) {
		if n := normalize(w); len(n) > 1 {
			ret = append(ret, n)
		}
	}
	return ret
}

// wordOverlap is the share of the words of a that also appear in b.
func wordOverlap(a, b string) float64 {
	wa := words(a)
	if len(wa) == 0 {
		return 0
	}
	wb := words(b)
	n := 0
	for _, w := range wa {
		if slices.Contains(wb, w) {
			n++
		}
	}
	return float64(n) / float64(len(wa))
}

func studioMatches(name string, c *models.ScrapedScene) bool {
	if name == "" || c.Studio == nil {
		return false
	}
	a, b := normalize(name), normalize(c.Studio.Name)
	if a == "" || b == "" {
		return false
	}
	if strings.Contains(a, b) || strings.Contains(b, a) {
		return true
	}

	// an abbreviation: "hmf" for "Hot MILFs Fuck"
	initials := ""
	for _, w := range words(c.Studio.Name) {
		initials += w[:1]
	}
	if len(initials) >= 2 {
		for _, w := range words(name) {
			if w == initials {
				return true
			}
		}
	}
	return false
}

func performerMatches(names []string, c *models.ScrapedScene) int {
	n := 0
	for _, want := range names {
		w := normalize(want)
		for _, p := range c.Performers {
			if p == nil || p.Name == nil {
				continue
			}
			if normalize(*p.Name) == w {
				n++
				break
			}
		}
	}
	return n
}

// titleInName reports whether nearly every word of the candidate's title,
// at least four of them, appears in the file name.
func titleInName(name string, c *models.ScrapedScene) bool {
	if c.Title == nil || len(words(*c.Title)) < 4 {
		return false
	}
	return wordOverlap(*c.Title, name) >= 0.9
}

// performersInName counts the candidate's performers whose full name
// appears in the file name.
func performersInName(name string, c *models.ScrapedScene) int {
	n := normalize(name)
	if n == "" {
		return 0
	}
	ret := 0
	for _, p := range c.Performers {
		if p == nil || p.Name == nil {
			continue
		}
		// one-word names are too common to count
		if len(strings.Fields(*p.Name)) < 2 {
			continue
		}
		if pn := normalize(*p.Name); pn != "" && strings.Contains(n, pn) {
			ret++
		}
	}
	return ret
}

// durationDiff is the smallest difference in seconds between a local
// duration and the candidate's durations, or +Inf if either is unknown.
func durationDiff(local []float64, c *models.ScrapedScene) float64 {
	var cand []float64
	if c.Duration != nil && *c.Duration > 0 {
		cand = append(cand, float64(*c.Duration))
	}
	for _, fp := range c.Fingerprints {
		if fp != nil && fp.Duration > 0 {
			cand = append(cand, float64(fp.Duration))
		}
	}

	best := math.Inf(1)
	for _, l := range local {
		for _, d := range cand {
			best = min(best, math.Abs(l-d))
		}
	}
	return best
}

type filenameMatch struct {
	scene *models.ScrapedScene
	score int
}

// MatchFilenameCandidates keeps the text search results that agree with the
// file name and the local duration, best first. A candidate must match on
// date plus one more signal, or, without a date, on duration plus title or
// performers. Title text alone is never enough.
func MatchFilenameCandidates(info FilenameInfo, durations []float64, candidates []*models.ScrapedScene) []*models.ScrapedScene {
	var matches []filenameMatch

	for _, c := range candidates {
		if c == nil {
			continue
		}

		dateOK := info.Date != "" && c.Date != nil && *c.Date == info.Date
		studioOK := studioMatches(info.Studio, c)
		performers := max(performerMatches(info.Performers, c), performersInName(info.Cleaned, c))
		diff := durationDiff(durations, c)
		// 4K re-encodes and trimmed intros shift the length a little
		durationOK := diff <= max(15, 0.02*maxOf(durations))
		durationExact := diff <= 5
		titleOK := info.Title != "" && c.Title != nil &&
			max(wordOverlap(info.Title, *c.Title), wordOverlap(*c.Title, info.Title)) >= 0.6

		accepted := false
		switch {
		case dateOK:
			// date plus studio, a performer or the length
			accepted = studioOK || performers > 0 || durationOK
		case info.Date == "":
			// no date in the name: the length must agree closely, plus the
			// title or a performer named in the file name; a title found
			// whole in the file name allows a looser length
			accepted = (durationExact && (titleOK || performers > 0)) ||
				(durationOK && titleInName(info.Cleaned, c))
		}

		if info.Date != "" && c.Date != nil && *c.Date != info.Date {
			// a different date is a different scene
			accepted = false
		}

		if !accepted {
			continue
		}

		score := 0
		if dateOK {
			score += 4
		}
		if studioOK {
			score += 2
		}
		if durationExact {
			score += 2
		} else if durationOK {
			score++
		}
		if titleOK {
			score++
		}
		score += performers

		matches = append(matches, filenameMatch{scene: c, score: score})
	}

	slices.SortStableFunc(matches, func(a, b filenameMatch) int {
		return b.score - a.score
	})

	// keep only the best: if the top one clearly beats the next, drop the rest
	if len(matches) > 1 && matches[0].score >= matches[1].score+2 {
		matches = matches[:1]
	}

	ret := make([]*models.ScrapedScene, len(matches))
	for i, m := range matches {
		ret[i] = m.scene
	}
	return ret
}

func maxOf(v []float64) float64 {
	ret := 0.0
	for _, x := range v {
		ret = max(ret, x)
	}
	return ret
}
