package glance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	forkReleaseRepository    = "samcro1967/glance"
	forkReleaseCheckInterval = 6 * time.Hour
	forkReleaseNotesLimit    = 128 * 1024
)

var forkReleaseVersionPattern = regexp.MustCompile(
	`^v([0-9]+)\.([0-9]+)\.([0-9]+)-samcro1967\.r([0-9]+)$`,
)

type releaseStatus int

const (
	releaseStatusUnknown releaseStatus = iota
	releaseStatusLatest
	releaseStatusUpdateAvailable
)

type releaseStatusResult struct {
	Status               releaseStatus
	LatestVersion        string
	ReleaseURL           string
	InstalledPublishedAt time.Time
	InstalledNotesHTML   template.HTML
}

func (result releaseStatusResult) InstalledReleaseTooltip() string {
	if result.InstalledPublishedAt.IsZero() {
		return ""
	}
	return "Released " + result.InstalledPublishedAt.UTC().Format("January 2, 2006")
}

func (result releaseStatusResult) IsLatest() bool {
	return result.Status == releaseStatusLatest
}

func (result releaseStatusResult) IsUpdateAvailable() bool {
	return result.Status == releaseStatusUpdateAvailable
}

type releaseStatusCache struct {
	mu     sync.RWMutex
	result releaseStatusResult
}

func (cache *releaseStatusCache) get() releaseStatusResult {
	cache.mu.RLock()
	defer cache.mu.RUnlock()

	return cache.result
}

func (cache *releaseStatusCache) set(result releaseStatusResult) {
	cache.mu.Lock()
	cache.result = result
	cache.mu.Unlock()
}

type forkReleaseVersion struct {
	Major    int
	Minor    int
	Patch    int
	Revision int
}

func parseForkReleaseVersion(version string) (forkReleaseVersion, bool) {
	matches := forkReleaseVersionPattern.FindStringSubmatch(version)
	if matches == nil {
		return forkReleaseVersion{}, false
	}

	values := make([]int, 4)
	for i := range values {
		value, err := strconv.Atoi(matches[i+1])
		if err != nil {
			return forkReleaseVersion{}, false
		}

		values[i] = value
	}

	return forkReleaseVersion{
		Major:    values[0],
		Minor:    values[1],
		Patch:    values[2],
		Revision: values[3],
	}, true
}

func compareForkReleaseVersions(a, b forkReleaseVersion) int {
	aValues := [...]int{a.Major, a.Minor, a.Patch, a.Revision}
	bValues := [...]int{b.Major, b.Minor, b.Patch, b.Revision}

	for i := range aValues {
		switch {
		case aValues[i] < bValues[i]:
			return -1
		case aValues[i] > bValues[i]:
			return 1
		}
	}

	return 0
}

func checkForkReleaseStatus(
	ctx context.Context,
	currentVersion string,
) (releaseStatusResult, error) {
	if currentVersion == "dev" {
		return releaseStatusResult{}, nil
	}

	current, ok := parseForkReleaseVersion(currentVersion)
	if !ok {
		return releaseStatusResult{}, nil
	}

	latestRelease, err := fetchLatestGithubRelease(ctx, &releaseRequest{
		Repository: forkReleaseRepository,
		source:     releaseSourceGithub,
	})
	if err != nil {
		return releaseStatusResult{}, fmt.Errorf("fetching latest fork release: %w", err)
	}

	latest, ok := parseForkReleaseVersion(latestRelease.Version)
	if !ok {
		return releaseStatusResult{
			LatestVersion: latestRelease.Version,
			ReleaseURL:    latestRelease.NotesUrl,
		}, nil
	}

	result := releaseStatusResult{
		LatestVersion: latestRelease.Version,
		ReleaseURL:    latestRelease.NotesUrl,
	}

	switch compareForkReleaseVersions(current, latest) {
	case 0:
		result.Status = releaseStatusLatest
	case -1:
		result.Status = releaseStatusUpdateAvailable
	}

	return result, nil
}

// Installed release metadata is independent of the latest available release.
type installedForkReleaseMetadata struct {
	PublishedAt time.Time
	NotesHTML   template.HTML
}

// Decode the optional description separately so malformed notes cannot
// invalidate an otherwise verified publication date.
type installedForkReleaseResponse struct {
	TagName     string          `json:"tag_name"`
	PublishedAt string          `json:"published_at"`
	Body        json.RawMessage `json:"body"`
	Draft       bool            `json:"draft"`
	Prerelease  bool            `json:"prerelease"`
}

