package glance

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	utls "github.com/refraction-networking/utls"
	"golang.org/x/net/http2"
)

var (
	redditWidgetHorizontalCardsTemplate = mustParseTemplate("reddit-horizontal-cards.html", "widget-base.html")
	redditWidgetVerticalCardsTemplate   = mustParseTemplate("reddit-vertical-cards.html", "widget-base.html")
)

type redditWidget struct {
	widgetBase          `yaml:",inline"`
	Timeout             durationField       `yaml:"timeout"`
	Posts               forumPostList       `yaml:"-"`
	Subreddit           string              `yaml:"subreddit" editor-required:"true"`
	Proxy               proxyOptionsField   `yaml:"proxy" editor-semantic:"existing-reddit-proxy"`
	Style               string              `yaml:"style"`
	ShowThumbnails      bool                `yaml:"show-thumbnails"`
	ShowFlairs          bool                `yaml:"show-flairs"`
	SortBy              string              `yaml:"sort-by"`
	TopPeriod           string              `yaml:"top-period"`
	Search              string              `yaml:"search"`
	ExtraSortBy         string              `yaml:"extra-sort-by"`
	CommentsURLTemplate string              `yaml:"comments-url-template" editor-semantic:"reddit-comments-template"`
	Limit               int                 `yaml:"limit"`
	CollapseAfter       int                 `yaml:"collapse-after"`
	RequestURLTemplate  string              `yaml:"request-url-template"`
	UsePlaywright       bool                `yaml:"use-playwright"`
	browserConfig       redditBrowserConfig `yaml:"-"`

	AppAuth struct {
		Name   string `yaml:"name"`
		ID     string `yaml:"id"`
		Secret string `yaml:"secret"`

		enabled        bool
		accessToken    string
		tokenExpiresAt time.Time
	} `yaml:"app-auth"`
}

func (widget *redditWidget) initialize() error {
	if widget.Subreddit == "" {
		return errors.New("subreddit is required")
	}

	if widget.Limit <= 0 {
		widget.Limit = 15
	}

	if widget.CollapseAfter == 0 || widget.CollapseAfter < -1 {
		widget.CollapseAfter = 5
	}

	s := widget.SortBy
	if s != "hot" && s != "new" && s != "top" && s != "rising" {
		widget.SortBy = "hot"
	}

	p := widget.TopPeriod
	if p != "hour" && p != "day" && p != "week" && p != "month" && p != "year" && p != "all" {
		widget.TopPeriod = "day"
	}

	if widget.RequestURLTemplate != "" {
		if !strings.Contains(widget.RequestURLTemplate, "{REQUEST-URL}") {
			return errors.New("no `{REQUEST-URL}` placeholder specified")
		}
	}

	a := &widget.AppAuth
	if a.Name != "" || a.ID != "" || a.Secret != "" {
		if a.Name == "" || a.ID == "" || a.Secret == "" {
			return errors.New("application name, client ID and client secret are required")
		}
		a.enabled = true
	}

	if widget.UsePlaywright {
		if err := validateRedditBrowserConfig(widget); err != nil {
			return err
		}
	}

	if !a.enabled && !widget.UsePlaywright && widget.Search != "" {
		return errors.New("due to changes in Reddit API, the search property works only when app-auth is configured")
	}

	widget.
		withTitle("r/" + widget.Subreddit).
		withTitleURL("https://www.reddit.com/r/" + widget.Subreddit + "/").
		withCacheDuration(30 * time.Minute)

	return nil
}

func (widget *redditWidget) update(ctx context.Context) {
	posts, err := widget.fetchSubredditPosts(ctx)
	if !widget.canContinueUpdateAfterHandlingErr(err) {
		return
	}

	for i := range posts {
		posts[i].ThumbnailUrl = widget.resolveResourceProxyImageURL(posts[i].ThumbnailUrl)
	}

	if len(posts) > widget.Limit {
		posts = posts[:widget.Limit]
	}

	if widget.ExtraSortBy == "engagement" {
		posts.calculateEngagement()
		posts.sortByEngagement()
	}

	widget.Posts = posts
}

