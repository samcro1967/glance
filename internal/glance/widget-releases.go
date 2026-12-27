package glance

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var releasesWidgetTemplate = mustParseTemplate("releases.html", "widget-base.html")
var releasesWidgetExpandedTemplate = mustParseTemplate("releases-expanded.html")

type releasesWidget struct {
	widgetBase     `yaml:",inline"`
	Timeout        durationField     `yaml:"timeout"`
	Releases       appReleaseList    `yaml:"-"`
	Repositories   []*releaseRequest `yaml:"repositories"`
	Token          string            `yaml:"token"`
	GitLabToken    string            `yaml:"gitlab-token"`
	Limit          int               `yaml:"limit"`
	CollapseAfter  int               `yaml:"collapse-after"`
	ShowSourceIcon bool              `yaml:"show-source-icon"`
}

func (widget *releasesWidget) initialize() error {
	widget.withTitle("Releases").withCacheDuration(2 * time.Hour)

	if widget.Limit <= 0 {
		widget.Limit = 10
	}

	if widget.CollapseAfter == 0 || widget.CollapseAfter < -1 {
		widget.CollapseAfter = 5
	}

	for i := range widget.Repositories {
		r := widget.Repositories[i]

		if (r.source == releaseSourceGithub || r.source == releaseSourceGHCR) && widget.Token != "" {
			r.token = &widget.Token
		} else if r.source == releaseSourceGitlab && widget.GitLabToken != "" {
			r.token = &widget.GitLabToken
		}
	}

	return nil
}

func (widget *releasesWidget) update(ctx context.Context) {
	releases, err := fetchLatestReleases(ctx, widget.Repositories, widget.Timeout)

	if !widget.canContinueUpdateAfterHandlingErr(err) {
		return
	}

	if len(releases) > widget.Limit {
		releases = releases[:widget.Limit]
	}

	for i := range releases {
		releases[i].SourceIconURL = widget.Providers.assetResolver("icons/" + releaseSourceIconName(releases[i].Source) + ".svg")
	}

	widget.Releases = releases
}

func (widget *releasesWidget) Render() template.HTML {
	return widget.renderTemplate(widget, releasesWidgetTemplate)
}
func (widget *releasesWidget) RenderExpanded() template.HTML {
	return widget.renderTemplate(widget, releasesWidgetExpandedTemplate)
}

type releaseSource string

const (
	releaseSourceCodeberg  releaseSource = "codeberg"
	releaseSourceGithub    releaseSource = "github"
	releaseSourceGitlab    releaseSource = "gitlab"
	releaseSourceGHCR      releaseSource = "ghcr"
	releaseSourceDockerHub releaseSource = "dockerhub"
)

func releaseSourceIconName(source releaseSource) string {
	if source == releaseSourceGHCR {
		return string(releaseSourceGithub)
	}
	return string(source)
}

type appRelease struct {
	Source        releaseSource
	SourceIconURL string
	Name          string
	Version       string
	NotesUrl      string
	TimeReleased  time.Time
	Downvotes     int
}

type appReleaseList []appRelease

func (r appReleaseList) sortByNewest() appReleaseList {
	sort.Slice(r, func(i, j int) bool {
		return r[i].TimeReleased.After(r[j].TimeReleased)
	})

	return r
}

type releaseRequest struct {
	IncludePreleases bool   `yaml:"include-prereleases"`
	UseTags          bool   `yaml:"use-tags"`
	Repository       string `yaml:"repository"`
	BaseURL          string `yaml:"base-url"`

	source releaseSource
	token  *string
}