func fetchInstalledForkReleaseMetadata(ctx context.Context, version string, includeNotes bool) (installedForkReleaseMetadata, error) {
	var metadata installedForkReleaseMetadata
	if _, ok := parseForkReleaseVersion(version); !ok {
		return metadata, nil
	}

	requestURL := "https://api.github.com/repos/" + forkReleaseRepository + "/releases/tags/" + url.PathEscape(version)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return metadata, fmt.Errorf("creating installed fork release request: %w", err)
	}

	response, err := decodeJsonFromRequest[installedForkReleaseResponse](defaultHTTPClient, request)
	if err != nil {
		return metadata, fmt.Errorf("fetching installed fork release: %w", err)
	}
	return prepareInstalledForkReleaseMetadata(response, version, includeNotes)
}

// Shared by the runtime and the explicit operator preview.
func prepareInstalledForkReleaseMetadata(response installedForkReleaseResponse, version string, includeNotes bool) (installedForkReleaseMetadata, error) {
	var metadata installedForkReleaseMetadata
	if _, ok := parseForkReleaseVersion(version); !ok || response.Draft || response.Prerelease {
		return metadata, errors.New("not a published formal fork release")
	}
	if response.TagName != version {
		return metadata, errors.New("installed fork release response has a different tag")
	}

	publishedAt, err := time.Parse(time.RFC3339, response.PublishedAt)
	if err != nil || publishedAt.IsZero() {
		return metadata, errors.New("installed fork release has no valid publication date")
	}
	metadata.PublishedAt = publishedAt.UTC()
	if !includeNotes {
		return metadata, nil
	}

	var notes string
	if err := json.Unmarshal(response.Body, &notes); err != nil {
		return metadata, nil
	}
	metadata.NotesHTML, err = acceptedReleaseNotesHTML([]byte(notes))
	if err != nil {
		return metadata, fmt.Errorf("rendering installed fork release notes: %w", err)
	}
	return metadata, nil
}

// Apply the installed announcement's size and visibility limits in both
// the release worker and the draft preview.
func acceptedReleaseNotesHTML(source []byte) (template.HTML, error) {
	if len(source) > forkReleaseNotesLimit || strings.TrimSpace(string(source)) == "" {
		return "", nil
	}
	rendered, err := renderReleaseNotesMarkdown(source)
	if err != nil {
		return "", err
	}
	if len(rendered) > forkReleaseNotesLimit || strings.TrimSpace(string(rendered)) == "" {
		return "", nil
	}
	return rendered, nil
}

func fetchInstalledForkReleaseDate(ctx context.Context, version string) (time.Time, error) {
	metadata, err := fetchInstalledForkReleaseMetadata(ctx, version, false)
	return metadata.PublishedAt, err
}

// The checker remains the sole writer. Retain verified installed-release
// metadata independently of transient latest-release failures.
func updateForkReleaseStatus(ctx context.Context, version string, cache *releaseStatusCache, announcements ...bool) {
	includeNotes := len(announcements) > 0 && announcements[0]
	previous := cache.get()
	publishedAt := previous.InstalledPublishedAt
	notesHTML := previous.InstalledNotesHTML

	if !includeNotes {
		notesHTML = ""
	}
	if publishedAt.IsZero() || (includeNotes && notesHTML == "") {
		metadata, err := fetchInstalledForkReleaseMetadata(ctx, version, includeNotes)
		if err != nil {
			slog.Warn("Failed to look up installed fork release metadata", "error", err)
		}
		if !metadata.PublishedAt.IsZero() {
			publishedAt = metadata.PublishedAt
			notesHTML = metadata.NotesHTML
		}
	}

	result, err := checkForkReleaseStatus(ctx, version)
	if err != nil {
		slog.Warn("Failed to check for fork release updates", "error", err)
	}
	result.InstalledPublishedAt = publishedAt
	result.InstalledNotesHTML = notesHTML
	cache.set(result)
}

func runForkReleaseStatusChecker(
	ctx context.Context,
	currentVersion string,
	cache *releaseStatusCache,
	announcements ...bool,
) {
	if currentVersion == "dev" {
		return
	}

	if _, ok := parseForkReleaseVersion(currentVersion); !ok {
		return
	}

	check := func() {
		updateForkReleaseStatus(ctx, currentVersion, cache, announcements...)
	}

	check()

	ticker := time.NewTicker(forkReleaseCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check()
		}
	}
}
