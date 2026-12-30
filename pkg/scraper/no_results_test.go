package scraper

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A 404 to a search by name means no results; other statuses are still errors.
func TestScrapeByNameNotFound(t *testing.T) {
	for _, tt := range []struct {
		status  int
		wantErr bool
	}{
		{http.StatusNotFound, false},
		{http.StatusForbidden, true},
		{http.StatusInternalServerError, true},
	} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tt.status)
		}))

		def := Definition{XPathScrapers: mappedScrapers{"s": mappedScraper{}}}
		s := &xpathNameScraper{
			xpathScraper: xpathScraper{definition: def, globalConfig: mockGlobalConfig{}, client: ts.Client()},
			definition:   ByNameDefinition{QueryURL: ts.URL + "/{}", Scraper: "s"},
		}
		got, err := s.scrapeByName(context.Background(), "x", ScrapeContentTypePerformer)
		ts.Close()

		assert.Equal(t, tt.wantErr, err != nil, "status %d: %v", tt.status, err)
		assert.Empty(t, got)
	}
}