func (widget *redditWidget) Render() template.HTML {
	if widget.Style == "horizontal-cards" {
		return widget.renderTemplate(widget, redditWidgetHorizontalCardsTemplate)
	}

	if widget.Style == "vertical-cards" {
		return widget.renderTemplate(widget, redditWidgetVerticalCardsTemplate)
	}

	return widget.renderTemplate(widget, forumPostsTemplate)
}

type subredditResponseJson struct {
	Data struct {
		Children []struct {
			Data struct {
				Id            string  `json:"id"`
				Title         string  `json:"title"`
				Upvotes       int     `json:"ups"`
				Url           string  `json:"url"`
				Time          float64 `json:"created"`
				CommentsCount int     `json:"num_comments"`
				Domain        string  `json:"domain"`
				Permalink     string  `json:"permalink"`
				Stickied      bool    `json:"stickied"`
				Pinned        bool    `json:"pinned"`
				IsSelf        bool    `json:"is_self"`
				Thumbnail     string  `json:"thumbnail"`
				Flair         string  `json:"link_flair_text"`
				ParentList    []struct {
					Id        string `json:"id"`
					Subreddit string `json:"subreddit"`
					Permalink string `json:"permalink"`
				} `json:"crosspost_parent_list"`
			} `json:"data"`
		} `json:"children"`
	} `json:"data"`
}

func (widget *redditWidget) parseCustomCommentsURL(subreddit, postId, postPath string) string {
	template := strings.ReplaceAll(widget.CommentsURLTemplate, "{SUBREDDIT}", subreddit)
	template = strings.ReplaceAll(template, "{POST-ID}", postId)
	template = strings.ReplaceAll(template, "{POST-PATH}", strings.TrimLeft(postPath, "/"))

	return template
}

func redditFetchError(err error, usePlaywright bool) error {
	var statusErr *httpStatusError
	if !usePlaywright && errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusForbidden {
		return fmt.Errorf(
			"fetching Reddit posts: %w; Reddit may be restricting API access. See the Reddit widget documentation for authentication options, including Playwright",
			err,
		)
	}

	return fmt.Errorf("fetching Reddit posts: %w", err)
}

