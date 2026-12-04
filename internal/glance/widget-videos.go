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
	"sync"
	"time"
)

const videosWidgetPlaylistPrefix = "playlist:"

var (
	videosWidgetTemplate             = mustParseTemplate("videos.html", "widget-base.html", "video-card-contents.html")
	videosWidgetGridTemplate         = mustParseTemplate("videos-grid.html", "widget-base.html", "video-card-contents.html")
	videosWidgetVerticalListTemplate = mustParseTemplate("videos-vertical-list.html", "widget-base.html")
	videosWidgetExpandedTemplate     = mustParseTemplate("videos-expanded.html", "video-card-contents.html")
)

type videosWidget struct {
	widgetBase        `yaml:",inline"`
	Timeout           durationField `yaml:"timeout"`
	Videos            videoList     `yaml:"-"`
	cachedVideoLists  sync.Map      `yaml:"-"`
	VideoUrlTemplate  string        `yaml:"video-url-template" editor-semantic:"video-link-template"`
	Style             string        `yaml:"style"`
	CollapseAfter     int           `yaml:"collapse-after"`
	CollapseAfterRows int           `yaml:"collapse-after-rows"`
	Channels          []string      `yaml:"channels"`
	Playlists         []string      `yaml:"playlists"`
	Limit             int           `yaml:"limit"`
	IncludeShorts     bool          `yaml:"include-shorts"`
}

func (w *videosWidget) initialize() error {
	w.withTitle("Videos").withCacheDuration(time.Hour)

	if w.Limit <= 0 {
		w.Limit = 25
	}

	if w.CollapseAfterRows == 0 || w.CollapseAfterRows < -1 {
		w.CollapseAfterRows = 4
	}

	if w.CollapseAfter == 0 || w.CollapseAfter < -1 {
		w.CollapseAfter = 7
	}

	// A bit cheeky, but from a user's perspective it makes more sense when channels and
	// playlists are separate things rather than specifying a list of channels and some of
	// them awkwardly have a "playlist:" prefix
	if len(w.Playlists) > 0 {
		initialLen := len(w.Channels)
		w.Channels = append(w.Channels, make([]string, len(w.Playlists))...)

		for i := range w.Playlists {
			w.Channels[initialLen+i] = videosWidgetPlaylistPrefix + w.Playlists[i]
		}
	}

	return nil
}

func (w *videosWidget) update(ctx context.Context) {
	videos, err := w.fetchYoutubeChannelUploads(
		ctx,
		w.Channels,
		w.VideoUrlTemplate,
		w.IncludeShorts,
	)

	if !w.canContinueUpdateAfterHandlingErr(err) {
		return
	}

	if len(videos) > w.Limit {
		videos = videos[:w.Limit]
	}

	resolvedVideos := append(videoList(nil), videos...)
	for i := range resolvedVideos {
		resolvedVideos[i].ThumbnailUrl = w.resolveResourceProxyImageURL(resolvedVideos[i].ThumbnailUrl)
	}

	w.Videos = resolvedVideos
}

func (w *videosWidget) Render() template.HTML {
	var template *template.Template

	switch w.Style {
	case "grid-cards":
		template = videosWidgetGridTemplate
	case "vertical-list":
		template = videosWidgetVerticalListTemplate
	default:
		template = videosWidgetTemplate
	}

	return w.renderTemplate(w, template)
}

func (w *videosWidget) RenderExpanded() template.HTML {
	return w.renderTemplate(w, videosWidgetExpandedTemplate)
}

type youtubeFeedResponseXml struct {
	Channel     string `xml:"author>name"`
	ChannelLink string `xml:"author>uri"`
	Videos      []struct {
		Title     string `xml:"title"`
		Published string `xml:"published"`
		Link      struct {
			Href string `xml:"href,attr"`
		} `xml:"link"`

		Group struct {
			Thumbnail struct {
				Url string `xml:"url,attr"`
			} `xml:"http://search.yahoo.com/mrss/ thumbnail"`
		} `xml:"http://search.yahoo.com/mrss/ group"`
	} `xml:"entry"`
}

func parseYoutubeFeedTime(t string) time.Time {
	parsedTime, err := time.Parse("2006-01-02T15:04:05-07:00", t)
	if err != nil {
		return time.Now()
	}

	return parsedTime
}

type video struct {
	ThumbnailUrl string
	Title        string
	Url          string
	Author       string
	AuthorUrl    string
	TimePosted   time.Time
}

type videoCardTemplateData struct {
	Video             video
	OpenLinksInNewTab bool
}

func videoCardTemplateDataFor(video video, openLinksInNewTab bool) videoCardTemplateData {
	return videoCardTemplateData{
		Video:             video,
		OpenLinksInNewTab: openLinksInNewTab,
	}
}

type videoList []video

func (v videoList) sortByNewest() videoList {
	sort.Slice(v, func(i, j int) bool {
		return v[i].TimePosted.After(v[j].TimePosted)
	})

	return v
}

