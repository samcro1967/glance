package glance

import (
	"context"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mmcdole/gofeed"
	gofeedext "github.com/mmcdole/gofeed/extensions"

	"gopkg.in/yaml.v3"
)

var (
	rssWidgetTemplate                 = mustParseTemplate("rss-list.html", "widget-base.html")
	rssWidgetDetailedListTemplate     = mustParseTemplate("rss-detailed-list.html", "widget-base.html")
	rssWidgetHorizontalCardsTemplate  = mustParseTemplate("rss-horizontal-cards.html", "widget-base.html")
	rssWidgetHorizontalCards2Template = mustParseTemplate("rss-horizontal-cards-2.html", "widget-base.html")
)

var feedParser = gofeed.NewParser()

type rssWidget struct {
	browserConfig    redditBrowserConfig `yaml:"-"`
	widgetBase       `yaml:",inline"`
	FeedRequests     []rssFeedRequest `yaml:"feeds"`
	Include          []string         `yaml:"include"`
	Exclude          []string         `yaml:"exclude"`
	Style            string           `yaml:"style"`
	ThumbnailHeight  float64          `yaml:"thumbnail-height"`
	CardHeight       float64          `yaml:"card-height"`
	Limit            int              `yaml:"limit"`
	CollapseAfter    int              `yaml:"collapse-after"`
	SingleLineTitles bool             `yaml:"single-line-titles"`
	PreserveOrder    bool             `yaml:"preserve-order"`
	Sort             string           `yaml:"sort"`
	RarityBase       float64          `yaml:"rarity-base"`
	RarityExponent   float64          `yaml:"rarity-exponent"`

	Items          rssFeedItemList `yaml:"-"`
	NoItemsMessage string          `yaml:"-"`

	cachedFeedsMutex sync.Mutex
	cachedFeeds      map[[32]byte]*cachedRSSFeed `yaml:"-"`
	feedTiers        map[string]int              `yaml:"-"`
}

func (widget *rssWidget) initialize() error {
	widget.withTitle("RSS Feed").withCacheDuration(2 * time.Hour)

	if widget.Limit <= 0 {
		widget.Limit = 25
	}

	if widget.CollapseAfter == 0 || widget.CollapseAfter < -1 {
		widget.CollapseAfter = 5
	}

	if widget.ThumbnailHeight < 0 {
		widget.ThumbnailHeight = 0
	}

	if widget.CardHeight < 0 {
		widget.CardHeight = 0
	}

	if err := validateRSSFilterRules(widget.Include, widget.Exclude); err != nil {
		return fmt.Errorf("RSS widget filters: %w", err)
	}
	for i := range widget.FeedRequests {
		if err := validateRSSFilterRules(widget.FeedRequests[i].Include, widget.FeedRequests[i].Exclude); err != nil {
			return fmt.Errorf("RSS feed %q filters: %w", widget.FeedRequests[i].URL, err)
		}
		if err := validateRSSBrowserFeed(widget.FeedRequests[i], widget.browserConfig); err != nil {
			return err
		}
		widget.FeedRequests[i].IsDetailed = widget.Style == "detailed-list"
		widget.FeedRequests[i].IncludeImages =
			widget.Style == "detailed-list" ||
				widget.Style == "horizontal-cards" ||
				widget.Style == "horizontal-cards-2"
	}

	if err := validateRSSSort(widget.Sort, widget.RarityBase, widget.RarityExponent); err != nil {
		return err
	}
	widget.feedTiers = make(map[string]int)
	for _, feed := range widget.FeedRequests {
		if feed.Tier == nil {
			continue
		}
		if existing, ok := widget.feedTiers[feed.URL]; ok && existing != *feed.Tier {
			return fmt.Errorf("conflicting RSS tiers for feed %q: %d and %d", feed.URL, existing, *feed.Tier)
		}
		widget.feedTiers[feed.URL] = *feed.Tier
	}

	widget.NoItemsMessage = "No items were returned from the feeds."
	widget.cachedFeeds = make(map[[32]byte]*cachedRSSFeed)

	return nil
}

