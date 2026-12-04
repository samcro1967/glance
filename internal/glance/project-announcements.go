package glance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	projectIndexURL       = "https://raw.githubusercontent.com/wiki/samcro1967/glance/Announcements.md"
	projectWikiURL        = "https://github.com/samcro1967/glance/wiki/"
	projectIndexBytes     = 128 * 1024
	projectIndexMaxRows   = 512
	projectTitleMaxRunes  = 240
	projectSlugMaxBytes   = 96
	projectDisplayMax     = 20
	projectPollInterval   = 6 * time.Hour
	projectStaleLimit     = 48 * time.Hour
	projectRequestTimeout = 10 * time.Second
)

var (
	projectSlug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	projectUTC  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?(Z|\+00:00)$`)
	projectLink = regexp.MustCompile(`^\[([^\[\]]+)\]\(([^()]+)\)$`)
	projectRule = regexp.MustCompile(`^:?-{3,}:?$`)
	projectETag = regexp.MustCompile(`^(W/)?"[!#-~]*"$`)
)

type projectAnnouncement struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Published time.Time `json:"published"`
	URL       string    `json:"url"`
	Audience  string    `json:"-"`
}

func validProjectSlug(id string) bool {
	return len(id) <= projectSlugMaxBytes && projectSlug.MatchString(id)
}

func projectTableCells(line string) []string {
	line = strings.TrimSpace(line)
	if len(line) < 2 || line[0] != '|' || line[len(line)-1] != '|' {
		return nil
	}
	cells := strings.Split(line[1:len(line)-1], "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

func parseProjectIndex(body []byte) ([]projectAnnouncement, error) {
	if len(body) > projectIndexBytes || !utf8.Valid(body) {
		return nil, errors.New("invalid announcement index size or encoding")
	}
	var rows []projectAnnouncement
	seen := make(map[string]bool)
	header, separator, finished := false, false, false
	for _, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") ||
			strings.Contains(trimmed, "<!--") || strings.Contains(trimmed, "-->") {
			return nil, errors.New("unsupported announcement index markup")
		}
		if !strings.Contains(line, "|") {
			if header && !separator {
				return nil, errors.New("missing announcement table separator")
			}
			if header && !finished && trimmed != "" {
				return nil, errors.New("malformed announcement row or missing blank line after table")
			}
			finished = header
			continue
		}
		cells := projectTableCells(line)
		if finished || len(cells) != 3 || strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			return nil, errors.New("malformed or ambiguous announcement table")
		}
		if !header {
			if !slices.Equal(cells, []string{"Published (UTC)", "Title", "Audience"}) {
				return nil, errors.New("unexpected announcement table heading")
			}
			header = true
			continue
		}
		if !separator {
			for _, cell := range cells {
				if !projectRule.MatchString(cell) {
					return nil, errors.New("invalid announcement table separator")
				}
			}
			separator = true
			continue
		}
		published, err := time.Parse(time.RFC3339Nano, cells[0])
		link := projectLink.FindStringSubmatch(cells[1])
		if err != nil || published.Year() < 1 || !projectUTC.MatchString(cells[0]) || len(link) != 3 ||
			!validProjectSlug(link[2]) || seen[link[2]] || len(rows) == projectIndexMaxRows {
			return nil, errors.New("invalid or duplicate announcement row")
		}
		title := link[1]
		if strings.TrimSpace(title) != title || strings.ContainsAny(title, "<>\\") ||
			utf8.RuneCountInString(title) > projectTitleMaxRunes ||
			strings.ContainsFunc(title, func(r rune) bool {
				return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
			}) {
			return nil, errors.New("invalid announcement title")
		}
		switch cells[2] {
		case "all", "stable", "dev":
		default:
			return nil, errors.New("invalid announcement audience")
		}
		seen[link[2]] = true
		rows = append(rows, projectAnnouncement{link[2], title, published.UTC(), projectWikiURL + link[2], cells[2]})
	}
	if !separator {
		return nil, errors.New("missing announcement table")
	}
	slices.SortFunc(rows, func(a, b projectAnnouncement) int {
		if byTime := b.Published.Compare(a.Published); byTime != 0 {
			return byTime
		}
		return strings.Compare(a.ID, b.ID)
	})
	return rows, nil
}

type projectAnnouncementCache struct {
	mu        sync.Mutex
	items     []projectAnnouncement
	etag      string
	validated time.Time
	next      time.Time
	failures  int
	attempted bool
}

type projectAnnouncementSnapshot struct {
	Status   string                `json:"status"`
	Items    []projectAnnouncement `json:"items"`
	Scope    string                `json:"scope"`
	Server   bool                  `json:"server"`
	MaxAgeMS int64                 `json:"maxAgeMs"`
}

func (c *projectAnnouncementCache) snapshot(version string, now time.Time) projectAnnouncementSnapshot {
	out := projectAnnouncementSnapshot{Status: "loading", Items: []projectAnnouncement{}}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.validated.IsZero() || !now.Before(c.validated.Add(projectStaleLimit)) {
		if c.attempted {
			out.Status = "unavailable"
		}
		return out
	}
	out.Status = "ready"
	out.MaxAgeMS = c.validated.Add(projectStaleLimit).Sub(now).Milliseconds()
	_, stable := parseForkReleaseVersion(version)
	for _, item := range c.items {
		if item.Audience == "all" || item.Audience == "stable" && stable || item.Audience == "dev" && version == "dev" {
			out.Items = append(out.Items, item)
			if len(out.Items) == projectDisplayMax {
				break
			}
		}
	}
	return out
}

func newProjectHTTPClient() *http.Client {
	client := *defaultHTTPClient
	client.Timeout = projectRequestTimeout
	client.CheckRedirect = stopHTTPRequestRedirect
	return &client
}

var projectAnnouncementClient requestDoer = newProjectHTTPClient()

func fetchProjectIndex(ctx context.Context, client requestDoer, etag string) ([]projectAnnouncement, string, bool, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, projectRequestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, projectIndexURL, nil)
	if err != nil {
		return nil, "", false, 0, err
	}
	// Suppress the HTTP client's default User-Agent as well as Glance's version.
	request.Header.Set("User-Agent", "")
	if etag != "" {
		request.Header.Set("If-None-Match", etag)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, "", false, 0, err
	}
	defer func() { _ = response.Body.Close() }()
	nextTag := response.Header.Get("ETag")
	switch response.StatusCode {
	case http.StatusNotModified:
		if etag == "" || nextTag != "" && strings.TrimPrefix(nextTag, "W/") != strings.TrimPrefix(etag, "W/") {
			return nil, "", false, 0, errors.New("unmatched announcement cache revalidation")
		}
		return nil, etag, true, 0, nil
	case http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(response.Body, projectIndexBytes+1))
		if err != nil {
			return nil, "", false, 0, err
		}
		items, err := parseProjectIndex(body)
		if len(nextTag) > 512 || !projectETag.MatchString(nextTag) {
			nextTag = ""
		}
		return items, nextTag, false, 0, err
	default:
		var retry time.Duration
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusServiceUnavailable ||
			response.StatusCode == http.StatusForbidden {
			value := response.Header.Get("Retry-After")
			if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds > 0 {
				retry = time.Duration(min(seconds, int64(projectPollInterval/time.Second))) * time.Second
			} else if date, err := http.ParseTime(value); err == nil {
				retry = min(time.Until(date), projectPollInterval)
			}
		}
		return nil, "", false, retry, fmt.Errorf("announcement index HTTP %d", response.StatusCode)
	}
}

func (c *projectAnnouncementCache) schedule(now time.Time) (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.next.IsZero() {
		c.next = now.Add(time.Duration(rand.Int64N(int64(5 * time.Second))))
	}
	due := c.next
	expired := false
	if !c.validated.IsZero() {
		expires := c.validated.Add(projectStaleLimit)
		if now.Before(expires) {
			if expires.Before(due) {
				due = expires
			}
		} else {
			c.items, c.etag, c.validated = nil, "", time.Time{}
			expired = true
		}
	}
	return due.Sub(now), expired
}

func (c *projectAnnouncementCache) refresh(ctx context.Context, client requestDoer) bool {
	c.mu.Lock()
	tag := c.etag
	c.mu.Unlock()
	items, nextTag, unchanged, retry, err := fetchProjectIndex(ctx, client, tag)
	if ctx.Err() != nil {
		return false
	}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	first := !c.attempted
	c.attempted = true
	if err != nil {
		c.failures = min(c.failures+1, 8)
		delay := max(min(time.Minute<<uint(c.failures-1), 2*time.Hour), retry)
		c.next = now.Add(delay + time.Duration(rand.Int64N(int64(delay/5))))
		if c.failures == 1 {
			slog.Warn("Project announcement index unavailable", "error", err)
		}
		return first
	}
	changed := c.validated.IsZero() || !now.Before(c.validated.Add(projectStaleLimit)) ||
		!unchanged && !slices.Equal(c.items, items)
	if !unchanged {
		c.items, c.etag = items, nextTag
	}
	c.validated = now
	c.failures = 0
	c.next = now.Add(projectPollInterval - 15*time.Minute + time.Duration(rand.Int64N(int64(30*time.Minute))))
	return changed
}

func (c *projectAnnouncementCache) run(ctx context.Context, client requestDoer, notify func()) {
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for ctx.Err() == nil {
		delay, expired := c.schedule(time.Now())
		if expired {
			notify()
		}
		if delay > 0 {
			timer.Reset(delay)
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			continue
		}
		if c.refresh(ctx, client) {
			notify()
		}
	}
}

func (a *application) projectAnnouncementsAllowed(session authenticatedSession) bool {
	return a.Config.Branding.ShowAnnouncements && session.Method != authMethodGuest
}

func (a *application) handleProjectAnnouncements(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.Config.Branding.ShowAnnouncements {
		http.NotFound(w, r)
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	session, ok := a.authorizeSession(w, r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if !a.projectAnnouncementsAllowed(session) {
		http.NotFound(w, r)
		return
	}
	data := a.projectAnnouncements.snapshot(a.Version, time.Now())
	data.Scope = personalStateIdentityKey(session.AuthorizationIdentity)
	data.Server = a.Config.Server.PersonalState.Enabled && sessionSupportsPersonalState(session)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}