func (w *videosWidget) fetchYoutubeChannelUploads(
	ctx context.Context,
	channelOrPlaylistIDs []string,
	videoUrlTemplate string,
	includeShorts bool,
) (videoList, error) {
	task := func(id string) (videoList, error) {
		if cached, ok := w.cachedVideoLists.Load(id); ok {
			entry := cached.(cachedEntry[videoList])
			if time.Since(entry.timestamp) < w.cacheDuration {
				return entry.value, nil
			}
		}

		list := make(videoList, 0, 15)

		var feedURL string
		if after, ok := strings.CutPrefix(id, videosWidgetPlaylistPrefix); ok {
			feedURL = "https://www.youtube.com/feeds/videos.xml?playlist_id=" + after
		} else if !includeShorts && strings.HasPrefix(id, "UC") {
			playlistId := strings.Replace(id, "UC", "UULF", 1)
			feedURL = "https://www.youtube.com/feeds/videos.xml?playlist_id=" + playlistId
		} else {
			feedURL = "https://www.youtube.com/feeds/videos.xml?channel_id=" + id
		}

		request, err := http.NewRequestWithContext(ctx, "GET", feedURL, nil)
		if err != nil {
			cached, ok := w.cachedVideoLists.Load(id)
			if ok {
				return cached.(cachedEntry[videoList]).value, fmt.Errorf(
					"creating YouTube feed request: %w",
					err,
				)
			}

			return list, fmt.Errorf("creating YouTube feed request: %w", err)
		}

		response, err := decodeXmlFromRequest[youtubeFeedResponseXml](newHTTPClient(w.Timeout, false), request)
		if err != nil && !includeShorts && strings.HasPrefix(id, "UC") {
			primaryErr := err
			uploadsPlaylistID := strings.Replace(id, "UC", "UU", 1)
			fallbackURL := "https://www.youtube.com/feeds/videos.xml?playlist_id=" + uploadsPlaylistID

			fallbackRequest, fallbackRequestErr := http.NewRequestWithContext(ctx, "GET", fallbackURL, nil)
			if fallbackRequestErr != nil {
				err = errors.Join(primaryErr, fallbackRequestErr)
			} else {
				response, err = decodeXmlFromRequest[youtubeFeedResponseXml](newHTTPClient(w.Timeout, false), fallbackRequest)
				if err != nil {
					err = errors.Join(primaryErr, err)
				}
			}
		}
		if err != nil && !includeShorts && strings.HasPrefix(id, "UC") && ctx.Err() == nil {
			playlistErr := err
			channelURL := "https://www.youtube.com/feeds/videos.xml?channel_id=" + id
			channelRequest, channelRequestErr := http.NewRequestWithContext(ctx, "GET", channelURL, nil)
			if channelRequestErr != nil {
				err = errors.Join(playlistErr, channelRequestErr)
			} else {
				// Channel feeds may contain Shorts when uploads playlists are unavailable.
				response, err = decodeXmlFromRequest[youtubeFeedResponseXml](newHTTPClient(w.Timeout, false), channelRequest)
				if err != nil {
					err = errors.Join(playlistErr, err)
				}
			}
		}

		if err != nil {
			cached, ok := w.cachedVideoLists.Load(id)
			if ok {
				return cached.(cachedEntry[videoList]).value, err
			}

			return list, err
		}

		for j := range response.Videos {
			v := &response.Videos[j]

			var videoUrl string
			if videoUrlTemplate == "" {
				videoUrl = v.Link.Href
			} else {
				parsedUrl, err := url.Parse(v.Link.Href)

				if err == nil {
					videoUrl = strings.ReplaceAll(videoUrlTemplate, "{VIDEO-ID}", parsedUrl.Query().Get("v"))
				} else {
					videoUrl = "#"
				}
			}

			list = append(list, video{
				ThumbnailUrl: v.Group.Thumbnail.Url,
				Title:        v.Title,
				Url:          videoUrl,
				Author:       response.Channel,
				AuthorUrl:    response.ChannelLink + "/videos",
				TimePosted:   parseYoutubeFeedTime(v.Published),
			})
		}

		w.cachedVideoLists.Store(id, cachedEntry[videoList]{value: list, timestamp: time.Now()})
		return list, nil
	}

	job := newJob(task, channelOrPlaylistIDs).withWorkers(30).withContext(ctx)
	lists, errs, err := workerPoolDo(job)
	if err != nil {
		return nil, fmt.Errorf("%w: fetching YouTube feeds: %w", errNoContent, err)
	}

	videos := make(videoList, 0, len(channelOrPlaylistIDs)*15)
	failed := 0
	var firstFailure error

	for i := range lists {
		if errs[i] != nil {
			failed++

			if firstFailure == nil {
				firstFailure = errs[i]
			}
		}

		// We still append the list even if it failed, because we may have a cached version of the list
		videos = append(videos, lists[i]...)
	}

	if len(videos) == 0 {
		return nil, contentFetchError(
			errNoContent,
			failed,
			len(channelOrPlaylistIDs),
			"YouTube feeds",
			firstFailure,
		)
	}

	videos.sortByNewest()

	if failed > 0 {
		return videos, contentFetchError(
			errPartialContent,
			failed,
			len(channelOrPlaylistIDs),
			"YouTube feeds",
			firstFailure,
		)
	}

	return videos, nil
}

func (widget *videosWidget) setDefaultLimit(value int) {
	widget.Limit = value
}

func (widget *videosWidget) setDefaultCollapseAfter(value int) {
	widget.CollapseAfter = value
}

func (widget *videosWidget) setDefaultCollapseAfterRows(value int) {
	widget.CollapseAfterRows = value
}

func (widget *videosWidget) setDefaultTimeout(value durationField) {
	widget.Timeout = value
}