func (widget *rssWidget) update(ctx context.Context) {
	items, err := widget.fetchItemsFromFeeds(ctx)

	if !widget.canContinueUpdateAfterHandlingErr(err) {
		return
	}

	for i := range items {
		items[i].ImageURL = widget.resolveResourceProxyImageURL(items[i].ImageURL)
	}

	if !widget.PreserveOrder {
		switch widget.Sort {
		case rssSortRarity:
			items.sortByRarity(time.Now(), widget.RarityBase, widget.RarityExponent)
		case rssSortTier:
			items.sortByTier(widget.feedTiers)
		default:
			items.sortByNewest()
		}
	}

	if len(items) > widget.Limit {
		items = items[:widget.Limit]
	}

	widget.Items = items
}

func (widget *rssWidget) Render() template.HTML {
	if widget.Style == "horizontal-cards" {
		return widget.renderTemplate(widget, rssWidgetHorizontalCardsTemplate)
	}

	if widget.Style == "horizontal-cards-2" {
		return widget.renderTemplate(widget, rssWidgetHorizontalCards2Template)
	}

	if widget.Style == "detailed-list" {
		return widget.renderTemplate(widget, rssWidgetDetailedListTemplate)
	}

	return widget.renderTemplate(widget, rssWidgetTemplate)
}

type cachedRSSFeed struct {
	etag         string
	lastModified string
	feed         *gofeed.Feed
	fetchedAt    time.Time
}

type rssFeedItem struct {
	ChannelName string
	ChannelURL  string
	feedURL     string
	Title       string
	Link        string
	ImageURL    string
	Categories  []string
	Description string
	PublishedAt time.Time
}

type rssFeedRequest struct {
	URL                 string               `yaml:"url"`
	configuredFields    yamlConfiguredFields `yaml:"-"`
	Title               string               `yaml:"title"`
	Include             []string             `yaml:"include"`
	Exclude             []string             `yaml:"exclude"`
	HideCategories      bool                 `yaml:"hide-categories"`
	HideDescription     bool                 `yaml:"hide-description"`
	Limit               int                  `yaml:"limit"`
	ItemLinkPrefix      string               `yaml:"item-link-prefix"`
	ThumbnailLinkPrefix string               `yaml:"thumbnail-link-prefix"`
	Headers             map[string]string    `yaml:"headers"`
	Tier                *int                 `yaml:"tier"`
	Timeout             durationField        `yaml:"timeout"`
	AllowInsecure       bool                 `yaml:"allow-insecure"`
	UsePlaywright       bool                 `yaml:"use-playwright"`
	BasicAuth           struct {
		Username string `yaml:"username"`
		Password string `yaml:"password"`
	} `yaml:"basic-auth"`
	IsDetailed    bool `yaml:"-"`
	IncludeImages bool `yaml:"-"`
}

func (request *rssFeedRequest) UnmarshalYAML(node *yaml.Node) error {
	type plain rssFeedRequest
	if err := node.Decode((*plain)(request)); err != nil {
		return err
	}

	request.configuredFields = yamlMappingFields(node)
	return nil
}