func (r *releaseRequest) UnmarshalYAML(node *yaml.Node) error {
	type releaseRequestAlias releaseRequest
	alias := (*releaseRequestAlias)(r)
	var repository string

	if err := node.Decode(&repository); err != nil {
		if err := node.Decode(alias); err != nil {
			return fmt.Errorf("could not umarshal repository into string or struct: %w", err)
		}
	}

	if r.Repository == "" {
		if repository == "" {
			return errors.New("repository is required")
		} else {
			r.Repository = repository
		}
	}

	parts := strings.SplitN(r.Repository, ":", 2)
	if len(parts) == 1 {
		r.source = releaseSourceGithub
	} else {
		r.Repository = parts[1]

		switch parts[0] {
		case string(releaseSourceGithub):
			r.source = releaseSourceGithub
		case string(releaseSourceGitlab):
			r.source = releaseSourceGitlab
		case string(releaseSourceGHCR):
			r.source = releaseSourceGHCR
		case string(releaseSourceDockerHub):
			r.source = releaseSourceDockerHub
		case string(releaseSourceCodeberg):
			r.source = releaseSourceCodeberg
		default:
			return errors.New("invalid source")
		}
	}

	if r.BaseURL != "" {
		if r.source != releaseSourceGitlab && r.source != releaseSourceCodeberg {
			return fmt.Errorf("base-url is not supported for %s repositories", r.source)
		}

		baseURL, err := normalizeReleaseBaseURL(r.BaseURL)
		if err != nil {
			return err
		}
		r.BaseURL = baseURL
	}

	if r.UseTags && r.source != releaseSourceGithub && r.source != releaseSourceGitlab {
		return fmt.Errorf("use-tags is only supported for GitHub and GitLab repositories, not %s", r.source)
	}

	return nil
}

func normalizeReleaseBaseURL(value string) (string, error) {
	parsed, err := url.Parse(value)
	if err != nil {
		return "", fmt.Errorf("invalid base-url: %w", err)
	}

	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("base-url must be an absolute http or https URL")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("base-url must not contain credentials, a query, or a fragment")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", errors.New("base-url must not contain a path")
	}

	parsed.Path = ""
	return strings.TrimSuffix(parsed.String(), "/"), nil
}

func (r *releaseRequest) providerBaseURL(defaultURL string) string {
	if r.BaseURL != "" {
		return r.BaseURL
	}
	return defaultURL
}

func fetchLatestReleases(ctx context.Context, requests []*releaseRequest, timeouts ...durationField) (appReleaseList, error) {
	task := func(request *releaseRequest) (*appRelease, error) {
		return fetchLatestReleaseTask(ctx, request, timeouts...)
	}

	job := newJob(task, requests).withWorkers(20).withContext(ctx)
	results, errs, err := workerPoolDo(job)
	if err != nil {
		return nil, fmt.Errorf("%w: fetching releases: %w", errNoContent, err)
	}

	var failed int
	var firstFailure error

	releases := make(appReleaseList, 0, len(requests))

	for i := range results {
		if errs[i] != nil {
			failed++

			if firstFailure == nil {
				firstFailure = errs[i]
			}

			continue
		}

		releases = append(releases, *results[i])
	}

	if failed == len(requests) {
		return nil, contentFetchError(
			errNoContent,
			failed,
			len(requests),
			"releases",
			firstFailure,
		)
	}

	releases.sortByNewest()

	if failed > 0 {
		return releases, contentFetchError(
			errPartialContent,
			failed,
			len(requests),
			"releases",
			firstFailure,
		)
	}

	return releases, nil
}

func fetchLatestReleaseTask(ctx context.Context, request *releaseRequest, timeouts ...durationField) (*appRelease, error) {
	switch request.source {
	case releaseSourceCodeberg:
		return fetchLatestCodebergRelease(ctx, request, timeouts...)
	case releaseSourceGithub:
		if request.UseTags {
			return fetchLatestGithubTag(ctx, request, timeouts...)
		}
		return fetchLatestGithubRelease(ctx, request, timeouts...)
	case releaseSourceGitlab:
		if request.UseTags {
			return fetchLatestGitLabTag(ctx, request, timeouts...)
		}
		return fetchLatestGitLabRelease(ctx, request, timeouts...)
	case releaseSourceGHCR:
		return fetchLatestGHCRRelease(ctx, request, timeouts...)
	case releaseSourceDockerHub:
		return fetchLatestDockerHubRelease(ctx, request, timeouts...)
	}

	return nil, errors.New("unsupported source")
}

