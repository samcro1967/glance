# Calendar

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Display an interactive monthly calendar. By default the widget works as a standalone calendar and does not make any network requests.

Optionally, one or more iCalendar (`.ics`) sources can be added to display events directly on the calendar. Sources can be remote HTTP/HTTPS URLs or local files. Events from all available sources are merged, and selecting a date shows the events for that day below the calendar.

Recurring events, recurrence dates and exclusions, recurrence overrides, cancellations, all-day events, multi-day events, and ICS timezones are supported.

## Quick start

```yaml
- type: calendar
  first-day-of-week: monday
```

## Add iCalendar sources

```yaml
- type: calendar
  first-day-of-week: monday
  sources:
    - url: https://example.com/calendar.ics
      title: Family
    - file: /config/calendars/maintenance.ics
      title: Maintenance
```

## Application calendar feeds

The Calendar can consume iCalendar feeds exposed by applications such as Radarr and Sonarr without requiring application-specific API integration:

```yaml
- type: calendar
  sources:
    - url: ${RADARR_ICS_URL}
      title: Movies
    - url: ${SONARR_ICS_URL}
      title: TV
```

## Preview

![Calendar widget displaying a monthly calendar with iCalendar events](../images/widgets/calendar.png)

**Mobile preview:**

![Calendar mobile preview](../images/widgets/mobile/calendar.png)

## Expanded view

A Calendar without sources also supports expansion and shows `No upcoming events.` It remains static and does not perform source fetches.


Use the expand control in the widget header to open an upcoming-event agenda derived from the Calendar's already loaded event range. Completed events are omitted, and upcoming entries include their time, title, location, source, and event link when available.

![Calendar expanded agenda](../images/widgets/calendar-expanded.png)

## Configuration

This widget also supports the [shared widget properties](../widgets.md#shared-properties).

| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `first-day-of-week` | string | no | `monday` |
| `collapse-after` | integer | no | `-1` |
| `sources` | array | no | — |
| `cache` | duration | no | `30m` with sources |
| `new-tab` | boolean | no | `true` |

### `first-day-of-week`
The day of the week that the calendar starts on. All week days are available as possible values.

### `collapse-after`
The number of events to show for the currently selected day before displaying a **Show more** control. The default is `-1`, which shows all events.

`collapse-after` participates in the widget-default hierarchy at the Calendar type and individual widget levels. An individual Calendar can use `-1` to disable collapsing even when a type-level default is configured.

### `sources`
An optional array of iCalendar sources. Each source must specify exactly one of `url`, `file`, or `file-profile`.

When `sources` is omitted, the Calendar retains its standalone behavior and does not perform background refreshes.

When sources are configured, Glance loads events for the Calendar's bounded navigation range. The Calendar can navigate up to 12 months before or after the current month, with the additional spillover dates needed to render complete calendar grids.

Remote sources are fetched over HTTP or HTTPS and use conditional requests when the server provides `ETag` or `Last-Modified` headers. Local file paths refer to files accessible to the Glance process. When running Glance in a container, local calendar files must therefore be mounted into the container.

Remote sources with different request headers or credentials keep separate conditional caches even when they use the same URL.

If one source fails while another succeeds, events from the successful sources remain available and the widget reports a degraded refresh. If all sources fail, previously fetched widget content is retained while the widget reports the refresh error.

Properties for each source:

| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `url` | string | conditional | — |
| `file` | string | conditional | — |
| `file-profile` | string | conditional | — |
| `title` | string | no | — |
| `timeout` | duration | no | — |
| `allow-insecure` | boolean | no | `false` |
| `headers` | key-value map | no | — |
| `basic-auth` | object | no | — |

#### `url`
The HTTP or HTTPS URL of a remote iCalendar source.

#### `file`
The path to a local iCalendar file.

#### `file-profile`
The label of an [approved ICS file](../configuration.md#approved-local-content-files) in the operator-configured file profile root on Linux.

#### `title`
An optional source label shown with events from this source.

#### `timeout`
For remote URL sources, the maximum time to wait for the HTTP request.

#### `allow-insecure`
For remote URL sources, whether to allow invalid/self-signed certificates.

#### `headers`
Optional HTTP headers sent when fetching a remote URL source.

#### `basic-auth`
Optional HTTP Basic Authentication credentials for a remote URL source. These HTTP properties do not affect local file sources.

### `cache`
The refresh interval used when iCalendar sources are configured. The default is `30m`.

`cache` participates in the normal widget-default hierarchy, so it can be configured globally, for the Calendar widget type, or on an individual Calendar. The most specific configured value wins.

A Calendar without sources remains a static widget and does not begin refreshing merely because a global or type-level cache value is configured.

### `new-tab`
Whether event links open in a new tab. The default is `true`.

`new-tab` participates in the normal widget-default hierarchy and can be configured globally, for the Calendar widget type, or on an individual Calendar.


## HTTP request timeout

Configure `timeout` on HTTP entries in `sources`, or inherit it from global/type defaults. The built-in default is 5s; explicit `0s` selects the central 5s baseline. The limit applies per HTTP request rather than to the complete refresh. See [HTTP request timeouts](../request-timeouts.md) for supported scopes, precedence, cache behavior, and exceptions.

---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#calendar)