func validateRSSBrowserFeed(request rssFeedRequest, cfg redditBrowserConfig) error {
	if !request.UsePlaywright {
		return nil
	}

	parsed, err := url.Parse(request.URL)
	if err != nil || parsed == nil ||
		parsed.Scheme != "https" ||
		(parsed.Host != "www.reddit.com" && parsed.Host != "reddit.com") ||
		parsed.User != nil || parsed.Fragment != "" ||
		parsed.RawQuery != "" {
		return fmt.Errorf("RSS use-playwright requires a Reddit HTTPS Atom feed URL")
	}

	parts := strings.Split(parsed.EscapedPath(), "/")
	if len(parts) != 4 || parts[0] != "" ||
		parts[1] != "r" || parts[2] == "" || parts[3] != ".rss" {
		return fmt.Errorf("RSS use-playwright requires a /r/subreddit/.rss feed URL")
	}

	for _, name := range parts[2] {
		if !((name >= 65 && name <= 90) ||
			(name >= 97 && name <= 122) ||
			(name >= 48 && name <= 57) ||
			name == 95) {
			return fmt.Errorf("RSS use-playwright requires a valid subreddit name")
		}
	}

	if len(request.Headers) != 0 ||
		request.BasicAuth.Username != "" ||
		request.BasicAuth.Password != "" ||
		request.AllowInsecure {
		return fmt.Errorf("RSS use-playwright cannot be combined with headers, basic-auth, or allow-insecure")
	}

	endpoint := strings.TrimSpace(cfg.Endpoint)
	browserURL, err := url.Parse(endpoint)
	if err != nil || browserURL == nil ||
		(browserURL.Scheme != "http" && browserURL.Scheme != "https") ||
		browserURL.Host == "" ||
		browserURL.User != nil ||
		browserURL.RawQuery != "" ||
		browserURL.Fragment != "" {
		return fmt.Errorf("RSS use-playwright requires a valid playwright.endpoint HTTP URL")
	}

	if (cfg.Reddit.Username == "") != (cfg.Reddit.Password == "") {
		return fmt.Errorf("playwright.reddit.username and playwright.reddit.password must both be configured or both omitted")
	}

	return nil
}

type rssFeedItemList []rssFeedItem

func (f rssFeedItemList) sortByNewest() rssFeedItemList {
	sort.Slice(f, func(i, j int) bool {
		return f[i].PublishedAt.After(f[j].PublishedAt)
	})

	return f
}

func (widget *rssWidget) fetchItemsFromFeeds(ctx context.Context) (rssFeedItemList, error) {
	requests := widget.FeedRequests

	task := func(request rssFeedRequest) ([]rssFeedItem, error) {
		return widget.fetchItemsFromFeedTask(ctx, request)
	}

	job := newJob(task, requests).withWorkers(30).withContext(ctx)
	feeds, errs, err := workerPoolDo(job)
	if err != nil {
		return nil, fmt.Errorf("%w: fetching RSS feeds: %w", errNoContent, err)
	}

	failed := 0
	var firstFailure error
	entries := make(rssFeedItemList, 0, len(feeds)*10)
	firstFeedByLink := make(map[string]int)

	for i := range feeds {
		if errs[i] != nil {
			failed++

			if firstFailure == nil {
				firstFailure = errs[i]
			}

			continue
		}

		for _, item := range feeds[i] {
			// A shared URL is only a duplicate when an earlier feed
			// contributed it. Missing links do not identify articles.
			if item.Link != "" {
				if firstFeed, exists := firstFeedByLink[item.Link]; exists && firstFeed != i {
					continue
				}
				firstFeedByLink[item.Link] = i
			}
			entries = append(entries, item)
		}
	}

	if failed == len(requests) {
		return nil, contentFetchError(
			errNoContent,
			failed,
			len(requests),
			"RSS feeds",
			firstFailure,
		)
	}

	if failed > 0 {
		return entries, contentFetchError(
			errPartialContent,
			failed,
			len(requests),
			"RSS feeds",
			firstFailure,
		)
	}

	return entries, nil
}