type githubReleaseResponseJson struct {
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	HtmlUrl     string `json:"html_url"`
	Draft       bool   `json:"draft"`
	Reactions   struct {
		Downvotes int `json:"-1"`
	} `json:"reactions"`
}

func fetchLatestGithubRelease(ctx context.Context, request *releaseRequest, timeouts ...durationField) (*appRelease, error) {
	baseURL := fmt.Sprintf("https://api.github.com/repos/%s/releases", request.Repository)
	client := newProviderHTTPClient(timeouts...)
	newRequest := func(suffix string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+suffix, nil)
		if err != nil {
			return nil, err
		}
		if request.token != nil {
			req.Header.Set("Authorization", "Bearer "+(*request.token))
		}
		return req, nil
	}

	var response githubReleaseResponseJson
	if !request.IncludePreleases {
		httpRequest, err := newRequest("/latest")
		if err != nil {
			return nil, err
		}
		response, err = decodeJsonFromRequest[githubReleaseResponseJson](client, httpRequest)
		if err != nil {
			return nil, err
		}
	} else {
		fetchPage := func(query string) ([]githubReleaseResponseJson, error) {
			httpRequest, err := newRequest(query)
			if err != nil {
				return nil, err
			}
			return decodeJsonFromRequest[[]githubReleaseResponseJson](client, httpRequest)
		}
		// Keep the ordinary one-result request. Only tokens that can see a
		// leading draft need the larger paginated search.
		responses, err := fetchPage("?per_page=1")
		if err != nil {
			return nil, err
		}

		if len(responses) == 0 {
			return nil, fmt.Errorf("no releases found for repository %s", request.Repository)
		}
		if !responses[0].Draft {
			response = responses[0]
		} else {
			// Bound additional requests even if a provider keeps returning
			// full pages. Never follow a provider-supplied pagination URL.
			const pageSize = 100
			const maxPages = 10
			found := false
			for page := 1; page <= maxPages && !found; page++ {
				responses, err = fetchPage(fmt.Sprintf("?per_page=%d&page=%d", pageSize, page))
				if err != nil {
					return nil, err
				}
				for _, candidate := range responses {
					if !candidate.Draft {
						response = candidate
						found = true
						break
					}
				}
				if !found && len(responses) < pageSize {
					return nil, fmt.Errorf("no published releases found for repository %s", request.Repository)
				}
			}
			if !found {
				return nil, fmt.Errorf("published release search limit reached for repository %s", request.Repository)
			}
		}
	}

	return &appRelease{
		Source:       releaseSourceGithub,
		Name:         request.Repository,
		Version:      normalizeVersionFormat(response.TagName),
		NotesUrl:     response.HtmlUrl,
		TimeReleased: parseRFC3339Time(response.PublishedAt),
		Downvotes:    response.Reactions.Downvotes,
	}, nil
}

