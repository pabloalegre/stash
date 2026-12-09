package identify

import (
	"testing"

	"github.com/stashapp/stash/pkg/models"
	"github.com/stretchr/testify/assert"
)

func TestParseFilename(t *testing.T) {
	tests := []struct {
		path string
		want FilenameInfo
	}{
		{
			"/volume1/video/Jacquie et Michel TV - 2023-05-03 - Léa Pam, Oletsha - Very very hot threesome for Oletsha and the sulphurous Pam! (2160p).mp4",
			FilenameInfo{
				Studio:     "Jacquie et Michel TV",
				Date:       "2023-05-03",
				Performers: []string{"Léa Pam", "Oletsha"},
				Title:      "Very very hot threesome for Oletsha and the sulphurous Pam!",
			},
		},
		{
			"/v/Brazzers.23.05.03.Jane.Doe.A.Good.Title.XXX.1080p.MP4-GRP.mp4",
			FilenameInfo{
				Studio: "Brazzers",
				Date:   "2023-05-03",
				Title:  "Jane Doe A Good Title",
			},
		},
		{
			"/v/Adelina-Jameson-Full-Version-2026-11-02-1080p.1080p.mp4",
			FilenameInfo{
				Date:  "2026-11-02",
				Title: "Adelina Jameson",
			},
		},
		{
			"/v/Studio Name - Some Title [4K].mkv",
			FilenameInfo{
				Studio: "Studio Name",
				Title:  "Some Title",
			},
		},
		{
			"/v/8e7d3fa340b04d91ab9cb23000672cd0.mp4",
			FilenameInfo{
				Title: "8e7d3fa340b04d91ab9cb23000672cd0",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := ParseFilename(tt.path)
			got.Cleaned = ""
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestFilenameQueries(t *testing.T) {
	info := ParseFilename("/v/Jacquie et Michel TV - 2023-05-03 - Léa Pam, Oletsha - Very hot (2160p).mp4")
	assert.Equal(t, []string{
		"Jacquie et Michel TV 2023-05-03 Léa Pam Oletsha",
		"Jacquie et Michel TV Léa Pam Oletsha Very hot",
	}, info.Queries())

	// a hash-like name still gives one search
	assert.Len(t, ParseFilename("/v/8e7d3fa340b04d91ab9cb23000672cd0.mp4").Queries(), 1)
}

func fnScene(title, date, studio string, duration int, performers ...string) *models.ScrapedScene {
	s := &models.ScrapedScene{Title: &title, Duration: &duration}
	if date != "" {
		s.Date = &date
	}
	if studio != "" {
		s.Studio = &models.ScrapedStudio{Name: studio}
	}
	for _, p := range performers {
		p := p
		s.Performers = append(s.Performers, &models.ScrapedPerformer{Name: &p})
	}
	return s
}

func TestMatchFilenameCandidates(t *testing.T) {
	info := ParseFilename("/v/Jacquie et Michel TV - 2023-05-03 - Léa Pam, Oletsha - Very very hot threesome (2160p).mp4")
	local := []float64{2492} // 41:32

	right := fnScene("Very very hot threesome for Oletsha", "2023-05-03", "Jacquie et Michel TV", 2490, "Lea Pam", "Oletsha")
	otherDay := fnScene("Very very hot threesome for Oletsha", "2023-05-10", "Jacquie et Michel TV", 2490, "Oletsha")
	sameDayOtherStudio := fnScene("Something else", "2023-05-03", "Other Studio", 1200)

	got := MatchFilenameCandidates(info, local, []*models.ScrapedScene{otherDay, sameDayOtherStudio, right})
	assert.Equal(t, []*models.ScrapedScene{right}, got)

	// no date in the name: title alone with a wrong length is not enough
	noDate := ParseFilename("/v/Some Studio - A Long Enough Title.mp4")
	wrongLength := fnScene("A Long Enough Title", "2020-01-01", "Some Studio", 900)
	rightLength := fnScene("A Long Enough Title", "2020-01-01", "Some Studio", 1802)
	assert.Empty(t, MatchFilenameCandidates(noDate, []float64{1800}, []*models.ScrapedScene{wrongLength}))
	assert.Equal(t, []*models.ScrapedScene{rightLength}, MatchFilenameCandidates(noDate, []float64{1800}, []*models.ScrapedScene{wrongLength, rightLength}))
}

func TestFilenameReleaseStyle(t *testing.T) {
	info := ParseFilename("/volume1/video/PublicBang.21.09.24.Claudia.Bavel.mp4")
	assert.Equal(t, "PublicBang", info.Studio)
	assert.Equal(t, "2021-09-24", info.Date)
	assert.Equal(t, []string{"PublicBang 2021-09-24", "PublicBang Claudia Bavel"}, info.Queries())

	// ThePornDB names the studio "Public Bang" and the scene by its own title
	tpdb := fnScene("Fucking On The Road To Nowhere", "2021-09-24", "Public Bang", 1800, "Claudia Bavel")
	other := fnScene("Another Scene", "2021-09-17", "Public Bang", 1700, "Someone Else")
	got := MatchFilenameCandidates(info, []float64{1795}, []*models.ScrapedScene{other, tpdb})
	assert.Equal(t, []*models.ScrapedScene{tpdb}, got)
}

func TestFilenameDoubleDash(t *testing.T) {
	info := ParseFilename("/volume1/video/clasificar/hmf mona lisa--Were There’s Smoke There’s Fire.mp4")
	assert.Equal(t, "hmf mona lisa", info.Studio)
	assert.Equal(t, "Were There’s Smoke There’s Fire", info.Title)
	assert.Contains(t, info.Queries(), "Were There’s Smoke There’s Fire")

	right := fnScene("Were There's Smoke There's Fire", "2022-06-19", "Hot MILFs Fuck", 6046, "Mona Lisa", "Tyler Nixon")
	wrongLength := fnScene("Where There's Smoke, There's Fire", "2018-02-23", "Elegant Anal", 2729, "Amirah Adara")
	got := MatchFilenameCandidates(info, []float64{6046.97}, []*models.ScrapedScene{wrongLength, right})
	assert.Equal(t, []*models.ScrapedScene{right}, got)
	assert.True(t, studioMatches("hmf mona lisa", right), "hmf is the abbreviation of Hot MILFs Fuck")
}

func TestFilenameOneSidedDash(t *testing.T) {
	assert.Equal(t, "Some Title", ParseFilename("/v/Studio -Some Title.mp4").Title)
	assert.Equal(t, "Some Title", ParseFilename("/v/Studio- Some Title.mp4").Title)
	assert.Equal(t, "Studio", ParseFilename("/v/Studio- Some Title.mp4").Studio)
}

func TestFilenameTranslatedTitle(t *testing.T) {
	info := ParseFilename("/volume1/video/clasificar/Gran casting porno con la española Monica Mavi.mp4")
	assert.Equal(t, []string{"Monica Mavi"}, info.Performers)
	assert.Equal(t, "Monica Mavi", info.Queries()[0])

	right := fnScene("Great Porn Casting with Hot Spanish Babe Monica Mavi", "2023-05-04", "Mmm100 Studio", 2749, "Monica Mavi", "Terry Kemaco")
	sameGirl := fnScene("Monica Mavi Gets Her Teen Pussy Pounded", "2020-03-29", "ChickPass Amateurs", 2419, "Monica Mavi")
	noLength := fnScene("Dogging Around with Monica Mavi", "2018-08-22", "Very Voyeur", 0, "Monica Mavi")
	got := MatchFilenameCandidates(info, []float64{2753.82}, []*models.ScrapedScene{sameGirl, noLength, right})
	assert.Equal(t, []*models.ScrapedScene{right}, got)
}

func TestTrailingName(t *testing.T) {
	assert.Equal(t, "Monica Mavi", trailingName("Gran casting porno con la española Monica Mavi"))
	assert.Equal(t, "", trailingName("Very Hot Title"), "a fully capitalised title is not a name")
	assert.Equal(t, "", trailingName("something with Name"), "one word is not enough")
	assert.Equal(t, "Ana Maria Lopez", trailingName("video de Una Ana Maria Lopez"))
}

func TestFilenameTitleWithTags(t *testing.T) {
	info := ParseFilename("/volume1/video/NEW.OnlyFans.Petite.Milf.Gets.Wrecked.By.2.Fit.Bbc.Dp.Domination.Anal.BigDicks.BigTits.Blowjob.Brunette.swallow.cumshot.black.Hotwife.group.Threesome.orgy.gangbang.lingerie.artporn.milf.french.facial.interracia.mp4")
	assert.Equal(t, "Petite Milf Gets Wrecked By 2 Fit Bbc", info.Queries()[0])

	right := fnScene("Petite MILF Gets Wrecked By 2 Fit BBC - DP Domination", "2026-07-11", "Manyvids: Trixieloveqos", 2144, "Trixie Love Qos")
	got := MatchFilenameCandidates(info, []float64{2149.2}, []*models.ScrapedScene{right})
	assert.Equal(t, []*models.ScrapedScene{right}, got)

	// a short generic title is not enough with a loose length
	generic := fnScene("Petite Milf", "2026-07-11", "Other", 2140)
	assert.Empty(t, MatchFilenameCandidates(info, []float64{2149.2}, []*models.ScrapedScene{generic}))
}