func (widget *rssWidget) fetchItemsFromFeedTask(ctx context.Context, request rssFeedRequest) ([]rssFeedItem, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", request.URL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating RSS request: %w", err)
	}

	req.Header.Add("User-Agent", glanceUserAgentString)

	for key, value := range request.Headers {
		req.Header.Set(key, value)
	}

	if request.BasicAuth.Username != "" || request.BasicAuth.Password != "" {
		req.SetBasicAuth(request.BasicAuth.Username, request.BasicAuth.Password)
	}

	options := rssResourceRequestOptions{
		Timeout:       request.Timeout,
		AllowInsecure: request.AllowInsecure,
	}

	if request.UsePlaywright {
		if err := validateRSSBrowserFeed(request, widget.browserConfig); err != nil {
			return nil, err
		}
		options.BrowserEndpoint = widget.browserConfig.Endpoint
		options.BrowserIdentity = widget.browserConfig.Reddit.Username
	}

	// Identify the configured representation before adding cache validators.
	cacheKey := rssResourceRequestKey(req, options)

	widget.cachedFeedsMutex.Lock()
	cache, isCached := widget.cachedFeeds[cacheKey]
	widget.cachedFeedsMutex.Unlock()

	if isCached {
		if cache.etag != "" && req.Header.Get("If-None-Match") == "" {
			req.Header.Set("If-None-Match", cache.etag)
		}
		if cache.lastModified != "" && req.Header.Get("If-Modified-Since") == "" {
			req.Header.Set("If-Modified-Since", cache.lastModified)
		}
	}

	var resource rssResourceResponse
	if request.UsePlaywright {
		// Browser responses are session-bound. Do not share them through the
		// ordinary HTTP in-flight request registry.
		resource, err = fetchRSSBrowserResource(ctx, widget.browserConfig, request.URL, request.Timeout)
	} else {
		resource, err = fetchRSSResource(ctx, req, options)
	}
	if err != nil {
		return nil, err
	}

	var feed *gofeed.Feed
	var fetchedAt time.Time

	switch resource.StatusCode {
	case http.StatusNotModified:
		if !isCached {
			return nil, unexpectedHTTPStatusError(&http.Response{
				Status:     resource.Status,
				StatusCode: resource.StatusCode,
			})
		}
		feed = cache.feed
		fetchedAt = cache.fetchedAt

	case http.StatusOK:
		feed, err = feedParser.ParseString(string(resource.Body))
		if err != nil {
			return nil, fmt.Errorf("parsing RSS response: %w", err)
		}

		fetchedAt = time.Now()

		widget.updateCachedFeed(cacheKey, cache, &cachedRSSFeed{
			etag:         resource.Header.Get("ETag"),
			lastModified: resource.Header.Get("Last-Modified"),
			feed:         feed,
			fetchedAt:    fetchedAt,
		})

	default:
		return nil, unexpectedHTTPStatusError(&http.Response{
			Status:     resource.Status,
			StatusCode: resource.StatusCode,
		})
	}

	return transformRSSFeedItemsFiltered(request, feed, fetchedAt, widget.Include, widget.Exclude), nil
}

// updateCachedFeed applies a response only if the cache entry still matches
// the snapshot observed when the request started. Responses without validators
// invalidate the previous conditional representation.
func (widget *rssWidget) updateCachedFeed(key [32]byte, previous, next *cachedRSSFeed) {
	widget.cachedFeedsMutex.Lock()
	defer widget.cachedFeedsMutex.Unlock()

	if widget.cachedFeeds[key] != previous {
		return
	}

	if next.etag == "" && next.lastModified == "" {
		delete(widget.cachedFeeds, key)
		return
	}

	widget.cachedFeeds[key] = next
}

func transformRSSFeedItems(request rssFeedRequest, feed *gofeed.Feed, fetchedAt time.Time) []rssFeedItem {
	return transformRSSFeedItemsFiltered(request, feed, fetchedAt, nil, nil)
}