type githubTagsFeed struct {
	Entries []struct {
		Title   string `xml:"title"`
		Updated string `xml:"updated"`
		Links   []struct {
			Rel  string `xml:"rel,attr"`
			Href string `xml:"href,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

// GitHub Atom entries are ordered by update time without consuming REST API quota.
func fetchLatestGithubTag(ctx context.Context, request *releaseRequest, timeouts ...durationField) (*appRelease, error) {
	requestURL := fmt.Sprintf("https://github.com/%s/tags.atom", request.Repository)
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}
	feed, err := decodeXmlFromRequest[githubTagsFeed](newProviderHTTPClient(timeouts...), httpRequest)
	if err != nil {
		return nil, err
	}
	return githubTagToRelease(request.Repository, feed)
}

func githubTagToRelease(repository string, feed githubTagsFeed) (*appRelease, error) {
	if len(feed.Entries) == 0 {
		return nil, fmt.Errorf("no tags found for repository %s", repository)
	}
	entry := feed.Entries[0]
	notesURL := fmt.Sprintf("https://github.com/%s/tags", repository)
	for _, link := range entry.Links {
		if link.Rel != "alternate" {
			continue
		}
		parsed, err := url.Parse(link.Href)
		if err == nil && parsed.Scheme == "https" && parsed.Host == "github.com" && parsed.User == nil {
			notesURL = link.Href
			break
		}
	}
	return &appRelease{Source: releaseSourceGithub, Name: repository, Version: normalizeVersionFormat(entry.Title), NotesUrl: notesURL, TimeReleased: parseRFC3339Time(entry.Updated)}, nil
}

type ghcrPackageVersionResponse struct {
	UpdatedAt string `json:"updated_at"`
	HTMLURL   string `json:"html_url"`
	Metadata  struct {
		Container struct {
			Tags []string `json:"tags"`
		} `json:"container"`
	} `json:"metadata"`
}

func parseGHCRRepository(repository string) (owner string, packageName string, tag string, err error) {
	slash := strings.Index(repository, "/")
	if slash <= 0 || slash == len(repository)-1 {
		return "", "", "", fmt.Errorf("invalid GHCR repository name: %s", repository)
	}

	owner = repository[:slash]
	packageName = repository[slash+1:]
	if colon := strings.LastIndex(packageName, ":"); colon >= 0 {
		tag = packageName[colon+1:]
		packageName = packageName[:colon]
	}

	if strings.TrimSpace(owner) == "" || strings.TrimSpace(packageName) == "" || (strings.Contains(repository, ":") && tag == "") {
		return "", "", "", fmt.Errorf("invalid GHCR repository name: %s", repository)
	}

	return owner, packageName, tag, nil
}

func ghcrPackageVersionsURL(owner string, packageName string, organization bool) string {
	owner = url.PathEscape(owner)
	packageName = url.PathEscape(packageName)
	if organization {
		return fmt.Sprintf("https://api.github.com/orgs/%s/packages/container/%s/versions?per_page=100", owner, packageName)
	}
	return fmt.Sprintf("https://api.github.com/users/%s/packages/container/%s/versions?per_page=100", owner, packageName)
}

func fetchGHCRPackageVersions(ctx context.Context, requestURL string, token *string, timeouts ...durationField) ([]ghcrPackageVersionResponse, error) {
	httpRequest, err := http.NewRequestWithContext(ctx, "GET", requestURL, nil)
	if err != nil {
		return nil, err
	}
	if token != nil {
		httpRequest.Header.Add("Authorization", "Bearer "+*token)
	}
	return decodeJsonFromRequest[[]ghcrPackageVersionResponse](newProviderHTTPClient(timeouts...), httpRequest)
}

func fetchLatestGHCRRelease(ctx context.Context, request *releaseRequest, timeouts ...durationField) (*appRelease, error) {
	owner, packageName, requestedTag, err := parseGHCRRepository(request.Repository)
	if err != nil {
		return nil, err
	}

	versions, err := fetchGHCRPackageVersions(ctx, ghcrPackageVersionsURL(owner, packageName, true), request.token, timeouts...)
	if err != nil {
		var statusErr *httpStatusError
		if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusNotFound {
			return nil, err
		}
		versions, err = fetchGHCRPackageVersions(ctx, ghcrPackageVersionsURL(owner, packageName, false), request.token, timeouts...)
		if err != nil {
			return nil, err
		}
	}

	var selected *ghcrPackageVersionResponse
	selectedTag := ""
	for i := range versions {
		version := &versions[i]
		for _, candidateTag := range version.Metadata.Container.Tags {
			if requestedTag != "" && candidateTag != requestedTag {
				continue
			}
			if selected == nil || parseRFC3339Time(version.UpdatedAt).After(parseRFC3339Time(selected.UpdatedAt)) {
				selected = version
				selectedTag = candidateTag
			}
			if requestedTag != "" {
				break
			}
		}
	}

	if selected == nil {
		if requestedTag != "" {
			return nil, fmt.Errorf("tag %q not found for GHCR repository %s/%s", requestedTag, owner, packageName)
		}
		return nil, fmt.Errorf("no tagged versions found for GHCR repository %s/%s", owner, packageName)
	}

	return &appRelease{
		Source:       releaseSourceGHCR,
		Name:         owner + "/" + packageName,
		Version:      selectedTag,
		NotesUrl:     selected.HTMLURL,
		TimeReleased: parseRFC3339Time(selected.UpdatedAt),
	}, nil
}

type dockerHubRepositoryTagsResponse struct {
	Results []dockerHubRepositoryTagResponse `json:"results"`
}

type dockerHubRepositoryTagResponse struct {
	Name       string `json:"name"`
	LastPushed string `json:"tag_last_pushed"`
}

const dockerHubOfficialRepoTagURLFormat = "https://hub.docker.com/_/%s/tags?name=%s"
const dockerHubRepoTagURLFormat = "https://hub.docker.com/r/%s/tags?name=%s"
const dockerHubTagsURLFormat = "https://hub.docker.com/v2/namespaces/%s/repositories/%s/tags"
const dockerHubSpecificTagURLFormat = "https://hub.docker.com/v2/namespaces/%s/repositories/%s/tags/%s"

func fetchLatestDockerHubRelease(ctx context.Context, request *releaseRequest, timeouts ...durationField) (*appRelease, error) {
	nameParts := strings.Split(request.Repository, "/")

	if len(nameParts) > 2 {
		return nil, fmt.Errorf("invalid repository name: %s", request.Repository)
	} else if len(nameParts) == 1 {
		nameParts = []string{"library", nameParts[0]}
	}

	tagParts := strings.SplitN(nameParts[1], ":", 2)
	var requestURL string

	if len(tagParts) == 2 {
		requestURL = fmt.Sprintf(dockerHubSpecificTagURLFormat, nameParts[0], tagParts[0], tagParts[1])
	} else {
		requestURL = fmt.Sprintf(dockerHubTagsURLFormat, nameParts[0], nameParts[1])
	}

	httpRequest, err := http.NewRequestWithContext(ctx, "GET", requestURL, nil)
	if err != nil {
		return nil, err
	}

	if request.token != nil {
		httpRequest.Header.Add("Authorization", "Bearer "+(*request.token))
	}

	var tag *dockerHubRepositoryTagResponse

	if len(tagParts) == 1 {
		response, err := decodeJsonFromRequest[dockerHubRepositoryTagsResponse](newProviderHTTPClient(timeouts...), httpRequest)
		if err != nil {
			return nil, err
		}

		if len(response.Results) == 0 {
			return nil, fmt.Errorf("no tags found for repository: %s", request.Repository)
		}

		tag = &response.Results[0]
	} else {
		response, err := decodeJsonFromRequest[dockerHubRepositoryTagResponse](newProviderHTTPClient(timeouts...), httpRequest)
		if err != nil {
			return nil, err
		}

		tag = &response
	}

	var repo string
	var displayName string
	var notesURL string

	if len(tagParts) == 1 {
		repo = nameParts[1]
	} else {
		repo = tagParts[0]
	}

	if nameParts[0] == "library" {
		displayName = repo
		notesURL = fmt.Sprintf(dockerHubOfficialRepoTagURLFormat, repo, tag.Name)
	} else {
		displayName = nameParts[0] + "/" + repo
		notesURL = fmt.Sprintf(dockerHubRepoTagURLFormat, displayName, tag.Name)
	}

	return &appRelease{
		Source:       releaseSourceDockerHub,
		NotesUrl:     notesURL,
		Name:         displayName,
		Version:      tag.Name,
		TimeReleased: parseRFC3339Time(tag.LastPushed),
	}, nil
}

type gitlabReleaseResponseJson struct {
	TagName    string `json:"tag_name"`
	ReleasedAt string `json:"released_at"`
	Links      struct {
		Self string `json:"self"`
	} `json:"_links"`
}

func gitLabReleaseURL(request *releaseRequest) string {
	return fmt.Sprintf(
		"%s/api/v4/projects/%s/releases/permalink/latest",
		request.providerBaseURL("https://gitlab.com"),
		url.QueryEscape(request.Repository),
	)
}

func fetchLatestGitLabRelease(ctx context.Context, request *releaseRequest, timeouts ...durationField) (*appRelease, error) {
	httpRequest, err := http.NewRequestWithContext(
		ctx,
		"GET",
		gitLabReleaseURL(request),
		nil,
	)
	if err != nil {
		return nil, err
	}

	if request.token != nil {
		httpRequest.Header.Add("PRIVATE-TOKEN", *request.token)
	}

	response, err := decodeJsonFromRequest[gitlabReleaseResponseJson](newProviderHTTPClient(timeouts...), httpRequest)
	if err != nil {
		return nil, err
	}

	return &appRelease{
		Source:       releaseSourceGitlab,
		Name:         request.Repository,
		Version:      normalizeVersionFormat(response.TagName),
		NotesUrl:     response.Links.Self,
		TimeReleased: parseRFC3339Time(response.ReleasedAt),
	}, nil
}

type gitlabTagResponseJson struct {
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	Commit    struct {
		CreatedAt string `json:"created_at"`
	} `json:"commit"`
}

func gitLabTagsURL(request *releaseRequest) string {
	return fmt.Sprintf("%s/api/v4/projects/%s/repository/tags?order_by=updated&sort=desc&per_page=1", request.providerBaseURL("https://gitlab.com"), url.QueryEscape(request.Repository))
}

func fetchLatestGitLabTag(ctx context.Context, request *releaseRequest, timeouts ...durationField) (*appRelease, error) {
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, gitLabTagsURL(request), nil)
	if err != nil {
		return nil, err
	}
	if request.token != nil {
		httpRequest.Header.Add("PRIVATE-TOKEN", *request.token)
	}
	tags, err := decodeJsonFromRequest[[]gitlabTagResponseJson](newProviderHTTPClient(timeouts...), httpRequest)
	if err != nil {
		return nil, err
	}
	return gitlabTagToRelease(request, tags)
}

func gitlabTagToRelease(request *releaseRequest, tags []gitlabTagResponseJson) (*appRelease, error) {
	if len(tags) == 0 {
		return nil, fmt.Errorf("no tags found for repository %s", request.Repository)
	}
	tag := tags[0]
	notesURL := fmt.Sprintf("%s/%s/-/tags/%s", request.providerBaseURL("https://gitlab.com"), request.Repository, url.PathEscape(tag.Name))
	// Lightweight tags and older GitLab versions may omit the tag creation date.
	createdAt := tag.CreatedAt
	if createdAt == "" {
		createdAt = tag.Commit.CreatedAt
	}
	return &appRelease{Source: releaseSourceGitlab, Name: request.Repository, Version: normalizeVersionFormat(tag.Name), NotesUrl: notesURL, TimeReleased: parseRFC3339Time(createdAt)}, nil
}

type codebergReleaseResponseJson struct {
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	HtmlUrl     string `json:"html_url"`
}

func codebergReleaseURL(request *releaseRequest) string {
	return fmt.Sprintf(
		"%s/api/v1/repos/%s/releases/latest",
		request.providerBaseURL("https://codeberg.org"),
		request.Repository,
	)
}

func fetchLatestCodebergRelease(ctx context.Context, request *releaseRequest, timeouts ...durationField) (*appRelease, error) {
	httpRequest, err := http.NewRequestWithContext(
		ctx,
		"GET",
		codebergReleaseURL(request),
		nil,
	)
	if err != nil {
		return nil, err
	}

	response, err := decodeJsonFromRequest[codebergReleaseResponseJson](newProviderHTTPClient(timeouts...), httpRequest)
	if err != nil {
		return nil, err
	}

	return &appRelease{
		Source:       releaseSourceCodeberg,
		Name:         request.Repository,
		Version:      normalizeVersionFormat(response.TagName),
		NotesUrl:     response.HtmlUrl,
		TimeReleased: parseRFC3339Time(response.PublishedAt),
	}, nil
}

func (widget *releasesWidget) setDefaultLimit(value int) {
	widget.Limit = value
}

func (widget *releasesWidget) setDefaultCollapseAfter(value int) {
	widget.CollapseAfter = value
}

func (widget *releasesWidget) setDefaultTimeout(value durationField) {
	widget.Timeout = value
}
