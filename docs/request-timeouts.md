# HTTP request timeouts

[Configuration](configuration.md) · [Widgets](widgets.md)

Widgets that perform server-side HTTP fetches support a bounded request timeout. This is a selected-widget capability, not a property of every widget. Calculator, Unit Converter, Astrology, and other local-only widgets do not need it. Browser-loaded iframes and external images are not governed by a server fetch timeout.

## Default and overrides

The centralized HTTP default is **5 seconds**. `timeout` accepts a non-negative integer followed by `s`, `m`, `h`, or `d`. An explicit `0s` selects the centralized bounded default; it never disables request deadlines. Invalid duration text is rejected.

Resolution proceeds from the built-in default to `widget-defaults.global.timeout`, then `widget-defaults.types.<type>.timeout`, then an explicit supported widget or source setting. Explicit source overrides win over inherited defaults. Layout containers do not pass their own type defaults to child widgets; each child resolves its own widget type.

```yaml
widget-defaults:
  global:
    timeout: 5s
  types:
    horoscope:
      timeout: 10s

pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: horoscope
            signs: [cancer]
            periods: [weekly]
            timeout: 15s
```

The weekly instance above allows 15 seconds per provider request. Another Horoscope instance without a local override inherits 10 seconds. Other supported types inherit 5 seconds.

The limit includes connection establishment, TLS, receiving response headers, and reading the response body. It applies separately to each HTTP request, not to the entire refresh, a batch, or a chain of fallback requests. Parent cancellation can end a non-shared request sooner. Shared cached requests retain their existing cancellation isolation: a caller can stop waiting without canceling work still useful to another caller. Different effective timeout policies use separate shared-cache identities; equal policies can still coalesce requests.

## Supported scopes

| Widget | Local timeout scope | Built-in HTTP default |
| --- | --- | --- |
| [animal-of-the-day](widgets/animal-of-the-day.md) | Widget instance | 5s |
| [arr](widgets/arr.md) | Widget instance | 5s |
| [astronomy](widgets/astronomy.md) | Widget instance; location lookup only | 5s |
| [change-detection](widgets/change-detection.md) | Widget instance | 5s |
| [custom-api](widgets/custom-api.md) | Primary request and individually configured subrequests | 5s |
| [dilbert](widgets/dilbert.md) | Widget instance | 15s |
| [dns-stats](widgets/dns-stats.md) | Widget instance | 5s |
| [docker-containers](widgets/docker-containers.md) | Widget instance | 5s |
| [environment](widgets/environment.md) | Widget instance | 5s |
| [extension](widgets/extension.md) | Widget instance | 5s |
| [hacker-news](widgets/hacker-news.md) | Widget instance | 5s |
| [horoscope](widgets/horoscope.md) | Widget instance | 5s |
| [latest-media](widgets/latest-media.md) | Widget instance | 5s |
| [lobsters](widgets/lobsters.md) | Widget instance | 5s |
| [markets](widgets/markets.md) | Widget instance | 5s |
| [media-history](widgets/media-history.md) | Widget instance | 5s |
| [nasa-apod](widgets/nasa-apod.md) | Widget instance | 5s |
| [now-playing](widgets/now-playing.md) | Widget instance | 5s |
| [on-this-day](widgets/on-this-day.md) | Widget instance | 5s |
| [prometheus](widgets/prometheus.md) | Widget instance | 5s |
| [quote-of-the-day](widgets/quote-of-the-day.md) | Widget instance | 5s |
| [releases](widgets/releases.md) | Widget instance | 5s |
| [repository](widgets/repository.md) | Widget instance | 5s |
| [search](widgets/search.md) | Widget instance; remote suggestions only | 5s |
| [seerr](widgets/seerr.md) | Widget instance | 5s |
| [torrenting](widgets/torrenting.md) | Widget instance | 5s |
| [trivia](widgets/trivia.md) | Widget instance | 5s |
| [twitch-channels](widgets/twitch-channels.md) | Widget instance | 5s |
| [twitch-top-games](widgets/twitch-top-games.md) | Widget instance | 5s |
| [videos](widgets/videos.md) | Widget instance | 5s |
| [weather](widgets/weather.md) | Widget instance | 5s |
| [word-of-the-day](widgets/word-of-the-day.md) | Widget instance | 5s |
| `stocks` | Alias of [Markets](widgets/markets.md), with its own type-default entry | 5s |
| [calendar](widgets/calendar.md) | HTTP entries in `sources`; global/type defaults flow to these entries | 5s |
| [ics-events](widgets/ics-events.md) | HTTP entries in `sources`; global/type defaults flow to these entries | 5s |
| [rss](widgets/rss.md) | entries in `feeds`; global/type defaults flow to these entries | 5s |
| [monitor](widgets/monitor.md) | entries in `sites`; global/type defaults flow to these entries | 5s |
| [server-stats](widgets/server-stats.md) | remote entries in `servers`; global/type defaults flow to these entries | 5s |