func (widget *redditWidget) fetchSubredditPosts(ctx context.Context) (forumPostList, error) {
	clientCopy := *redditHTTPClient
	clientCopy.Timeout = resolveHTTPRequestTimeout(widget.Timeout)
	var client requestDoer = &clientCopy
	var baseURL string
	var requestURL string
	var headers http.Header
	query := url.Values{}
	app := &widget.AppAuth

	if !app.enabled {
		baseURL = "https://oauth.reddit.com"
		headers = http.Header{
			"User-Agent": []string{getBrowserUserAgentHeader()},
		}
	} else {
		baseURL = "https://oauth.reddit.com"

		if app.accessToken == "" || time.Now().Add(time.Minute).After(app.tokenExpiresAt) {
			if err := widget.fetchNewAppAccessToken(ctx); err != nil {
				return nil, fmt.Errorf("fetching new app access token: %w", err)
			}
		}

		headers = http.Header{
			"Authorization": []string{"Bearer " + app.accessToken},
			"User-Agent":    []string{app.Name + "/1.0"},
		}
	}

	if widget.Limit > 25 {
		query.Set("limit", strconv.Itoa(widget.Limit))
	}

	if widget.Search != "" {
		query.Set("q", widget.Search+" subreddit:"+widget.Subreddit)
		query.Set("sort", widget.SortBy)
		requestURL = fmt.Sprintf("%s/search.json?%s", baseURL, query.Encode())
	} else {
		if widget.SortBy == "top" {
			query.Set("t", widget.TopPeriod)
		}
		requestURL = fmt.Sprintf("%s/r/%s/%s.json?%s", baseURL, widget.Subreddit, widget.SortBy, query.Encode())
	}

	tokenRoute := "direct"

	if widget.RequestURLTemplate != "" {
		requestURL = strings.ReplaceAll(widget.RequestURLTemplate, "{REQUEST-URL}", requestURL)
	} else if widget.Proxy.client != nil {
		client = widget.redditProxyHTTPClient()
		tokenRoute = redditProxyRouteIdentity(widget.Proxy.URL)
	}

	request, err := http.NewRequestWithContext(ctx, "GET", requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating Reddit request: %w", err)
	}
	request.Header = headers

	if !widget.UsePlaywright && !app.enabled && widget.RequestURLTemplate == "" {
		token, err := getRedditGuestToken(ctx, tokenRoute, client)
		if err != nil {
			return nil, fmt.Errorf("solving Reddit guest challenge: %w", err)
		}
		request.Header.Set("Authorization", "Bearer "+token)
	}

	var responseJson subredditResponseJson
	if widget.UsePlaywright {
		responseJson, err = fetchRedditBrowserListing(ctx, widget.browserConfig, widget.browserRequestURL(), widget.Timeout)
	} else {
		responseJson, err = decodeJsonFromRequest[subredditResponseJson](client, request)
	}
	if err != nil {
		return nil, redditFetchError(err, widget.UsePlaywright)
	}

	if len(responseJson.Data.Children) == 0 {
		return nil, errors.New("no posts found")
	}

	posts := make(forumPostList, 0, len(responseJson.Data.Children))

	for i := range responseJson.Data.Children {
		post := &responseJson.Data.Children[i].Data

		if post.Stickied || post.Pinned {
			continue
		}

		var commentsUrl string

		if widget.CommentsURLTemplate == "" {
			commentsUrl = "https://www.reddit.com" + post.Permalink
		} else {
			commentsUrl = widget.parseCustomCommentsURL(widget.Subreddit, post.Id, post.Permalink)
		}

		forumPost := forumPost{
			Title:           html.UnescapeString(post.Title),
			DiscussionUrl:   commentsUrl,
			ThumbnailLink:   commentsUrl,
			TargetUrlDomain: post.Domain,
			CommentCount:    post.CommentsCount,
			Score:           post.Upvotes,
			TimePosted:      time.Unix(int64(post.Time), 0),
		}

		if post.Thumbnail != "" && post.Thumbnail != "self" && post.Thumbnail != "default" && post.Thumbnail != "nsfw" {
			forumPost.ThumbnailUrl = html.UnescapeString(post.Thumbnail)
		}

		if !post.IsSelf {
			forumPost.TargetUrl = post.Url
		}

		if widget.ShowFlairs && post.Flair != "" {
			forumPost.Tags = append(forumPost.Tags, post.Flair)
		}

		if len(post.ParentList) > 0 {
			forumPost.IsCrosspost = true
			forumPost.TargetUrlDomain = "r/" + post.ParentList[0].Subreddit

			if widget.CommentsURLTemplate == "" {
				forumPost.TargetUrl = "https://www.reddit.com" + post.ParentList[0].Permalink
			} else {
				forumPost.TargetUrl = widget.parseCustomCommentsURL(
					post.ParentList[0].Subreddit,
					post.ParentList[0].Id,
					post.ParentList[0].Permalink,
				)
			}
		}

		posts = append(posts, forumPost)
	}

	return posts, nil
}

func (widget *redditWidget) fetchNewAppAccessToken(ctx context.Context) error {
	body := strings.NewReader("grant_type=client_credentials")
	req, err := http.NewRequestWithContext(
		ctx,
		"POST",
		"https://www.reddit.com/api/v1/access_token",
		body,
	)
	if err != nil {
		return fmt.Errorf("creating request for app access token: %w", err)
	}

	app := &widget.AppAuth
	req.SetBasicAuth(app.ID, app.Secret)
	req.Header.Add("User-Agent", app.Name+"/1.0")
	req.Header.Add("Content-Type", "application/x-www-form-urlencoded")

	type tokenResponse struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}

	client := newHTTPClient(widget.Timeout, false)
	if widget.Proxy.client != nil {
		client = widget.redditProxyHTTPClient()
	}
	response, err := decodeJsonFromRequest[tokenResponse](client, req)
	if err != nil {
		return err
	}

	app.accessToken = response.AccessToken
	app.tokenExpiresAt = time.Now().Add(time.Duration(response.ExpiresIn) * time.Second)

	return nil
}