func transformRSSFeedItemsFiltered(request rssFeedRequest, feed *gofeed.Feed, fetchedAt time.Time, include, exclude []string) []rssFeedItem {
	items := make(rssFeedItemList, 0, len(feed.Items))

	channelURL := ""
	if strings.TrimSpace(feed.Link) == "" {
		parsed, err := url.Parse(request.URL)
		if err == nil && validRSSURL(parsed) {
			parsed.Path = ""
			parsed.RawPath = ""
			parsed.RawQuery = ""
			parsed.Fragment = ""
			channelURL = parsed.String()
		}
	} else {
		channelURL = resolveRSSURL(feed.Link, request.URL)
	}

	for i := range feed.Items {
		item := feed.Items[i]
		if !rssItemMatchesFilters(item, include, exclude) || !rssItemMatchesFilters(item, request.Include, request.Exclude) {
			continue
		}
		if request.Limit > 0 && len(items) >= request.Limit {
			break
		}

		rssItem := rssFeedItem{
			ChannelURL: channelURL,
			feedURL:    request.URL,
		}

		if request.ItemLinkPrefix != "" {
			rssItem.Link = resolveRSSURL(request.ItemLinkPrefix + item.Link)
		} else {
			rssItem.Link = resolveRSSURL(item.Link, feed.Link, request.URL)
		}

		if item.Title != "" {
			rssItem.Title = sanitizeFeedTitle(item.Title)
		} else {
			rssItem.Title = shortenFeedDescriptionLen(item.Description, 100)
		}

		if request.IsDetailed {
			if !request.HideDescription && item.Description != "" && item.Title != "" {
				rssItem.Description = shortenFeedDescriptionLen(item.Description, 200)
			}

			if !request.HideCategories {
				var categories = make([]string, 0, 6)

				for _, category := range item.Categories {
					if len(categories) == 6 {
						break
					}

					if len(category) == 0 || len(category) > 30 {
						continue
					}

					categories = append(categories, category)
				}

				rssItem.Categories = categories
			}
		}

		if request.Title != "" {
			rssItem.ChannelName = request.Title
		} else {
			rssItem.ChannelName = feed.Title
		}

		if request.IncludeImages {
			rssItem.ImageURL = feedItemImageURL(item, feed, request.URL, request.ThumbnailLinkPrefix)
		}

		if item.PublishedParsed != nil {
			rssItem.PublishedAt = *item.PublishedParsed
		} else {
			rssItem.PublishedAt = fetchedAt
		}

		items = append(items, rssItem)
	}

	return items
}

func findThumbnailInItemExtensions(item *gofeed.Item) string {
	media, ok := item.Extensions["media"]

	if !ok {
		return ""
	}

	return recursiveFindThumbnailInExtensions(media)
}

func sanitizeFeedTitle(title string) string {
	return sanitizeFeedDescription(title)
}

func feedItemImageURL(item *gofeed.Item, feed *gofeed.Feed, feedURL, thumbnailLinkPrefix string) string {
	candidates := make([]string, 0, 4)

	if item.Image != nil && item.Image.URL != "" {
		candidates = append(candidates, item.Image.URL)
	}

	if thumbnail := findThumbnailInItemExtensions(item); thumbnail != "" {
		candidates = append(candidates, thumbnail)
	}

	if contentImage := findImageInHTML(item.Content); contentImage != "" {
		candidates = append(candidates, contentImage)
	}

	if feed.Image != nil && feed.Image.URL != "" {
		candidates = append(candidates, feed.Image.URL)
	}

	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if thumbnailLinkPrefix != "" && strings.HasPrefix(candidate, "/") && !strings.HasPrefix(candidate, "//") {
			if resolved := resolveRSSURL(strings.TrimRight(thumbnailLinkPrefix, "/") + candidate); resolved != "" {
				return resolved
			}
			continue
		}

		if resolved := resolveRSSURL(candidate, feed.Link, feedURL); resolved != "" {
			return resolved
		}
	}

	return ""
}

func validRSSURL(parsed *url.URL) bool {
	if parsed == nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.Hostname() == "" {
		return false
	}

	return true
}