For Calendar, ICS Events, RSS, Monitor, and Server Stats, configure individual source/site/server entries or use global/type defaults. A top-level instance `timeout` is not their supported scope.

Custom API primary and subrequest timeouts are independent. Global/type defaults apply to each request lacking its own explicit value. A primary request override does not replace the type default for sibling subrequests. Explicit subrequest `0s` selects the centralized 5s baseline.

## Footer and Status Bar micro-widgets

The provider-backed micro-widgets in both containers reuse the request implementation and timeout defaults of their ordinary widget type. This covers Astronomy, Custom API, DNS Stats, Docker, Environment, Markets, Monitor, Now Playing, Releases, Repository, RSS, Server Stats, and Weather. The Docker micro-widget reads type defaults from `widget-defaults.types.docker-containers`.

Set `timeout` on the micro-widget's request, or on the appropriate entry in `sites`, `feeds`, or `servers` for Monitor, RSS, and Server Stats. The compact Custom API form supports its primary request only. A local Server Stats source performs no HTTP request.

## Exceptions and compatibility

- **Dilbert:** the built-in archive-request default remains 15s. Global, type, or instance settings can override it. An explicit instance `0s` selects the central 5s baseline. Archive retries remain separate requests.
- **Search:** the setting affects remote suggestions, retaining origin validation, redirect restrictions, and response-size limits. Local search is unaffected.
- **Astronomy:** a named `location` requires HTTP geocoding; explicit coordinates and timezone are calculated locally.
- **Monitor and remote Server Stats:** the built-in timeout changes from 3s to the central 5s. Longer configured limits no longer encounter a hidden five-second HTTP-client cap.
- **Resource proxy:** the shared image proxy keeps its independent central 5s HTTP limit and security policy. Widget refresh timeout settings do not change browser image loads or proxy-service settings. Server authentication/release-status/diagnostic HTTP requests are also separate from widget-default inheritance.

Timeout changes do not alter cache freshness schedules, authentication credentials, TLS validation, response-size restrictions, retry classification, or stale/partial-content handling. A longer deadline cannot guarantee provider availability or current content.

## Browser page-content delivery

Page content fetched by the Glance browser is independent of the server-side provider timeouts described above. The browser allows 30 seconds to receive response headers, 30 seconds without response-body progress, and a maximum of 180 seconds for the complete operation, including any retry. A response that continues delivering body data can therefore take longer than 30 seconds to complete.

Transport failures, including interrupted downloads, receive at most one retry after 500 milliseconds. HTTP errors and expired deadlines are not automatically retried. Incomplete HTML responses are never inserted. The browser first loads the page layout and then requests individual top-level widgets with at most four concurrent initial content requests, prioritizing slots in the visible viewport. Groups and other composite widgets retain their existing internal layout and are delivered together. Completed widgets become visible and interactive independently. Navigating away cancels outstanding initial requests. A layout failure exposes a page Retry button; a failed widget has its own Retry button without removing successful siblings. Authentication or stale-configuration failures reload through the normal access flow on manual retry. Existing server-side request settings, configuration editor availability checks and authenticated cache isolation are unchanged.

Dashboard layout and initial widget HTML requests use high browser fetch priority. Initial widget fragments and live widget replacements default images without explicit loading or fetch-priority hints to lazy loading and low priority, respectively. This reduces competition from offscreen and collapsed content while keeping image URLs and existing author-provided hints intact. Images remain available when their content becomes visible; the browser controls the exact scheduling. The legacy full-page content endpoint is unchanged.