// On Windows the default HTTP client works fine, but on Linux it seems to
// get detected and blocked by reddit (or cloudflare) presumably because of TLS fingerprinting,
// so we use uTLS to mimic a real browser's TLS fingerprint, which seems to work around the issue
var redditHTTPClient = &http.Client{
	Timeout: defaultClientTimeout,
	//nolint:staticcheck // Preserve the specialized uTLS/HTTP2 transport used to avoid Reddit TLS fingerprint blocking.
	Transport: observeHTTPTransport(&http2.Transport{
		//nolint:staticcheck // Preserve the custom Firefox TLS handshake required by this transport.
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}

			tcpConn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}

			uconn := utls.UClient(tcpConn, &utls.Config{
				ServerName: host,
			}, utls.HelloFirefox_Auto)

			if err := uconn.HandshakeContext(ctx); err != nil {
				_ = tcpConn.Close()
				return nil, err
			}

			return uconn, nil
		},
	}),
}

var (
	redditChallengePattern = regexp.MustCompile(`await\(async \w+\s*=>\s*\w+\s*\+\s*\w+\)\("([^"]+)"\)`)
	redditTokenPattern     = regexp.MustCompile(`name="jsc_token"\s+value="([^"]+)"`)
	redditOrigRPattern     = regexp.MustCompile(`name="jsc_orig_r"\s+value="([^"]*)"`)
)

func parseRedditChallengeForm(body []byte) (string, string, string, error) {
	challengeMatches := redditChallengePattern.FindSubmatch(body)
	if challengeMatches == nil {
		return "", "", "", errors.New("no JS challenge found")
	}

	tokenMatches := redditTokenPattern.FindSubmatch(body)
	if tokenMatches == nil {
		return "", "", "", errors.New("no jsc_token found in challenge page")
	}

	origRMatches := redditOrigRPattern.FindSubmatch(body)
	if origRMatches == nil {
		return "", "", "", errors.New("no jsc_orig_r found in challenge page")
	}

	return string(challengeMatches[1]), string(tokenMatches[1]), string(origRMatches[1]), nil
}

// Share guest bearer tokens between widgets using the same request route,
// avoiding unnecessary Reddit challenge requests. Direct requests and distinct
// proxies maintain separate tokens so challenge and content requests use the
// same network route.
const redditGuestTokenRouteStateLimit = 128

type redditGuestTokenRouteState struct {
	mu         sync.Mutex
	lastUpdate time.Time
	lastAccess time.Time
	token      string
}

var redditGuestTokenRoutes = struct {
	sync.Mutex
	states map[string]*redditGuestTokenRouteState
}{
	states: make(map[string]*redditGuestTokenRouteState),
}

func redditProxyRouteIdentity(proxyURL string) string {
	sum := sha256.Sum256([]byte(proxyURL))
	return fmt.Sprintf("proxy:%x", sum[:16])
}

func redditGuestTokenRouteStateFor(route string) *redditGuestTokenRouteState {
	now := time.Now()

	redditGuestTokenRoutes.Lock()
	defer redditGuestTokenRoutes.Unlock()

	if state := redditGuestTokenRoutes.states[route]; state != nil {
		state.lastAccess = now
		return state
	}

	if len(redditGuestTokenRoutes.states) >= redditGuestTokenRouteStateLimit {
		var oldestRoute string
		var oldestAccess time.Time
		for candidateRoute, state := range redditGuestTokenRoutes.states {
			if oldestRoute == "" || state.lastAccess.Before(oldestAccess) {
				oldestRoute = candidateRoute
				oldestAccess = state.lastAccess
			}
		}
		delete(redditGuestTokenRoutes.states, oldestRoute)
	}

	state := &redditGuestTokenRouteState{lastAccess: now}
	redditGuestTokenRoutes.states[route] = state
	return state
}

