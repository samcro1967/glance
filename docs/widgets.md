# Widgets

> Browse the widgets available in Glance and jump directly to configuration, examples, and behavior for each one.

[Glance README](../README.md) · [Configuration](configuration.md) · [Shared properties](#shared-properties)

## Browse by category

[Layout & composition](#layout--composition) · [Feeds & content](#feeds--content) · [Search & custom content](#search-links--custom-content) · [Date, time & weather](#date-time--weather) · [Homelab & monitoring](#homelab--monitoring) · [Development & releases](#development--releases) · [Markets & streaming](#markets--streaming) · [Utilities](#utilities)

Widgets that fetch remote data may also support [HTTP request timeouts](request-timeouts.md). This capability applies only to the documented widget and source scopes.

## Shared properties

Every widget supports a common set of configuration properties in addition to its widget-specific options. Individual widget pages link back to this shared reference instead of duplicating it.

Some widgets also support [expanded widget views](expanded-views.md), which expose additional detail through the widget header without increasing the normal dashboard footprint.

| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `type` | string | yes | — |
| `title` | string | no | widget-defined |
| `icon` | string | no | — |
| `title-url` | string | no | widget-defined |
| `hide-header` | boolean | no | `false` |
| `cache` | duration | no | widget-defined |
| `cache-cron` | string | no | — |
| `css-class` | string | no | — |

### `type`
Used to specify the widget.

### `title`
The title of the widget. If left blank it will be defined by the widget.

### `icon`
An optional icon displayed immediately before the widget title. The value can be a direct image URL or an icon-library reference using the `si:`, `sh:`, `di:`, or `mdi:` prefixes documented in [Configuration: Icons](configuration.md#icons). Prefix the value with `auto-invert ` to automatically invert the icon for dark themes where supported.

The icon is shown only when the widget has a non-empty title. If `title-url` is configured, the icon and title share the same link. `hide-header: true` hides the icon together with the rest of the widget header. Group children display their title icons in the corresponding group tabs, while widgets inside a Stack use their normal widget headers.

`icon` also participates in [widget defaults](configuration.md#widget-defaults). An explicit empty value (`icon: ""`) suppresses an icon inherited from a global or type default.

### `title-url`
The URL to go to when clicking on the widget's title. If left blank it will be defined by the widget (if available).

### `hide-header`
When set to `true`, the widget's own header is hidden. For a titled standalone [Group](widgets/group.md), this hides its heading and leaves the child tabs visible.

> [!NOTE]
>
> If a widget fails to update, a red dot or circle is shown next to the title of that widget indicating that it is not working. You will not be able to see this if you hide the header.

### `cache`
How long to keep the fetched data in memory. The value is a string and must be a number followed by one of s, m, h, d. Examples:

```yaml
cache: 30s # 30 seconds
cache: 5m  # 5 minutes
cache: 2h  # 2 hours
cache: 1d  # 1 day
```

> [!NOTE]
>
> Caching depends on the widget. Calendar with iCalendar sources supports a configurable duration of 30 minutes by default. Calendar without sources is static. Weather, Environment, and Calendar Legacy use an hourly boundary schedule for duration configurations. Use `cache-cron` to change their widget schedule. Monitor and Markets shared resources respect a shorter configured widget cache interval. Cron-triggered checks request fresh data while equivalent in-flight requests can still be shared.

### `cache-cron`

Schedules supported widget refreshes at wall-clock times. Use a five-field cron expression or a descriptor such as `@hourly`. At a given configuration level, choose either `cache` or `cache-cron`. See [widget defaults](configuration.md#widget-defaults) for syntax and precedence.

Static content, including inline Markdown, HTML, and Calendar without sources, remains static with a configured or inherited `cache-cron`.

### `css-class`
Set custom CSS classes for the specific widget instance.


## Widget reference

### Layout & composition

| Widget | Purpose |
| --- | --- |
| [Group](widgets/group.md) | Combine multiple widgets into a group. |
| [Stack](widgets/stack.md) | Stack widgets within the same dashboard space. |
| [Status Bar](widgets/status-bar.md) | Display compact information in a scrolling or wrapped status bar. |
| [Split Column](widgets/split-column.md) | Divide dashboard space into additional column layouts. |

### Feeds & content

| Widget | Purpose |
| --- | --- |
| [Dilbert](widgets/dilbert.md) | Display a random or date-pinned archived Dilbert comic with click-to-enlarge viewing. |
| [Word of the Day](widgets/word-of-the-day.md) | Display Wiktionary’s curated daily word and definition. |
| [Quote of the Day](widgets/quote-of-the-day.md) | Display Wikiquote’s curated daily quote and author. |
| [Trivia](widgets/trivia.md) | Display a daily multiple-choice trivia question with answer reveal. |
| [On This Day](widgets/on-this-day.md) | Display curated historical events for today from Wikimedia. |
| [Animal of the Day](widgets/animal-of-the-day.md) | Discover a different licensed iNaturalist animal each day. |
| [NASA Astronomy Picture of the Day](widgets/nasa-apod.md) | Display NASA's daily astronomy image with explanation and attribution. |
| [RSS](widgets/rss.md) | Display RSS and Atom feeds. |
| [Videos](widgets/videos.md) | Display videos from configured channels and playlists. |
| [Hacker News](widgets/hacker-news.md) | Display Hacker News stories. |
| [Lobsters](widgets/lobsters.md) | Display stories from Lobsters. |
| [Reddit](widgets/reddit.md) | Display posts from Reddit. |

### Search, links & custom content

| Widget | Purpose |
| --- | --- |
| [Search](widgets/search.md) | Search the web and configured shortcuts. |
| [Bookmarks](widgets/bookmarks.md) | Organize frequently used links. |
| [Custom API](widgets/custom-api.md) | Fetch data from HTTP APIs and render compact or optional expanded custom content with templates, native presentation components, tables, and charts. |
| [Extension](widgets/extension.md) | Display content provided by Glance extensions. See also the [Extensions guide](extensions.md). |
| [iframe](widgets/iframe.md) | Embed another web page. |
| [Markdown](widgets/markdown.md) | Render Markdown content. |
| [HTML](widgets/html.md) | Render trusted HTML content. |

### Date, time & weather

| Widget | Purpose |
| --- | --- |
| [Weather](widgets/weather.md) | Display current weather, details, hourly conditions, and forecast information. |
| [Environment](widgets/environment.md) | Display air quality, UV, pollutant measurements, and optional pollen conditions and forecasts. |
| [Astronomy](widgets/astronomy.md) | Display local Sun, Moon, planet, bright-star, and upcoming sky-event information. |
| [Astrology](widgets/astrology.md) | Display current tropical-zodiac positions, retrogrades, major aspects, and upcoming astrological events. |
| [Horoscope](widgets/horoscope.md) | Display provider-backed daily, weekly, and monthly sun-sign horoscope readings. |
| [Calendar](widgets/calendar.md) | Display calendar events from configured sources. |
| [ICS Events](widgets/ics-events.md) | Display upcoming events from ICS sources. |
| [Calendar (legacy)](widgets/calendar-legacy.md) | Display the legacy calendar widget. |
| [Clock](widgets/clock.md) | Display clocks for configured time zones. |
| [Analog Clock](widgets/analog-clock.md) | Display time using an analog clock. |
| [Timer](widgets/timer.md) | Provide an interactive timer. |
| [Stopwatch](widgets/stopwatch.md) | Measure elapsed time and record laps. |

### Homelab & monitoring

| Widget | Purpose |
| --- | --- |
| [Monitor](widgets/monitor.md) | Monitor configured services and endpoints. |
| [Prometheus](widgets/prometheus.md) | Graph a PromQL range query from a Prometheus-compatible server. |
| [Docker Containers](widgets/docker-containers.md) | Display Docker container status. |
| [ARR](widgets/arr.md) | Display upcoming, recent, or missing media from Radarr, Sonarr, or Lidarr. |
| [Seerr](widgets/seerr.md) | Display discovery, requests, recently added media, or watchlist content from Seerr. |
| [Latest Media](widgets/latest-media.md) | Display newest library additions from Plex, Jellyfin, Emby, or Navidrome. |
| [Media History](widgets/media-history.md) | Display Plex playback history or Jellyfin/Emby recently played media. |
| [Now Playing](widgets/now-playing.md) | Display active playback sessions from Plex, Jellyfin, Emby, or Navidrome. |
| [Torrenting](widgets/torrenting.md) | Display qBittorrent download and seeding activity. |
| [DNS Stats](widgets/dns-stats.md) | Display DNS service statistics. |
| [Server Stats](widgets/server-stats.md) | Display local and remote server statistics. |
| [ChangeDetection.io](widgets/change-detection.md) | Display ChangeDetection.io watches. |

### Development & releases

| Widget | Purpose |
| --- | --- |
| [Repository](widgets/repository.md) | Display repository activity and statistics. |
| [Releases](widgets/releases.md) | Display releases from configured repositories. |

### Markets & streaming

| Widget | Purpose |
| --- | --- |
| [Markets](widgets/markets.md) | Display market prices and changes. |
| [Stocks](widgets/markets.md) | Display market prices and changes. |
| [Twitch Channels](widgets/twitch-channels.md) | Display configured Twitch channels. |
| [Twitch Top Games](widgets/twitch-top-games.md) | Display top games on Twitch. |

### Utilities

| Widget | Purpose |
| --- | --- |
| [Todo](widgets/todo.md) | Maintain a to-do list in the browser or in authenticated personal state. |
| [Unit Converter](widgets/unit-converter.md) | Convert between common units. |
| [Calculator](widgets/calculator.md) | Perform calculations directly in Glance. |
| [Minesweeper](widgets/minesweeper.md) | Play classic Minesweeper directly in Glance. |
| [Sudoku](widgets/sudoku.md) | Play locally generated Sudoku puzzles directly in Glance. |
| [2048](widgets/2048.md) | Play the classic 2048 sliding-tile game directly in Glance. |

---

[Glance README](../README.md) · [Configuration](configuration.md) · [Adding a widget](adding-a-widget.md) · [Back to top](#widgets)