func resolveRSSURL(value string, bases ...string) string {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.String() == "" {
		return ""
	}

	if parsed.IsAbs() {
		if !validRSSURL(parsed) {
			return ""
		}

		return parsed.String()
	}

	for _, base := range bases {
		parsedBase, err := url.Parse(base)
		if err != nil || !parsedBase.IsAbs() || !validRSSURL(parsedBase) {
			continue
		}

		resolved := parsedBase.ResolveReference(parsed)
		resolved, err = url.Parse(resolved.String())
		if err != nil || !validRSSURL(resolved) {
			continue
		}

		return resolved.String()
	}

	return ""
}

var firstHTMLImagePattern = regexp.MustCompile(`(?i)<img[^>]+src=["']([^"']+)["']`)

func findImageInHTML(content string) string {
	match := firstHTMLImagePattern.FindStringSubmatch(content)
	if len(match) != 2 {
		return ""
	}

	return html.UnescapeString(match[1])
}

func recursiveFindThumbnailInExtensions(extensions map[string][]gofeedext.Extension) string {
	for _, exts := range extensions {
		for _, ext := range exts {
			if ext.Name == "thumbnail" || ext.Name == "image" {
				if url, ok := ext.Attrs["url"]; ok {
					return url
				}
			}

			if ext.Children != nil {
				if url := recursiveFindThumbnailInExtensions(ext.Children); url != "" {
					return url
				}
			}
		}
	}

	return ""
}

var htmlCommentPattern = regexp.MustCompile(`(?s)<!--.*?-->`)

var htmlTagsWithAttributesPattern = regexp.MustCompile(`<\/?[a-zA-Z0-9-]+ *(?:[a-zA-Z_:][a-zA-Z0-9_:.-]*=(?:"|').*?(?:"|') ?)* *\/?>`)

func sanitizeFeedDescription(description string) string {
	if description == "" {
		return ""
	}

	description = htmlCommentPattern.ReplaceAllString(description, "")
	description = strings.ReplaceAll(description, "\n", " ")
	description = htmlTagsWithAttributesPattern.ReplaceAllString(description, "")
	description = sequentialWhitespacePattern.ReplaceAllString(description, " ")
	description = strings.TrimSpace(description)
	description = html.UnescapeString(description)

	return description
}

func shortenFeedDescriptionLen(description string, maxLen int) string {
	description, _ = limitStringLength(description, 1000)
	description = sanitizeFeedDescription(description)
	description, limited := limitStringLength(description, maxLen)

	if limited {
		description += "…"
	}

	return description
}

func (widget *rssWidget) setDefaultLimit(value int) {
	widget.Limit = value
}

func (widget *rssWidget) setDefaultCollapseAfter(value int) {
	widget.CollapseAfter = value
}

func (widget *rssWidget) setDefaultHeaders(value map[string]string) {
	for i := range widget.FeedRequests {
		widget.FeedRequests[i].Headers = mergeStringMaps(value, widget.FeedRequests[i].Headers)
	}
}

func (widget *rssWidget) setDefaultTimeout(value durationField) {
	for i := range widget.FeedRequests {
		if !widget.FeedRequests[i].configuredFields["timeout"] {
			widget.FeedRequests[i].Timeout = value
		}
	}
}

func (widget *rssWidget) setDefaultAllowInsecure(value bool) {
	for i := range widget.FeedRequests {
		if !widget.FeedRequests[i].configuredFields["allow-insecure"] {
			widget.FeedRequests[i].AllowInsecure = value
		}
	}
}

func (widget *rssWidget) setDefaultBasicAuth(value basicAuthDefaults) {
	for i := range widget.FeedRequests {
		request := &widget.FeedRequests[i]
		if request.configuredFields["basic-auth"] {
			continue
		}

		request.BasicAuth.Username = value.Username
		request.BasicAuth.Password = value.Password
	}
}

func (widget *rssWidget) MicroItems(open bool) []statusBarCompactItem {
	return rssStatusBarCompactItems(widget, open)
}