var getRedditGuestToken = func(
	ctx context.Context,
	route string,
	client requestDoer,
) (string, error) {
	state := redditGuestTokenRouteStateFor(route)

	state.mu.Lock()
	defer state.mu.Unlock()

	// Limit guest-token caching to six hours so an invalid token does not persist for
	// an extended period; this flow has no explicit forced-refresh mechanism.
	if time.Since(state.lastUpdate) < 6*time.Hour && state.token != "" {
		return state.token, nil
	}

	token, err := fetchRedditGuestToken(ctx, client)
	if err != nil {
		if state.token != "" {
			slog.Warn(
				"Failed to refresh Reddit guest token; using cached value",
				"route",
				route,
				"error",
				err,
			)
			return state.token, nil
		}
		return "", err
	}

	state.lastUpdate = time.Now()
	state.token = token
	return token, nil
}

func fetchRedditGuestToken(ctx context.Context, client requestDoer) (string, error) {
	request, err := http.NewRequestWithContext(ctx, "GET", "https://www.reddit.com/", nil)
	if err != nil {
		return "", err
	}

	setBrowserUserAgentHeader(request)

	response, err := client.Do(request)
	if err != nil {
		return "", safeHTTPTransportError(err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return "", unexpectedHTTPStatusError(response)
	}

	challengeBody, err := readDefaultHTTPResponseBody(response.Body)
	if err != nil {
		return "", fmt.Errorf("reading Reddit challenge response: %w", err)
	}

	challengeStr, token, origR, err := parseRedditChallengeForm(challengeBody)
	if err != nil {
		return "", err
	}

	solution := challengeStr + challengeStr // the JS does: e + e

	params := url.Values{
		"solution":     {solution},
		"js_challenge": {"1"},
		"jsc_token":    {token},
		"jsc_orig_r":   {origR},
	}
	request, err = http.NewRequestWithContext(
		ctx,
		"GET",
		"https://www.reddit.com/?"+params.Encode(),
		nil,
	)
	if err != nil {
		return "", err
	}

	setBrowserUserAgentHeader(request)

	response, err = client.Do(request)
	if err != nil {
		return "", safeHTTPTransportError(err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return "", unexpectedHTTPStatusError(response)
	}

	for _, cookie := range response.Cookies() {
		if cookie.Name == "token_v2" {
			return cookie.Value, nil
		}
	}

	return "", errors.New("no token_v2 cookie found")
}

func (widget *redditWidget) setDefaultLimit(value int) {
	widget.Limit = value
}

func (widget *redditWidget) setDefaultCollapseAfter(value int) {
	widget.CollapseAfter = value
}

func (widget *redditWidget) setDefaultProxy(value proxyOptionsField) error {
	widget.Proxy.URL = value.URL
	widget.Proxy.AllowInsecure = value.AllowInsecure
	widget.Proxy.Timeout = value.Timeout

	return widget.Proxy.initializeClient(widget.Proxy.URL)
}

func (widget *redditWidget) setDefaultTimeout(value durationField) {
	widget.Timeout = value
}

// redditProxyHTTPClient preserves the proxy transport. An explicit proxy
// timeout wins over the widget HTTP timeout; neither shared client is mutated.
func (widget *redditWidget) redditProxyHTTPClient() *http.Client {
	client := *widget.Proxy.client
	if widget.Proxy.Timeout > 0 {
		client.Timeout = resolveHTTPRequestTimeout(widget.Proxy.Timeout)
	} else {
		client.Timeout = resolveHTTPRequestTimeout(widget.Timeout)
	}
	return &client
}
