# About this fork

[Glance README](../README.md) · [Configuration](configuration.md) · [Widgets](widgets.md)

This repository is a maintained, substantially extended distribution of [Glance](https://github.com/glanceapp/glance) maintained by [samcro1967](https://github.com/samcro1967/glance).

It preserves the familiar Glance configuration model and user experience while extending the application across dashboard functionality, configuration and presentation, Custom API capabilities, refresh and runtime reliability, frontend architecture, provider and HTTP behavior, diagnostics and observability, regression protection, and controlled development and delivery.

Existing upstream Glance configurations are intended to remain compatible with this fork. Fork-specific configuration is additive unless explicitly documented otherwise, and existing built-in behavior is generally preserved when optional fork functionality is not configured.

The fork continues to track upstream Glance while intentionally minimizing **unnecessary** divergence. Its internal implementation and engineering infrastructure have evolved substantially where additional functionality, production reliability, maintainability, observability, or regression protection provide concrete benefit. Changes incorporated from existing upstream pull requests or other Glance-derived projects are identified below where applicable.

The result is intentionally still Glance rather than a separate incompatible application: configuration compatibility, recognizable behavior, upstream provenance, and continued upstream synchronization remain explicit project goals even where the underlying architecture and engineering practices now differ substantially.

**Fork module identity** — Uses `github.com/samcro1967/glance` as the Go module and build identity while retaining `github.com/glanceapp/glance` as the upstream project for attribution and ongoing upstream synchronization.

To configure a dashboard, start with the [configuration guide](configuration.md)
and [widget catalog](widgets.md). To grant someone access to review or edit
YAML through the browser, start with the
[configuration inspector](configuration.md#configuration-inspector).
Maintainers can jump to [development and validation](#development-and-ci-validation)
or [production safeguards](#production-deployment-safeguards).

## Versioning and releases

`make release-notes-preview` retrieves the latest published fork release or the exact tag supplied with `RELEASE_NOTES_TAG`. Pass `RELEASE_NOTES_FILE` instead to preview a local Markdown draft without a GitHub request. Both paths print a plain-text projection of the announcement's safe renderer.

**Release announcements and GitHub promotion** — Installed formal release notes use the existing release-status cache and safe Markdown renderer. Acknowledgments use the existing personal-state infrastructure. The independent `branding.show-whats-new` and `branding.show-github-star` options default to enabled; see [branding configuration](configuration.md#branding).

### Publishing project announcements

Maintainers can publish project notices through the public GitHub Wiki.
Wiki publication is independent of Glance PRs, images, releases and deployments.

Use the maintainer tooling from the Glance repository:

```sh
make announcement-new TITLE="Upcoming Glance Release"
# Edit the page using the printed GitHub Wiki editing URL.
make announcement-publish SLUG=2026-12-04-upcoming-glance-release
make announcement-list
make announcement-withdraw SLUG=2026-12-04-upcoming-glance-release
```

Use the actual slug printed by creation. Draft pages are public but are not
indexed or linked in the sidebar until publication. Replace the placeholder
body and retain the heading and return link. Publication defaults to `all`;
optionally pass `AUDIENCE=stable` or `AUDIENCE=dev`. Publication and withdrawal
update the index and sidebar in one Wiki commit. Withdrawal also deletes
the announcement page in that same commit. The tools use temporary
clones, existing Git authentication and the authenticated GitHub account's
private noreply address. They never force-push or change application branches.
After a successful push, the tools verify the remote Git revision and
public Wiki destinations, including the raw contents of changed files.
Public verification retries briefly to accommodate GitHub caching delays.
If verification remains incomplete, the Wiki commit may already be published;
inspect the public Wiki before retrying.

Repeated publication with the same audience and repeated withdrawal are
safe no-ops. Publication with a conflicting audience is rejected. Withdrawn
announcement identifiers cannot be published again; deleted pages remain
recoverable through Wiki Git history. Create a new announcement with a new
identifier when another notice is needed.

Quote command-line titles appropriately for the shell. The Makefile preserves
literal argument values without evaluating embedded Make expressions.

Manual publication and recovery remain available:

1. Create a Wiki page with a unique slug such as `2026-12-03-welcome`.
   Use ordinary Markdown for the body.
2. Open the intended public Wiki URL in a signed-out browser. Confirm it
   opens the individual page and retains the intended ASCII slug.
3. Add its UTC timestamp, title link and audience to the sole
   announcement table in `Announcements.md`.
4. Optionally link the new page under Announcements in `_Sidebar.md`.
   Sidebar and Home changes are for Wiki readers.

```markdown
# Project Announcements

Official announcements and important notices from the Glance fork maintainer.

| Published (UTC) | Title | Audience |
| --- | --- | --- |
| 2026-12-03T22:00:00Z | [Welcome to Project Announcements](2026-12-03-welcome) | all |
```

Use RFC 3339 UTC timestamps with `Z`. Use `all` for all builds, `stable` for
formal fork releases, and `dev` for published or locally built development
images. The relative slug [identifies the announcement](https://github.com/samcro1967/glance/wiki/Announcements)
permanently. Editing the title or body keeps existing read acknowledgments.
For manual withdrawal, remove the row, its sidebar link and its Wiki page.
Keep the table heading and separator even when all rows have been removed.
Deleted pages remain recoverable through Wiki Git history. Never reuse a
slug for a different announcement.

Type date-based slugs as plain lowercase ASCII letters, digits and ASCII
hyphens (U+002D). The Wiki editor previously retained Unicode hyphens
(U+2010), making the intended ASCII URL redirect to Home and the raw file
return 404. If this happens, rename the page through the Wiki's own Git
repository to the exact ASCII filename, check its public destination,
then correct the index and optional sidebar links. Keep GitHub email
privacy enabled. If Git requires an identity for that Wiki commit, use
your GitHub-provided noreply address for the Wiki repository or single
commit rather than changing global Git configuration.

Fork releases preserve the latest incorporated upstream Glance release version and append a fork-specific release revision.

Release tags use the following format:

`v<upstream-version>-samcro1967.r<revision>`

For example:

`v0.8.5-samcro1967.r001`

`v0.8.5-samcro1967.r002`

The three-digit fork revision identifies formal releases of this fork against the same upstream release line. It is not a commit count. The revision begins at `001` for the first fork release associated with an upstream release and increments for subsequent fork releases.

When a newer upstream Glance release is incorporated, the fork revision resets to `001`. For example, after incorporating upstream `v0.8.6`, the first corresponding fork release would be `v0.8.6-samcro1967.r001`.

The upstream version component represents the latest formal upstream release incorporated by the fork. The fork may also incorporate commits from upstream `main` made after that release. Therefore, each fork release records both the upstream release version and the exact upstream baseline commit for reproducibility.

The Git tag is the authoritative release version. Source builds default to the development version `dev`, while the formal release process injects the exact Git release tag into the Glance binary at build time. This avoids maintaining a separate version file that could drift from Git release history.

Formal releases are created only from a clean, synchronized `main` branch after repository validation. Repository Makefile targets derive and validate the next fork release version before creating and pushing the release tag. Pushing the release tag invokes the repository's existing GitHub Actions and GoReleaser release workflow.

Development changes first integrate through the protected `dev` branch. After validation, `dev` is promoted to the protected `main` branch through a pull request. Merging into `main` does not itself create a release or update the `latest` container image. A formal release is created explicitly from `main` with the repository release tooling.

Because the fork identifier follows the hyphen in the tag, fork releases are prerelease versions of the corresponding upstream version under Semantic Versioning precedence rules. Within this fork, these tags nevertheless represent formal fork releases rather than development or test builds.

## Changes from upstream

The fork's differences from upstream span both user-visible functionality and underlying architecture. They are grouped here by responsibility so the major areas of divergence remain understandable while preserving provenance and implementation detail.

### Dashboard, layout, and widgets

- **Configuration inspector and editor** — Adds an opt-in workspace for authorized readers and writers. The editor opens from the selected dashboard page and derives supported controls from Glance's YAML configuration definitions. Writers can stage eligible settings and supported widget actions, confirm shared-page impact, and apply changes through Glance's existing validation and recovery transaction. Page-context editing and a widget type picker were inspired by [Dynacat](https://github.com/Panonim/dynacat). See [Configuration inspector](configuration.md#configuration-inspector).

- **Server Stats compact header visibility** — Adds optional per-server `hide-compact-header: true` to suppress the server name and status/uptime header in the compact view while preserving CPU, RAM, and disk metrics and the expanded view. Defaults to the existing visible-header presentation. Inspired by [Dynacat issue #215](https://github.com/Mayurifag/dynacat/issues/215) from [@Mayurifag](https://github.com/Mayurifag). See [Server Stats](widgets/server-stats.md).

- **Horizontal Bookmarks layout** — Adds optional `style: horizontal` with wrapping links while preserving bookmark groups, icons, descriptions, configured colors, and link-target behavior. Existing list and `grid-cards` presentations remain available. See [Bookmarks](widgets/bookmarks.md).
- **Optional Group headings** — Allows standalone groups to display a configured title through the shared widget header. Untitled groups retain their headerless presentation, and parent containers continue to suppress nested headers to avoid duplicate titles.
- **Footer release status** — Shows the running fork version and either `Latest` or an `Update available` release link after a successful version comparison. The version exposes a hover- and keyboard-accessible tooltip reading `Released <Month> <day>, <year>` using the installed tag's GitHub publication timestamp converted to its UTC calendar date, without a timezone suffix or additional visible footer text. That exact-tag date is cached after a successful lookup; missing or invalid dates omit the tooltip and are retried on the existing six-hour cycle. A date-lookup failure does not disable update checking, and a later update-check failure retains a confirmed installed date. Eligible formal builds check at startup and every six hours; development builds show their source revision, and hidden or custom footers do not start the checker. Failed update checks leave status unknown without affecting dashboard operation.

- **Releases widget tag monitoring** — Adds opt-in per-repository `use-tags: true` for GitHub and GitLab repositories that publish tags without formal releases, adapting upstream [PR #1123](https://github.com/glanceapp/glance/pull/1123) by [@officialasishkumar](https://github.com/officialasishkumar), addressing [issue #572](https://github.com/glanceapp/glance/issues/572). Preserves the fork’s GitLab `base-url`, provider authentication, cancellation, timeout, caching, and existing release defaults. See [Releases](widgets/releases.md).

- **Search query retention** — Adds optional `clear-on-search: false` to retain the submitted query and active bang after successful navigation. Preserves the default clearing behavior, keyboard shortcuts, suggestions, history, destination validation, and tab controls. Adapted from upstream [PR #1150](https://github.com/glanceapp/glance/pull/1150) by [@Karen0758](https://github.com/Karen0758), addressing [issue #1133](https://github.com/glanceapp/glance/issues/1133). See [Search](widgets/search.md#clear-on-search).

- **RSS feed sorting** — Adds chronological, rarity-weighted, and explicit per-feed tier ordering while preserving the default chronological and `preserve-order` behavior. Adapted from upstream [PR #1094](https://github.com/glanceapp/glance/pull/1094) by [@JustMaris](https://github.com/JustMaris), addressing [issue #1093](https://github.com/glanceapp/glance/issues/1093).
- **RSS article filtering** — Adds optional widget-level and per-feed `include` and `exclude` lists for case-insensitive literal words and phrases matched against article titles, descriptions, content, and categories. Exclusions take precedence, both configured include levels must be satisfied, and filtering occurs before article limits and aggregate sorting. Existing behavior is preserved when filters are omitted. Addresses the common RSS filtering use case requested in upstream [issue #191](https://github.com/glanceapp/glance/issues/191) by [@Chrissi2812](https://github.com/Chrissi2812) and the RSS portion of [issue #432](https://github.com/glanceapp/glance/issues/432) by [@rfinley](https://github.com/rfinley). Arbitrary XML-field selection, regular expressions, and video filtering are not included. See [RSS article filtering](widgets/rss.md#article-filtering-include-and-exclude).

- **Stack widget** — Adds the `stack` widget from upstream [PR #765](https://github.com/glanceapp/glance/pull/765), allowing multiple widgets to be stacked vertically and treated as a single widget.
- **Analog clock widget** — Adds an `analog-clock` widget based on upstream [PR #747](https://github.com/glanceapp/glance/pull/747), providing a theme-aware clock with a fixed 12-hour dial, optional date and AM/PM indicators, configurable numerical dial markers, and additional clocks for configured timezones. The analog widget does not accept `hour-format`; the digital Clock supports `hour-format: 24h`.
- **Nested groups** — Allows `group` widgets to contain other `group` widgets, enabling multiple levels of tabbed navigation.
- **Optional page tab degraded status propagation** — Adds the page-level `propagate-degraded-status` setting and visual configuration editor support. Aggregates critical and degraded states across nested widgets and page regions, highlights affected desktop and mobile navigation tabs, and automatically clears recovered states. Reuses authorized server-sent events and existing widget refresh results without extra provider requests or hidden-page rendering.

- **Critical widget status and group propagation** — Adds a shared critical presentation state for widgets with current operational failures, initially used by Docker Containers and Monitor. Critical widgets use the shared negative-state header treatment, and a critical widget inside a `group` marks its tab and containing group as critical even when another tab is selected. Nested groups propagate critical state outward recursively, while recovery automatically clears the presentation without acknowledgement or additional configuration.
- **Timer widget** — Adds a `timer` widget for creating countdowns to specific dates and times. Timers can be added, edited, deleted, and reordered directly in the widget and update automatically in the browser as their target times approach or pass. Storage is browser-local by default; optional authenticated personal state stores timer lists on the server using the same widget IDs.
- **Stopwatch widget** — Adds a browser-local `stopwatch` widget for measuring elapsed time without requiring a backend refresh or external service. The stopwatch supports start, pause, reset, and lap recording, uses monotonic browser timing to avoid wall-clock adjustments affecting elapsed time, and participates in the standard frontend initialization and cleanup lifecycle so active animation work is released when widget content is replaced or removed.
- **ICS Events widget** — Adds a native `ics-events` widget for displaying events from iCalendar (ICS) feeds. The widget fetches and parses calendar data server-side, supports configurable date ranges and event limits, handles recurring events and timezone-aware dates, and participates in the standard Glance caching, refresh, recovery, and live-update lifecycle.
- **Calendar ICS sources** — Extends the native `calendar` widget with optional generic iCalendar (ICS) sources, directly addressing the calendar use case requested in upstream [issue #90](https://github.com/glanceapp/glance/issues/90) without coupling Glance to Radarr, Sonarr, or another application-specific API. Multiple URL or file sources can be combined, with server-side handling of recurring events, cancellations, overrides, all-day and timed events, timezones, conditional HTTP caching, partial-source failures, and the standard Glance refresh, recovery, and live-update lifecycle. Calendar months remain browser-local and immediately navigable across a bounded 25-month range, while dates display event counts and selectable days expose event details including time, title, source, location, and links. Source HTTP configuration participates in hierarchical widget defaults, and source URLs, authentication data, and other feed credentials are not exposed in the browser event payload. Applications such as Radarr and Sonarr can therefore be used through their existing ICS feeds while the Calendar integration itself remains provider-independent. Upstream [issue #95](https://github.com/glanceapp/glance/issues/95) is related *Arr integration work but concerns recent releases/grabs rather than calendar events and is not implemented by this feature.
- **Markdown widget** — Adds a native `markdown` widget for rendering configured Markdown content using Glance styling. Markdown is rendered server-side with HTML sanitization and supports standard Markdown formatting without requiring an external service or Custom API endpoint.
- **Unit Converter widget** — Adds a native `unit-converter` widget for performing unit conversions directly in the browser without requiring an external service or network request. The widget provides 35 conversion categories and 379 units spanning common measurement, scientific, digital-information, electrical, and fuel-economy conversions. Category and unit selections update the result immediately as the input value changes. Conversion definitions are embedded with Glance and use scale, affine, and reciprocal transforms to support standard linear conversions, temperature conversions, and fuel-economy conversions while remaining fully self-contained.
- **Calculator widget** — Adds a native `calculator` widget for performing calculations directly in the browser without requiring an external service or network request. The calculator provides standard arithmetic operations, percentage, reciprocal, square, square root, exponent, nth-root, parentheses, sign change, clear-entry, clear, and backspace controls, with operator precedence and keyboard input support.
- **Minesweeper widget** — Adds a native `minesweeper` widget with classic beginner, intermediate, and expert boards, first-click safety, flagging, chording, timer and mine counters, keyboard controls, and touch-friendly long-press flagging. Gameplay is entirely browser-local and requires no external service or network request.
- **Sudoku widget** — Adds a native `sudoku` widget with locally generated standard 9 x 9 puzzles, easy, medium, and hard difficulty levels, unique-solution generation, keyboard and touch input, incorrect-entry feedback and related-cell highlighting, and an elapsed timer. Gameplay is entirely browser-local and requires no external service or network request.
- **2048 widget** — Adds a native `2048` widget implementing the classic 4 x 4 sliding-tile game with keyboard and touch controls, score tracking, win/continue behavior, and game-over detection. Gameplay is entirely browser-local and requires no external service or network request.
- **Astrology widget** — Adds a native `astrology` widget built on the shared local ephemeris foundation, presenting tropical-zodiac Sun, Moon, and planet positions, retrograde state, major aspects, sign ingresses, and upcoming planetary stations without a remote astrology API.
- **Astronomy widget** — Adds a native `astronomy` widget for locally calculated Sun, Moon, planet, bright-star, eclipse, meteor-shower, and upcoming sky-event information. Location names reuse Glance's cached Open-Meteo place resolution; explicit coordinates and timezone are also supported for network-independent operation. Celestial calculations use the Apache-2.0 `starainrt/astro` Go library and refresh on the normal widget lifecycle without an astronomy API key.
- **Horoscope widget** — Adds a native `horoscope` widget for provider-backed daily, weekly, and monthly sun-sign readings. Signs are selected explicitly rather than derived from birth data, `free-horoscope-api` is the default keyless provider, and a calendar-aware daily default schedule avoids unnecessary refreshes while preserving the standard Glance stale/retry/live-update lifecycle.
- **Dilbert widget** — Adds a native `dilbert` widget that retrieves archived Dilbert strip pages from the Internet Archive Wayback Machine, validates the requested comic date, extracts the rendered archived comic image with bounded fallback across unavailable captures, and participates in the standard Glance caching, cancellation, stale/degraded, and HTTP failure-classification lifecycle. The zero-configuration default selects a random comic from the supported 1989-04-16 through 2023-03-12 archive range, while an optional date can pin a specific strip. Comic images scale to the widget and use a shared click-to-enlarge viewer that is initialized and cleaned up through the normal live-widget frontend lifecycle.
- **Quote of the Day widget** — Adds a native `quote-of-the-day` widget backed by Wikiquote's curated daily selection through the official MediaWiki API. The widget extracts quote and author text from current and legacy Quote of the Day templates without rendering provider HTML directly, preserves meaningful line breaks, links to Wikiquote, and participates in the standard Glance caching, refresh, cancellation, degraded-state, and live-update lifecycle.
- **Word of the Day widget** — Adds a native `word-of-the-day` widget backed by Wiktionary's official Word of the Day feed. The widget selects the current day's entry with newest-entry fallback, extracts the featured word and definition without rendering provider HTML directly, links to the corresponding Wiktionary entry, and participates in the standard Glance caching, refresh, cancellation, degraded-state, and live-update lifecycle.
- **Trivia widget** — Adds a native `trivia` widget backed by the keyless Open Trivia DB service. The widget presents a multiple-choice question with category and difficulty metadata, decodes provider HTML entities, randomizes answer placement, and reveals correct and incorrect answers interactively in the browser while participating in the standard Glance caching, refresh, cancellation, degraded-state, and live-update lifecycle.
- **On This Day widget** — Adds a native `on-this-day` widget backed by Wikimedia's On This Day feed. The widget presents notable events for the current calendar date with configurable result limits, article links, and available imagery, while remote images use Glance's resource handling and the widget participates in the standard caching, refresh, cancellation, degraded-state, and live-update lifecycle.
- **Animal of the Day widget** — Adds a native `animal-of-the-day` widget backed by iNaturalist. The widget makes a deterministic daily selection across supported animal groups and presents the common and scientific names, taxonomy, observation count, conservation information when available, and appropriately licensed provider photography with attribution. Remote artwork uses Glance's resource handling, and the widget participates in the standard caching, refresh, cancellation, degraded-state, and live-update lifecycle.
- **NASA Astronomy Picture of the Day widget** — Adds a native `nasa-apod` widget backed by NASA Science's Astronomy Picture of the Day feed. The widget presents image APOD entries with the NASA permalink, available credit and copyright attribution, plain-text explanation, and the shared click-to-enlarge image viewer. Provider HTML is normalized rather than rendered as trusted markup, remote imagery uses Glance's resource handling, and the widget participates in the standard caching, refresh, cancellation, degraded-state, and live-update lifecycle. Non-image APOD entries retain an explicit no-image presentation rather than embedding provider-specific media.
- **Named dashboards** — Allows configured pages to be organized into multiple independently addressable dashboards with dashboard-specific navigation.
- **Medium page columns** — Adds a `medium` page column size for proportional desktop layouts. Three `medium` columns create an equal three-column layout, while `medium` + `full` creates an approximately one-third/two-thirds layout and can be reversed as `full` + `medium`. Existing `small` and `full` layouts remain unchanged, and medium columns use the standard one-column-at-a-time navigation on mobile.
- **Fixed desktop navigation** — Keeps the global desktop page navigation fixed to the top of the viewport while scrolling, independent of page length and surrounding layout. Dedicated document-flow spacing prevents page content from being obscured beneath the fixed navigation, while the configured header appearance and existing mobile navigation behavior are preserved.
- **Bottom widgets** — Adds a `bottom-widgets` page section that mirrors `head-widgets`, allowing standard Glance widgets to span the full page width below the configured columns. Bottom widgets participate in the same initialization, provider setup, refresh, caching, and recovery lifecycle as widgets elsewhere on the page. Existing configurations without `bottom-widgets` remain unchanged.
- **Footer micro-widgets** — Adds compact, position-aware micro-widgets to the left and right sides of the standard Glance footer without occupying page columns. Footer and Status Bar consume one shared registry containing Bookmark, Clock, Custom API, Docker, Link, Markets, Monitor, RSS, Weather, Environment, Astronomy, Astrology, Server Stats, DNS Stats, Repository, Releases, and Now Playing; registering a micro type makes it eligible in both containers. Native-backed micros reuse their canonical widget configuration, data, refresh, recovery, defaults, and resource behavior, while Bookmark, Clock, and Link remain lightweight local presentation. Each footer side supports independently ordered positions with a configurable per-side limit, and the footer micro-widget layer is hidden on narrower layouts and whenever the standard footer is disabled. See [Footer micro-widgets](configuration.md#footer-micro-widgets) for each type's configuration.
- **Status Bar widget** — Adds a compact full-width `status-bar` widget that consumes the same micro-widget registry as the footer in either a continuously scrolling `ticker` or static wrapping `wrap` layout. All registered micro types are available in both containers. Ticker mode supports `slow`, `normal`, and `fast` speed settings with width-normalized scrolling so Status Bars with different amounts of content move at a consistent visual rate. Hover and keyboard focus pause scrolling, while mouse-activated links release focus so returning from a newly opened tab does not leave the ticker paused. Status Bar links use the inherited `new-tab` policy, which defaults to opening a new tab; the bar owns link policy for compact Markets, RSS, and Custom API links. Status bars can be placed only directly in `head-widgets` or `bottom-widgets`; supported child widgets retain their normal configuration, provider fetching, caching, refresh, recovery, and error behavior while using dedicated compact renderers. Equivalent underlying resource requests are shared where applicable.
- **Incomplete Weather forecast presentation** — Preserves available Open-Meteo weather content while displaying unavailable sunrise or sunset times as an em dash, suppressing misleading daylight indicators, and omitting incomplete hourly graphs. Adds regression coverage for missing and zero-valued solar timestamps, incomplete hourly series, normal forecasts, and compact and expanded rendering in both time formats. Inspired by upstream [PR #1208](https://github.com/glanceapp/glance/pull/1208) by [@ruiyan15](https://github.com/ruiyan15), while retaining the fork’s existing partial-forecast handling. See [Weather](widgets/weather.md).

- **Expanded Weather widget** — Extends the native Weather widget with a comprehensive Open-Meteo dataset covering current conditions, compact weather details, the existing hourly temperature and precipitation visualization, and a fixed 7-day forecast. Current conditions, details, hourly data, and forecast sections can each be independently shown or hidden with `show-current`, `show-details`, `show-hourly`, and `show-forecast`, with all four enabled by default. Weather details include high and low temperatures, humidity, precipitation probability, wind, UV index, visibility, pressure, sunrise, and sunset, with metric and imperial presentation and configured 12-hour or 24-hour time formatting. Equivalent Weather requests continue to share provider resources independently of presentation settings, preserving existing caching behavior and Status Bar integration.
- **Environment widget** — Adds a native `environment` widget for outdoor air quality, UV exposure, pollutant measurements, and optional airborne allergen information. Open-Meteo supplies US and European AQI and available pollutant concentrations. Selectable `pollen-provider` defaults to AtmoSpore for location-based pollen forecasts when a key is configured; explicit `st-louis-county` selection provides keyless regional pollen and mold observations. Observation history and forecast timelines remain distinct, with report dates, source attribution, and earlier-report notices. Nonzero allergens are ordered by provider risk, concentration, then name; confirmed zero category and species rows are hidden, while missing and unsupported data remain explicit. Mold uses spores/m³ rather than pollen units, and overlapping AtmoSpore species and family entries are not added into invented category totals. Provider failures preserve previously fetched data independently, and provider caches expire across source-local midnight. Compact, expanded, and micro presentations retain the source and date appropriate to their layout. See [Environment](widgets/environment.md). Missing current air-quality measurements remain unavailable rather than becoming zero/Good values.
- **Expandable widget views** — Adds a shared expanded-view capability across weather, environment, astronomy, calendar, markets, media, homelab, development, Videos, and game widgets. Supported native widget types expose the capability automatically; Custom API enables it only when `expanded-template` is configured. The header action opens a responsive Glance dialog and loads the widget's expanded presentation through the authenticated widget-content API without introducing a separate provider-fetch lifecycle. Grouped children retain their own expand controls and routing. Dialogs use shared frontend initialization, diagnostics, cancellation, cleanup, and desktop/mobile behavior; live replacement closes an open view. Native data tables reuse shared sorting, filtering, responsive layout, and per-widget temporary table-state restoration when a dialog is reopened. Custom API normal and expanded templates render from the same acquired primary/subrequest snapshot and are published together. See [Expanded widget views](expanded-views.md) and [Custom API expanded templates](widgets/custom-api.md#expanded-template). A source-free Calendar expands to a safe empty agenda without starting source fetches.
- **Themed page-not-found response** — Addresses upstream [issue #1062](https://github.com/glanceapp/glance/issues/1062) by replacing the plain-text response for unknown page URLs with a themed Glance 404 page that preserves HTTP 404 semantics and provides links to the configured pages available in the current dashboard. Dashboard paths and configured base URLs are preserved, while API page-content requests continue to return a plain HTTP 404.

- **Brave Search preset** — Adds Brave Search to the native Search widget's built-in provider presets while preserving custom search-engine URLs and existing query handling. Adapted from [`kirolos/glance` commit `7b846b49`](https://github.com/kirolos/glance/commit/7b846b49).
- **Clickable Video thumbnails** — Makes Video widget thumbnails navigate to the same video as the title across card, grid, and vertical-list presentations while honoring the existing new-tab policy. Adapted from [`grayespinoza/glance` commit `23efccdf`](https://github.com/grayespinoza/glance/commit/23efccdf).
- **Monitor custom HTTP Host headers** — Extends existing per-site headers with case-insensitive `Host` overrides for virtual-host routing. Adapts the Host-specific behavior from upstream [PR #1126](https://github.com/glanceapp/glance/pull/1126) by [@the-operator-lp](https://github.com/the-operator-lp), addressing [issue #1125](https://github.com/glanceapp/glance/issues/1125). Preserves existing defaults, cache identity, and cross-origin redirect protection. See [Monitor](widgets/monitor.md).
- **Monitor failure destination consistency** — Uses the configured `error-url` whenever the existing Monitor status classification identifies a failed site, including HTTP error responses and transport failures. Accepted alternate HTTP status codes retain the normal destination, and recovery automatically restores the normal link. Standard, compact, grid-card, expanded, footer and Status Bar Monitor presentations share this behavior. Addresses upstream [issue #1169](https://github.com/glanceapp/glance/issues/1169) and adapts the behavior proposed in [PR #1174](https://github.com/glanceapp/glance/pull/1174) by [@1RB](https://github.com/1RB). See [Monitor](widgets/monitor.md).
- **Monitor site descriptions** — Adds optional per-site descriptive text to the standard Monitor presentation with bounded single-line rendering; compact Monitor presentation remains unchanged. Adapted from [`kirolos/glance` commit `5e01e5d`](https://github.com/kirolos/glance/commit/5e01e5d).
- **Self-hosted Releases providers** — Adds validated per-repository `base-url` support for GitLab and Codeberg-compatible Releases sources while preserving the public provider defaults and existing GitHub/Docker Hub behavior. Redesigned from [`kirolos-esmat/glance` commit `529f789b`](https://github.com/kirolos-esmat/glance/commit/529f789b398a481ba445ef50550e87657c7ddd6f).
- **Blocky DNS Stats provider** — Extends the native DNS Stats provider abstraction with Blocky Prometheus-metrics support while reusing Glance HTTP timeout, TLS, cancellation, status-error, and stale/degraded handling. Hardened from [`kirolos-esmat/glance` commit `c6dd5d7c`](https://github.com/kirolos-esmat/glance/commit/c6dd5d7c69202b0b5ea9097872d1a59547e3e7a6).
- **Control D DNS Stats provider** — Extends DNS Stats with Control D reporting data, guarded zero-value calculations, bounded responses, cancellation, and existing HTTP failure semantics without the source implementation’s debug output. Hardened from [`kirolos-esmat/glance` commit `c1f49443`](https://github.com/kirolos-esmat/glance/commit/c1f49443bae109681c68789f6326c894d9415cc0).
- **Prometheus widget** — Adds a native PromQL range-query graph with units, scale/time labels, request headers, hover values, configurable range/step, shared timeout/TLS behavior, and deterministic single-series enforcement. Adapted and hardened from [`chand1012/glance` commit `21f10cdc`](https://github.com/chand1012/glance/commit/21f10cdcd9d16e964f23e2d5bfd66f6adc8f87ab) and hover-tooltip follow-up [`a1d0dfce`](https://github.com/chand1012/glance/commit/a1d0dfce35492267affa4a83618996855a364a76).
- **Torrenting widget** — Adds a native `torrenting` widget for qBittorrent, with API-key or session authentication, normalized torrent state, progress and ETA presentation, filtering, collapse controls, and Glance shared HTTP, cancellation, stale/degraded, and error-classification behavior. The initial provider adapter targets qBittorrent while keeping provider-specific authentication and response semantics isolated from the normalized widget model.
- **ARR widget** — Adds a native `arr` widget with isolated Radarr/Sonarr/Lidarr adapters, normalized upcoming/recent/missing presentation, API-key authentication kept server-side, shared HTTP cancellation/error semantics, and resource-proxied artwork. Radarr and Sonarr use API v3; Lidarr uses API v1.
- **Seerr widget** — Adds a native `seerr` widget for discovery, upcoming media, requests, recently added media, and watchlist views using Seerr API v1, server-side API-key authentication, shared HTTP cancellation/error semantics, and resource-proxied TMDB artwork.
- **Latest Media widget** — Adds a native `latest-media` widget for newest library additions from Plex, Jellyfin, Emby, and Navidrome, with provider-specific authentication isolated behind a normalized media model and resource-proxied artwork.
- **Media History widget** — Adds a native `media-history` widget for Plex playback history and Jellyfin/Emby recently played state, reusing the normalized media model and server-side authentication/artwork handling established by Latest Media.
- **Now Playing widget** — Adds a native `now-playing` widget for active Plex, Jellyfin, Emby, and Navidrome sessions with normalized playback state, progress, client metadata, and resource-proxied artwork.
- **Docker Compose project grouping** — Adds opt-in `group-by: compose-project` presentation to the Docker Containers widget using Docker's authoritative `com.docker.compose.project` metadata. Existing `glance.id`/`glance.parent` hierarchy and filtering semantics remain unchanged, unlabeled top-level containers remain visible in an Ungrouped section, and no container-name or deployment heuristics are used. Redesigned from [`ToTt0G/glance` commit `6528e8f`](https://github.com/ToTt0G/glance/commit/6528e8f).
- **Docker socket connection cleanup** — Disables keep-alives on single-use Unix socket transports so completed Docker API requests release their connections promptly. Shared remote TCP/HTTP connection pooling, request timeouts and cancellation remain unchanged. Adapted from upstream [PR #1198](https://github.com/glanceapp/glance/pull/1198) by [@Bembaby](https://github.com/Bembaby).
- **Application grid-card styles** — Adds opt-in `style: grid-cards` presentation to the Bookmarks, Monitor, and Docker Containers widgets using a shared application-card layout. Cards remain square and automatically wrap according to the available widget width while preserving each widget's existing semantics: Bookmark groups remain separate, Monitor retains site status, response-time, and `show-failing-only` behavior, and Docker retains container state, details popovers, hierarchy, filtering, and optional `group-by: compose-project` grouping. Grid-card links open in a new tab, Docker cards without configured URLs remain non-navigable, and omitting `style: grid-cards` preserves each widget's existing presentation unchanged.

### Configuration, themes, and presentation

- **Authenticated personal state** — Adds optional `server.personal-state` persistence for supported user state, including Timer and To-do data and explicitly configured server-side Search history. Storage is isolated by authenticated identity, namespace, and widget ID and uses atomic writes with private file permissions. Timer and To-do can migrate valid browser-local data when no server value exists, removing the local copy only after a successful write; Search server mode deliberately does not migrate or fall back to browser history. The feature is disabled by default. See [Personal state](configuration.md#personal-state).
- **Configured title casing** — Preserves configured widget-title casing while retaining normal built-in titles when no title is supplied.

- **Configuration fault isolation and source-aware diagnostics** — Separates independently recoverable presentation and feature configuration errors from structural, security-sensitive, persistence, routing, and process-level failures. Invalid widgets and nested widget children retain their layout position through the standard error presentation while valid siblings continue to run; footer micro-widget failures are isolated the same way. Invalid analytics configuration disables analytics for that application generation, invalid global or page theme configuration falls back to a valid inherited/built-in theme, invalid named presets and type-specific widget-default blocks are omitted independently, invalid global widget defaults fall back to built-in behavior, and an unavailable custom assets path is disabled rather than preventing the dashboard from starting. These recoverable failures retain source-aware diagnostics and are logged without being silently accepted: `config:validate` remains strict and exits nonzero. Malformed YAML, unresolved includes or configuration variables, invalid page/dashboard topology, authentication/authorization and proxy-security configuration, unsupported personal-state document versions, OIDC runtime initialization failures, and listener/server failures remain unrecoverable. Corrupt or empty personal-state files are quarantined with an explicit warning and an empty store is started so ancillary browser state cannot prevent the application from starting. Cold starts and restarts therefore continue whenever the invalid configuration can be safely isolated, while automatic reloads reject unrecoverable candidates and keep the currently active application generation serving. Multiline variable expansion retains original source file/line mappings, and duration values outside the representable range are rejected.
- **Unknown and deprecated configuration properties** — Warns during startup and automatic reload when a property is ignored by the running version, identifying its original file and line, configuration path, property name, and widget type without logging values. Inspection derives recognized fields from the existing YAML types and widget registries, preserves shared inline settings and custom scalar forms, and accepts arbitrary map keys while checking typed values. Includes and aliases retain source context, reused source properties are deduplicated within each load, and warnings do not disable valid widgets or activate startup recovery. `config:validate` rejects unknown properties; verified supported compatibility aliases such as the Markets `stocks` property produce warning-only migration guidance. Known retired Reddit and runtime Playwright entries also warn without preventing strict validation or configuration editing; unrelated errors remain strict. See [property diagnostics](configuration.md#unknown-and-deprecated-properties).
- **Hierarchical widget defaults** — Adds optional `widget-defaults` configuration for defining shared widget settings once and inheriting them across the dashboard. Defaults can be defined globally and per widget type, with more specific configuration taking precedence over broader defaults and explicit widget or child/source settings taking precedence over inherited values. Supported shared capabilities include common widget presentation settings including title icons, caching settings, link behavior, list sizing and collapsing, and applicable HTTP request settings such as timeouts, TLS handling, headers, and authentication. Capabilities are applied only to widget types and configuration scopes for which they are semantically valid. Existing Glance configurations remain fully compatible: `widget-defaults` is optional, existing widget-specific properties retain their current behavior, and built-in widget defaults remain unchanged when no hierarchical defaults are configured. Built-in values for shared configurable capabilities are resolved through the same hierarchy as configured defaults, establishing a single precedence contract of built-in, global, widget type, then explicit widget or child configuration while widget initialization retains validation and normalization ownership. Declared capabilities are checked against their implementations, including TLS and collapse defaults, and YAML merges preserve explicit values ahead of inherited defaults. Shared Monitor and Markets resources also honor shorter widget cache intervals and request fresh data for cron checks while retaining equivalent-request coalescing.
- **Widget title icons** — Adds the common `icon` property to widget headers, allowing an optional icon to be displayed immediately before a widget title using direct image URLs or the `si:`, `sh:`, `di:`, `hla:`, and `mdi:` icon-library syntax, with `hla:` providing Homelab SVG Assets and automatic inversion applied where applicable. Title icons participate in hierarchical widget defaults with global, type, and explicit widget precedence; an explicit empty icon suppresses an inherited value. Icons share `title-url` links with their titles, are suppressed with hidden or empty headers, appear with child titles in Group tabs, and use normal child headers in Stack widgets. Existing widget-specific item and service icons remain independent.
- **Page navigation icons** — Adds an optional `icon` property to pages, displaying the configured icon immediately before the page name in desktop and mobile navigation. Page icons use the same direct image URL and `si:`, `sh:`, `di:`, `hla:`, and `mdi:` icon-library syntax as other Glance icons, including automatic inversion where applicable. The icon and page name remain part of the same navigation link and retain the existing active, inactive, hover, dashboard-routing, and configured base-URL behavior. Page icons are explicit per-page configuration rather than participating in widget defaults, and existing pages without an icon retain their previous navigation appearance.
- **Expanded native themes** — Expands Glance native theming from a small set of global colors into a semantic visual theme system covering colors, typography, page backgrounds, headers, navigation, widget surfaces and headers, cards, groups and tabs, controls and buttons, footers, elevated surfaces, separators, radii, shadows, and blur. The top-level `theme` remains the configured default appearance, while individual pages can provide partial theme overrides that inherit all unspecified values from the selected base theme. The theme picker provides fully defined Glance Dark and Glance Light themes together with explicitly named user themes. The built-in themes use the same public semantic theme contract available to user configuration rather than relying on private theme-specific CSS, providing complete reference implementations for dark and light appearances. Theme values use validated, bounded configuration options, including local `/assets/...` page background images. Widget body typography also supports optional `font-size` and `font-weight` overrides, with unconfigured values inheriting from the corresponding global typography settings. Shared dashboard spacing also supports semantic `compact`, `normal`, `comfortable`, and `spacious` density profiles through the existing global and page-level theme hierarchy. Density adjusts common information spacing such as widget gaps and padding, headers, lists, cards, grids, tables, metrics, and key/value layouts without indiscriminately resizing typography, controls, media, charts, or specialized widget geometry; omitted density preserves the existing normal spacing baseline. Custom CSS is supported as independent global, selected-preset, and page layers after resolved native theme CSS, with deterministic cascade ordering and live preset-layer replacement when the browser theme picker changes themes. Existing theme configurations remain compatible.
- **Unified presentation system** — Adds a shared semantic presentation layer used across native widgets and Custom API content so common Glance interface concepts have one visual language instead of being independently styled by each widget. Reusable primitives cover list rows, cards, metrics, badges and statuses, key/value data, progress indicators, disclosures, grids, state presentation, tables, charts, form controls, buttons, icon buttons, tabs, secondary and muted text, and separators. Native widgets adopt these primitives where the presentation concept is genuinely shared, while specialized structures such as calendars, weather visualization, calculator geometry, market charts, status bars, media layouts, and widget-specific responsive behavior retain their own layout rules. Generic structural classes such as `list` are deliberately not globally restyled; shared presentation is opt-in through Glance-owned semantic classes. Common surface hierarchy, typography, interaction states, focus behavior, selection language, spacing, radii, shadows, and theme values therefore remain centralized without forcing unrelated widgets through a generic component framework. The visual direction uses layered surfaces, restrained borders, clear typography hierarchy, and accent colors primarily for selected or actionable state while preserving Glance's information density.
- **Custom-font interface glyphs** — Keeps bookmark and visited-link arrows and collapsible summary indicators in the bundled JetBrains Mono font independently of custom text typography. Adapted from upstream [PR #1201](https://github.com/glanceapp/glance/pull/1201) by [@neoisp8](https://github.com/neoisp8), with browser regression coverage. See [Themes](themes.md).
- **Custom CSS presentation architecture** — Custom CSS follows the same presentation architecture without being merged into semantic theme resolution. The document emits stable global, selected-preset, and page stylesheet layers after resolved native theme CSS. Theme changes dynamically replace or remove only the selected-preset stylesheet while global and page styles remain active. User-defined `/assets/...` stylesheet paths participate in configured base-URL resolution, and dynamically selected stylesheets use the same application-version cache-busting identity as initial page assets.

- **In-application documentation** — Adds a first-class Docs destination to the Glance application shell while keeping the repository Markdown as the single documentation source of truth. The running binary embeds the documentation tree together with the root README and contributing guide so the in-application documentation always matches the exact build and requires no runtime GitHub, CMS, or documentation-service dependency. `/docs` presents the repository README as the documentation home, with dedicated Documentation, Examples, and Widgets navigation derived from the embedded documentation hierarchy; example integrations retain their source hierarchy in the sidebar. Repository-relative Markdown links, anchors, images, and other documentation assets are resolved in repository space and translated to application routes at render time, allowing the same source links to remain valid on GitHub and in the embedded viewer. The dashboard application menu opens Docs in a separate browser tab while the Docs view retains the normal Glance shell, theme picker, authentication context, and configured base-URL behavior. Documentation rendering reuses the shared GFM Markdown renderer with automatic heading IDs while preserving normal raw-HTML safety; only the compile-time trusted root README uses the unsafe renderer required by its existing maintained HTML presentation. The feature introduces no Docs widget and does not duplicate documentation content outside the existing repository files.

- **OpenID Connect authentication** — Adds generic OpenID Connect (OIDC) authentication alongside the existing local username/password mechanism. OIDC uses provider discovery, authorization-code flow protection with state, nonce, and PKCE, verified ID tokens, and the existing encrypted Glance session model. Local and OIDC authentication can coexist. An optional provider name controls login and current-user presentation, while an optional `allowed-users` list restricts access to exact case-insensitive verified email identities; omitting the list allows any successfully authenticated identity from the configured provider. OIDC configuration participates in normal application-generation reloads. Active OIDC sessions are rechecked against the current `allowed-users` list on every request, so removing an identity revokes access immediately; legacy OIDC session formats that do not carry a verified authorization identity must reauthenticate when an allowlist is configured. Authentication diagnostics use bounded stage and reason classifications without logging authorization codes, tokens, session material, OIDC subjects, email addresses, or claims payloads. Logout is exposed only as a POST action from the authenticated UI so cross-site top-level GET navigation cannot clear a session cookie.
- **Guest dashboard access** — Adds opt-in `auth.guest` grants for named dashboards and individual pages, with a **Continue as Guest** login option. Guest sessions use a distinct signed V4 authentication identity and the existing dashboard authorization policy. Guests cannot access operator diagnostics, personal-state storage, documentation, or the resource proxy. Local and OIDC authentication remain available alongside guest access. This addresses the guest-access use case discussed in upstream [issue #1111](https://github.com/glanceapp/glance/issues/1111). See [Guest dashboard access](configuration.md#guest-dashboard-access-fork-feature) for configuration and security boundaries.
- **Dashboard authorization** — Adds optional user- and group-based access control for named dashboards across local and OIDC authentication. Once dashboard access rules are configured, dashboards are deny-by-default and pages are accessible when they belong to at least one dashboard available to the authenticated identity. Unauthorized dashboards and pages are hidden from normal navigation and return HTTP 404 when addressed directly, while existing dashboard routing topology is preserved. Authorization policies participate in normal application-generation reloads and are applied to subsequent requests from existing authenticated sessions. Authorization is enforced consistently for dashboard/page routing, page content, direct widget-content requests, and live-update subscriptions. Static assets and opaque resource-proxy IDs remain application-level resources rather than per-dashboard objects, and this feature is not presented as general multi-tenant isolation. Operator-wide runtime diagnostics require access to every configured runtime dashboard rather than merely any authenticated session.
- **Optional web analytics** — Adds optional first-party integration with self-hosted or hosted GoatCounter for privacy-conscious dashboard page-view analytics. Analytics are disabled by default and are enabled only when an `analytics` configuration is present with the `goatcounter` provider and an HTTP or HTTPS GoatCounter endpoint. Glance derives the GoatCounter collection and script URLs from the configured endpoint and loads GoatCounter's standard asynchronous `count.js` integration on dashboard documents, allowing normal full-page dashboard navigation to be recorded without introducing a separate Glance tracking API or manual page-view implementation. Analytics failures remain isolated from dashboard, widget, refresh, degraded-state, retry, and diagnostics lifecycles so an unavailable analytics service cannot affect normal Glance operation. Endpoint configuration is validated and normalized during configuration loading, including rejection of credentials, paths, queries, fragments, relative URLs, and unsupported schemes. Existing configurations remain unchanged when analytics are omitted. Deployments using restrictive Content Security Policy rules remain responsible for permitting the configured analytics endpoint in the applicable browser `script-src` and `connect-src` policies.

### Guest access screenshots

Guest access is demonstrated using the deterministic browser fixture and three managed documentation screenshots.

**Desktop guest login**

![Glance desktop login with Continue as Guest](images/pages/guest-access/guest-login-desktop.png)

**Mobile guest login**

![Glance mobile login with Continue as Guest](images/pages/guest-access/guest-login-mobile.png)

**Guest dashboard**

![Glance dashboard displaying only guest-authorized pages](images/pages/guest-access/guest-dashboard-desktop.png)

### Custom API

- **Reusable monitoring examples** — Adds a shared JSON contract and native Custom API monitoring template with documented integrations for Argus, Beszel, Coraza, Docker Updates, Drone, Gotify, Healthchecks, Internet Speed, Portainer, Radarr, Restic, SABnzbd, Sonarr, Tdarr, and Uptime Kuma. Service-specific producers normalize data outside Glance; widget acquisition and presentation use the existing Custom API lifecycle. See [Custom API Monitoring](examples/custom-api/monitoring/README.md).

- **Custom API timeouts** — Adds configurable request timeouts to `custom-api` widgets based on upstream [PR #997](https://github.com/glanceapp/glance/pull/997), with independent timeout settings for primary requests and subrequests.
- **Custom API string helpers** — Adds template helpers for common string operations in `custom-api` widgets, including case conversion, substring checks, prefix and suffix checks, case-insensitive comparison, splitting, and joining.
- **Custom API dynamic request methods** — Addresses upstream [issue #800](https://github.com/glanceapp/glance/issues/800) and incorporates the implementation from upstream [PR #801](https://github.com/glanceapp/glance/pull/801) by adding `withMethod` for dynamically created Custom API requests, allowing templates to explicitly select the HTTP request method while preserving the existing GET default and body-implies-POST behavior.
- **Custom API stale fallback** — Addresses the graceful Custom API error-handling use case described in upstream [issue #823](https://github.com/glanceapp/glance/issues/823) by preserving the last successfully rendered `custom-api` content when a refresh fails, displaying a visible stale indicator with the age of the last successful update, and automatically clearing the stale state after a successful refresh.
- **Custom API dynamic-request lifecycle reliability** — Binds template-created Custom API subrequests to the active widget refresh context so cancellation and shutdown propagate through dynamic requests instead of allowing them to continue independently. Transport, timeout, and malformed-response failures propagate through the standard widget failure, degraded, stale-content, retry, and recovery lifecycle, while non-success HTTP responses with usable bodies remain available to templates for intentional response inspection.
- **Custom API Sprout template functions** — Extends the existing Custom API Go template environment with a curated set of 134 functions from [Sprout](https://github.com/go-sprout/sprout), exposed under a `sprout` prefix so existing Glance template helpers and their behavior remain fully compatible. Supported functions cover conversions, strings, slices, maps, regular expressions, numeric operations, defaults and other standard helpers, encoding, and semantic versions. The exposed surface is maintained through an explicit allowlist rather than automatically registering entire Sprout registries, excluding aliases and helpers involving environment access, filesystems, networking, randomness, cryptography, checksums, time, UUIDs, reflection, and deprecated regular-expression APIs. Sprout collection helpers operate directly on Custom API JSON arrays, while Glance-specific JSON, request, time, sorting, and other existing helpers remain unchanged.
- **Custom API native presentation components** — Adds an opt-in Glance-owned presentation layer for normal `custom-api` templates while preserving complete compatibility with existing arbitrary HTML templates. Reusable semantic classes provide native metrics and statistics, badges, statuses, key/value layouts, cards, responsive grids, progress meters, disclosures, and empty, warning, error, and degraded states. Native tables use a Glance-owned declarative configuration for responsive behavior, sorting, search, pagination, page size, semantic column types, and responsive priorities, with DataTables vendored as a private implementation detail. Native charts provide line, area, bar, pie, doughnut, sparkline, and gauge visualizations through semantic Glance configuration and JSON data, with Chart.js vendored privately for rendering. Presentation components use the active Glance theme, participate in live widget replacement and cleanup, adapt to widget width, and isolate component failures so a failed enhancement does not replace otherwise usable Custom API content. Existing Custom API templates require no migration, third-party library configuration is not exposed as public API, and presentation data remains declarative rather than permitting executable scripts or runtime CDN dependencies.

- **Alertmanager Custom API example** — Addresses the Alertmanager dashboard use case requested in upstream [issue #1082](https://github.com/glanceapp/glance/issues/1082) through the existing Custom API architecture rather than introducing a provider-specific native widget. The maintained example consumes Alertmanager's native `/api/v2/alerts` JSON response directly, renders active and suppressed alerts with severity, annotations, labels, receivers, relative start time, suppression state, and source links, and documents Alertmanager-side filtering and Glance authentication options. Deterministic fixture data and a browser-managed documentation screenshot keep the example covered by the existing visual documentation workflow without adding an external data producer or duplicate request lifecycle.

### Refresh, lifecycle, and runtime reliability

- **Widget state across configuration reloads** — Reuses unchanged refreshable widget instances across compatible configuration generations, retaining provider data, committed presentation, refresh timing, and diagnostics. Matching uses widget type and effective configuration rather than list position, so inserting another widget does not automatically discard unchanged siblings. Changed widgets are rebuilt, and reuse is disabled when the server base URL or resource-proxy allowlist changes. Reused widgets are rebound to the new generation's providers and routing/authorization indexes; this is in-memory reuse, not persistence across process restarts.

- **Shared widget loading presentation** — Distinguishes pending initial fetches from actual failures, preserves committed content during refreshes, and applies the same contract to cards, compact/footer views, and expanded views. Status bars receive child completion notifications, and pending widgets reconcile when SSE opens. See [widget loading and refresh](configuration.md#widget-loading-and-refresh).

- **Startup configuration recovery** — Keeps the process available when configuration reading or validation fails, serving a safe recovery page and bundled documentation on port 8080. Source filenames and line numbers are shown when available, configuration is retried automatically, and the corrected dashboard starts without a container restart. The page returns HTTP 503 while configuration is invalid. Existing degraded-widget behavior and transactional reloads remain unchanged. See [startup configuration recovery](configuration.md#startup-configuration-recovery) for listener, authentication, and initialization limitations.

- **Automatic widget recovery** — Addresses upstream [issue #921](https://github.com/glanceapp/glance/issues/921) by adding server-side background refresh and recovery for updateable widgets. Expired or previously failed widgets are retried automatically without requiring a page to be open or manually refreshed. Refreshes are synchronized per widget to prevent duplicate concurrent updates while preserving parallel updates across different widgets, use bounded concurrency and progressive retry backoff after failures, and are cancelled cleanly during shutdown and configuration reloads. Normal successful refresh timing continues to respect each widget's configured cache duration or cron schedule. The `custom-api` widget additionally preserves its last successfully rendered content while a refresh is failing.
- **Cron-based widget refresh scheduling** — Adds optional `cache-cron` scheduling for refreshable widgets, addressing the wall-clock scheduling use case described in upstream [issue #1081](https://github.com/glanceapp/glance/issues/1081). Cron scheduling is an alternative to duration-based `cache` and uses the existing widget refresh lifecycle rather than introducing a separate scheduler or fetch path. Standard five-field cron expressions and wall-clock descriptors such as `@hourly` and `@daily` are supported; seconds, `@every`, and per-expression timezone prefixes are intentionally excluded. Schedules use the Glance process/container timezone. New and reloaded widgets remain immediately eligible for their initial refresh, successful and non-retryable refreshes advance to the next cron occurrence, and retryable failures retain the existing earlier retry behavior without scheduling beyond the next normal cron occurrence. `cache-cron` participates in hierarchical widget defaults using the same cache capability and precedence contract as `cache`, with more-specific configuration replacing the inherited scheduling form and same-level `cache` plus `cache-cron` rejected as ambiguous. Invalid widget cron configuration participates in the existing source-aware configuration diagnostics, while configurations that omit `cache-cron` retain existing duration-based behavior unchanged.
- **Configuration watcher reliability** — Hardens configuration file watching and reload behavior against concurrent shutdown and configuration-change activity. Debounce timer ownership is synchronized to prevent races between pending configuration notifications and watcher cleanup. Watcher shutdown also prevents new debounce work and waits for an already-running configuration callback to finish before returning, preventing configuration callbacks from continuing to mutate application state after watcher shutdown or during application teardown. The configuration loaded during startup is treated as the watcher baseline rather than generating an immediate duplicate change notification, avoiding an unnecessary replacement application generation at startup.
- **Atomic-save include recovery regression coverage** — Exercises replacement and rename-away saves of both the main configuration and included files after a missing-include error. Regression scenario informed by upstream [PR #1206](https://github.com/glanceapp/glance/pull/1206) by [@Ibrahem-al](https://github.com/Ibrahem-al); retains the fork's file and parent-directory watcher architecture. See [Automatic reload](configuration.md#auto-reload).
- **Runtime lifecycle hardening** — Expands synchronization and regression protection around application startup, shutdown, configuration reloads, background widget refreshes, resource caching, and watcher cleanup. The background scheduler is the sole owner of top-level widget refresh work, keeping provider requests out of page-content request latency and centralizing refresh, retry, cancellation, telemetry, and live-update behavior. Scheduler cancellation propagates cleanly to active work and shutdown waits for scheduler workers to finish. Nested aggregate refresh work in Container, ICS, and Custom API paths uses the existing bounded worker-pool infrastructure with a shared concurrency policy, preventing configuration-dependent inner fan-out from becoming unbounded while preserving ordering, cancellation, and partial-failure behavior. Configuration watcher cleanup waits for active callbacks. The process HTTP listener remains stable across configuration reloads while application generations are prepared and atomically swapped behind it: invalid replacement configurations leave the active generation serving, successful reloads route new requests to the replacement generation while allowing requests already executing on the previous generation to finish, and the retired generation's background scheduler and live-update resources are then stopped. Listener-defining `server.host` and `server.port` changes are rejected during reload and require restart. Process shutdown uses bounded graceful HTTP shutdown before falling back to a forced close, and the loopback profiling listener can be enabled or disabled independently without rebinding the main application listener. Initial HTTP bind failures occur before application background work begins. Shared Server Stats host metadata caching is synchronized for concurrent collection while preserving retry behavior after collection failures. Shared Yahoo Markets and Open-Meteo resource caches opportunistically remove entries that have been idle for 24 hours without evicting active in-flight requests, preventing abandoned configuration-derived cache keys from accumulating indefinitely in long-running processes. Idle-entry pruning is amortized rather than scanning the complete keyed cache on every access, keeping normal cache-hit cost effectively independent of cache size while retaining bounded cleanup of abandoned entries. Process-global shared provider fetches are isolated from individual application-generation cancellation: callers stop waiting when their own context is canceled without canceling an in-flight shared fetch that may still be needed by a replacement generation. Page-content requests render the currently available widget state rather than initiating provider refresh work. Successful rendering establishes a committed widget HTML snapshot, allowing page rendering to reuse that snapshot while a refresh owns the widget synchronization boundary instead of waiting on provider network I/O; widgets without an initial snapshot retain first-render synchronization.
- **Widget render failure fallback** — Preserves visible failure reporting when a widget-specific template fails during both its normal render and error-state render. Glance falls back to the standard widget error presentation with the original failure retained instead of returning empty or partially rendered widget markup.
- **HTTP server startup failure handling** — Incorporates upstream [PR #1047](https://github.com/glanceapp/glance/pull/1047), addressing upstream [issue #950](https://github.com/glanceapp/glance/issues/950) by causing Glance to exit with a nonzero status when the HTTP server fails to start instead of remaining running in a broken state. This allows container restart policies and external monitoring to correctly detect and respond to startup failures.

### Frontend architecture and live updates

- **Frontend architecture and UX hardening** — Establishes explicit browser-side lifecycle, diagnostics, failure-recovery, responsive-behavior, and resource-ownership contracts while preserving existing widget-specific behavior. Frontend diagnostics are centralized, page-content failures and timeouts recover visibly instead of leaving the interface waiting, asynchronous authentication and theme failures are contained, and refreshable components clean up resources that can survive live DOM replacement. Root-local browser initialization shared by initial page rendering and live widget replacement is owned by a common content-root lifecycle, while page-global behaviors retain independent page lifecycle ownership. Page-global search, relative-time, clock, and theme behavior is implemented in focused JavaScript modules, while `page.js` remains the composition boundary for page setup, content-root initialization, live widget replacement, cleanup, and live-update lifecycle ownership. When frontend diagnostics are enabled, browser lifecycle and error reporting is supplemented with page-content, initialization, live-replacement, navigation, resource, DOM, memory, and long-task performance observations that are automatically returned to structured backend logs. A typed backend-to-browser diagnostic command channel uses the existing live-update connection to request explicitly implemented performance snapshots, fixed-duration long-task captures, and browser runtime state without providing arbitrary remote JavaScript execution. Deterministic browser regression coverage protects desktop and mobile navigation and layout, semantic theme behavior, disclosures, live widget replacement, page-load recovery, authentication recovery, and contained frontend failures alongside the existing visual QA system. Native Chromium/V8 coverage can also report named-function execution for Glance-owned JavaScript exercised by the maintained desktop, mobile, and authentication browser scenarios, providing an informational view of frontend execution gaps without treating coverage percentage as a release threshold.
- **Live widget updates** — Addresses upstream [issue #1042](https://github.com/glanceapp/glance/issues/1042), with related upstream implementation work in [PR #955](https://github.com/glanceapp/glance/pull/955) and [PR #1041](https://github.com/glanceapp/glance/pull/1041), by automatically updating visible widgets in the browser when their server-side refresh completes, without requiring a full page reload. Live updates reuse the existing widget refresh scheduler and cache timing rather than introducing a separate polling cycle. The browser identifies independently replaceable widget targets currently present in its DOM and includes those widget IDs when establishing the Server-Sent Events (SSE) subscription, allowing the server to suppress notifications that cannot affect that browser while preserving the existing unfiltered protocol for compatible clients. The browser fetches and replaces only an affected widget that remains present, preserving surrounding page and container state such as selected group tabs. Nested refreshable widgets are supported where they render independent replacement targets, concurrent notifications are coalesced safely, diagnostic commands remain independent of widget filtering, and browser-side behaviors are reinitialized only within replaced widget content. The feature requires no additional configuration and falls back to existing static page behavior when SSE is unavailable. Runtime reloads prepare the candidate scheduler without activating it until the retiring generation has stopped, so reused widgets have a single refresh owner during handoff rather than competing old/new schedulers. The runtime diagnostics expose bounded live-update broker state including active subscriptions, widget notification publication/subscriber matching/coalescing, diagnostic-command enqueueing, and queue drops.
- **Lazy image failure recovery** — Handles failed lazy-loaded images as a terminal presentation state and completes their normal transition cleanup, hiding the browser's broken-image indicator while preserving layout space and preventing failed image requests from being repeatedly treated as pending lazy loads.
- **Versioned asset base URL fix** — Corrects versioned asset paths when Glance is configured with a base URL, ensuring assets such as the web manifest resolve beneath the configured base path instead of producing malformed paths or HTTP 404 responses.
- **Static asset error caching** — Preserves normal HTTP error semantics for missing static assets by applying cache-control headers only to successful and redirect responses. Missing files therefore return HTTP 404 without receiving success-oriented cache directives that could cause the absence to be retained by browsers or intermediaries.
- **Search autofocus fix** — Incorporates upstream [PR #885](https://github.com/glanceapp/glance/pull/885), ensuring search widgets configured with `autofocus` reliably receive focus after dynamic initialization, including in browsers such as Firefox.
- **Search direct domain navigation** — Adapts upstream [PR #1073](https://github.com/glanceapp/glance/pull/1073) by adding an opt-in `open-domains` setting to the Search widget. Domain names and HTTP(S) URLs can be opened directly while bang searches retain precedence, non-domain input continues through the configured search engine, and blocked popup handling avoids dereferencing a missing browser window.

- **Search discovery, suggestions, and history** — Adds optional permission-aware search across pages, Bookmarks, Monitor destinations, and Docker application links; named shortcuts and exact aliases; independently configured web suggestions; bounded browser or authenticated server history with retention and deletion; and an accessible keyboard-operated result list. Adapted to this fork's dashboard authorization, published refresh snapshots, personal-state persistence, semantic themes, diagnostics, and frontend cleanup. Informed by [grayespinoza's upstream PR #706](https://github.com/glanceapp/glance/pull/706), [Dynacat PR #199](https://github.com/Panonim/dynacat/pull/199), and [rakkateichou's history work](https://github.com/rakkateichou/glance/commit/ec4c30bd0f). Search stays usable when optional providers or storage fail; restricted targets stay out of shared HTML, late responses are discarded, and history is isolated by identity.

- **Search keyboard layouts and bang templates** — Adds a configurable focus key and opt-in layout-aware matching informed by upstream [PR #1048](https://github.com/glanceapp/glance/pull/1048), replaces every query placeholder, and supports explicit raw bang queries informed by [PR #896](https://github.com/glanceapp/glance/pull/896). Existing physical-key, encoded-query, direct-domain, and bang precedence behavior is preserved by default. Regression checks cover backend authorization and provider bounds, frontend policies, and deterministic browser interaction.

- **Search destination security** — Constrains suggestion input to encoded query parameter values on a parsed administrator-configured endpoint, rejects templates with dynamic destination paths or authorities, and restricts redirects to the configured origin. A shared final browser navigation boundary validates HTTP(S) destinations for every Search source, including raw bangs and DOM-supplied templates. Regression coverage exercises hostile URL payloads, blocked cross-origin redirects, preserved same-origin redirects, and rejection of executable navigation schemes in both tab modes. Addresses the request and navigation paths identified by CodeQL alerts #11 and #10 without disabling the security rules.

### Diagnostics, observability, and performance

- **Structured operational logging and diagnostics** — Adds structured lifecycle, failure, recovery, configuration, and runtime diagnostics for improved container and service observability without turning normal refresh activity into log noise. Glance logs meaningful application and lifecycle events, reports the first transition of a widget into a failed or degraded state with an actionable failure classification and sanitized failure cause, and records recovery without repeatedly logging the same continuing failure. Refreshable widgets use a common failure, partial-content, cancellation, retry, degraded-state, stale-content, and recovery lifecycle. An authenticated `/api/diagnostics` endpoint exposes current in-memory operational state including per-widget refresh attempts and outcomes, last success and failure times, refresh duration, active refresh state, consecutive failures, failure classification, sanitized failure cause, refresh-lock skips, scheduler lag, maximum observed scheduler lag, and next scheduled update, together with aggregate refresh state. Configuration diagnostics expose the active configuration path and load time, the latest reload attempt and result, and retain the most recent rejected reload with source file, line, and message where available even after a later successful reload. Invalid reloads leave the currently running application active. The scheduler additionally emits exception-oriented warning and recovery transitions when scheduler lag becomes excessive or refresh-lock contention persists across consecutive scans, while avoiding routine refresh noise and duplicate provider-failure reporting. An authenticated `/api/diagnostics/report` endpoint presents the runtime diagnostics as a human-readable operational report, supplemented with application version, source revision, uptime, and bounded retained frontend diagnostic history when browser diagnostics are enabled. Current backend degradation, rejected configuration state, or a requested profiling listener that failed to run marks the report as requiring attention; recovered widget failures and historical frontend problems remain visible without by themselves changing current runtime health. The public `/api/healthz` endpoint remains a lightweight liveness check independent of provider, widget, configuration, and remote release health, and reports the running version, source revision, and process uptime. HTTP and provider diagnostics are sanitized to avoid exposing configured URLs, query strings, response bodies, authentication credentials, tokens, cookies, and other potentially sensitive values. Browser personal-state parse, server-read, and server-write failures use the same bounded frontend diagnostic channel as other contained browser failures while retaining their existing fallback behavior. Internal template-rendering failures include widget identity in server-side logs while clients receive a generic HTTP 500 response.
- **Performance diagnostics and regression measurement** — Adds an evidence-driven performance investigation layer spanning the Go runtime, backend HTTP handling, shared caches, live-update infrastructure, and browser runtime. Frontend diagnostics can record browser performance snapshots, long tasks, page setup and live-replacement timings, resource and DOM measurements, and backend HTTP request duration in structured server logs. Supported typed diagnostic commands can request performance snapshots, fixed-duration long-task captures, and browser runtime state from connected browsers, with command-correlated results retained in the runtime diagnostics report without exposing arbitrary script execution. When diagnostics are enabled, Go `pprof` is exposed on a separate loopback-only `127.0.0.1:6060` listener rather than through the public Glance router. The authenticated runtime diagnostics report whether that profiling listener was requested and is currently running and retain its most recent failure when applicable; a successful restart clears stale failure state. Repository Makefile targets provide controlled profile capture and summaries. The production-representative performance workflow correlates a browser performance snapshot with backend rendering, refresh, refresh-lock, widget-activity, and outbound HTTP diagnostics from the same isolated runtime, including bounded attribution for the slowest relevant render, refresh-lock wait, and recent widget refresh activity. This allows browser-visible latency to be distinguished from application rendering, synchronization, provider refresh, and external network latency without constructing an ad-hoc test environment. Focused Go benchmarks provide repeatable `ns/op`, allocation, and memory measurements for performance-sensitive shared infrastructure, including keyed-resource-cache scaling and live-update broker publishing and coalescing. Performance changes are therefore evaluated against measured behavior and repeatable regression baselines rather than optimization by assumption.

### Provider and HTTP correctness and hardening

- **Configurable widget HTTP request timeouts** — Standardizes bounded HTTP timeout inheritance from built-in settings through global and widget-type defaults to supported widget or source overrides, including Horoscope provider requests. The central default is 5s; explicit `0s` selects that bounded default. Each request receives its own budget, while parent cancellation, retry classification, stale/partial-content behavior, specialized transports, and response-size limits remain intact. Shared resources separate different effective timeout policies while equivalent policies can coalesce. Dilbert retains its 15s built-in archive budget; Monitor and remote Server Stats use the central 5s default instead of 3s. Application/resource-proxy requests retain their separate policies. Supported scopes and exceptions are documented in [HTTP request timeouts](request-timeouts.md).

- **Native Extension presentation** — Adds `presentation-v1`, a strictly validated JSON format rendered with shared Glance text, metrics, status, lists, cards, tables, and charts. Unknown fields, unsupported blocks, unsafe links, and malformed data are rejected through the existing Extension failure lifecycle. This mode does not grant producers raw HTML trust. See [Extensions](extensions.md#presentation-v1).
- **Extension request and metadata safety** — Validates Extension endpoints and response-provided title URLs, preserves administrator-configured title metadata, and permits later refreshes to update unconfigured metadata. Requests with configured headers or Basic Authentication follow redirects only within the original origin. Raw HTML still requires the explicit administrator trust option; otherwise content is escaped.
- **GHCR Releases sources** — Adds authenticated GitHub Container Registry package-version lookup to the Releases widget through the `ghcr:` prefix, with optional exact-tag tracking and organization/user package endpoints. Untagged versions are skipped, and selection uses the newest matching tagged version among the returned package versions. See [Releases](widgets/releases.md).
- **Authenticated Repository requests** — Uses GitHub GraphQL for Repository widgets configured with a token, acquiring repository metadata and enabled pull-request, issue, and commit sections in one request. Section failures retain usable data through partial-content handling, requested connection sizes are bounded, and unauthenticated requests retain the REST path.

- **AdGuard DNS graph time-unit correctness** — Prevents daily statistics from being aggregated and labelled as hourly data. Suppresses the unavailable hourly graph in standard and expanded views, provides an availability explanation, and restores the graph automatically when hourly data returns. Preserves summary metrics, top blocked domains, other DNS providers, and explicit graph visibility settings. Adapted from upstream [PR #1151](https://github.com/glanceapp/glance/pull/1151) by [@divitperiwal](https://github.com/divitperiwal), addressing [issue #733](https://github.com/glanceapp/glance/issues/733) and [issue #828](https://github.com/glanceapp/glance/issues/828).
- **Pi-hole v6 authentication password encoding** — Encodes authentication request bodies using JSON marshaling so passwords containing quotes, backslashes, control characters, or Unicode retain their original values. Preserves existing session management, timeout handling, and credential-safe diagnostics. Adapted from upstream [PR #1192](https://github.com/glanceapp/glance/pull/1192) by [@Bungic](https://github.com/Bungic). See [DNS Stats](widgets/dns-stats.md).

- **DNS statistics correctness** — Prevents invalid percentage values when DNS providers return zero queries or zero blocked queries. Graph normalization and blocked-domain percentages safely remain at zero when their denominator is zero, covering AdGuard Home, Pi-hole v5, Pi-hole v6, and Technitium DNS Server. AdGuard Home average response times also retain sub-millisecond precision instead of being truncated to zero and incorrectly causing the widget to display the blocked-domain fallback statistic in place of latency.
- **DNS blocked-domain safety** — Skips unnamed AdGuard Home and Technitium entries without indexing the shorter filtered list by provider position, preserving valid blocked-domain percentages and zero-denominator handling. Adapted from upstream [PR #1205](https://github.com/glanceapp/glance/pull/1205) by [@garvit-pandia](https://github.com/garvit-pandia). See [DNS Stats](widgets/dns-stats.md).
- **Pi-hole v5 top blocked domain ordering** — Ranks by exact blocked-query counts with deterministic lexical tie-breaking before selecting the top five and calculating displayed percentages; leaves other providers unchanged. Adapted from upstream [PR #1199](https://github.com/glanceapp/glance/pull/1199). See [DNS Stats](widgets/dns-stats.md).
- **Pi-hole v6 graph history normalization** — Accepts shorter or longer valid history responses, left-pads missing earlier intervals and retains the latest 144 ten-minute samples. Preserves existing graph calculations and partial-content handling for failed or malformed responses. Addresses [upstream issue #1195](https://github.com/glanceapp/glance/issues/1195).
- **GitHub release draft filtering** — Ignores unpublished drafts even with authenticated prerelease tracking; preserves the normal one-result request and uses bounded pagination only when the first result is a draft. Adapted from upstream [PR #1203](https://github.com/glanceapp/glance/pull/1203) by [@garvit-pandia](https://github.com/garvit-pandia). See [Releases](widgets/releases.md).

- **Custom API TimeOnly layout support** — Supports the case-insensitive `TimeOnly` alias in `parseTime`, `parseLocalTime`, and `formatTime`, preserving existing timezone handling, custom layouts and invalid-input behavior. Adapted from upstream [PR #1160](https://github.com/glanceapp/glance/pull/1160) by [@Bembaby](https://github.com/Bembaby), with template execution and timezone regression coverage.
- **Custom API Unix timestamp timezone correctness** — Returns Unix timestamps in UTC through `parseTime` and in the server local timezone through `parseLocalTime`, including invalid-input epoch fallbacks, without changing the represented instant or other time layouts. Adapted from upstream [PR #1193](https://github.com/glanceapp/glance/pull/1193) by [@rajvveer](https://github.com/rajvveer), addressing [issue #1187](https://github.com/glanceapp/glance/issues/1187), with timezone and template execution regression coverage.
- **Custom API numeric option correctness** — Allows `FloatOr` to consume YAML integer options as well as floating-point options, including zero and negative values. Missing and incompatible values continue to return the supplied default without changing the stored option or other typed accessors. Adapted from upstream [PR #1191](https://github.com/glanceapp/glance/pull/1191) by [@Lumichandesu](https://github.com/Lumichandesu), addressing [issue #1184](https://github.com/glanceapp/glance/issues/1184), with YAML decoding and template execution regression coverage.
- **Custom API Content-Type overrides** — Applies configured header values using replacement semantics so a JSON request can supply its own media type without sending a duplicate default. Preserves ordinary JSON and string-body requests, including named subrequests and dynamic requests. Adapted from upstream [PR #1202](https://github.com/glanceapp/glance/pull/1202) by [@garvit-pandia](https://github.com/garvit-pandia). See [Custom API](widgets/custom-api.md#headers).
- **Theme picker request reliability** — URL-encodes named theme preset keys while preserving page-aware theme resolution, existing failure alerts, loading-state recovery, and desktop/mobile selection synchronization. Addresses upstream [issue #1183](https://github.com/glanceapp/glance/issues/1183), informed by [PR #1194](https://github.com/glanceapp/glance/pull/1194) by [@1RB](https://github.com/1RB). Adds browser regression coverage for HTTP failures, network failures, special-character preset selection, and persistent theme selection.

- **To-do synchronization and persistence correctness** — Prevents task loss when widgets sharing a list are used simultaneously across browser tabs or authenticated sessions. Uses persistent task identities, serialized browser-local updates, conditional server writes, conflict detection, and visible persistence failure handling. Addresses upstream [issue #1159](https://github.com/glanceapp/glance/issues/1159), reported by [@arnavsharma93](https://github.com/arnavsharma93). Also addresses upstream [issue #1161](https://github.com/glanceapp/glance/issues/1161), informed by [PR #1163](https://github.com/glanceapp/glance/pull/1163) by [@fxy2026](https://github.com/fxy2026), by completing pending task operations before ordinary dashboard navigation, flushing deferred text edits, and committing task order when dropped rather than after its animation. Retains revision checking, transactional persistence, visible save failures and browser-controlled exit warnings.

- **RSS parsing and rendering hardening** — Improves RSS title and image parsing based on upstream [PR #1044](https://github.com/glanceapp/glance/pull/1044) and addresses upstream [issue #1011](https://github.com/glanceapp/glance/issues/1011), including HTML title sanitization, image discovery from item metadata and feed content, and safe resolution of relative image URLs. Also addresses upstream [issue #919](https://github.com/glanceapp/glance/issues/919), as implemented in [PR #1122](https://github.com/glanceapp/glance/pull/1122) by [@kohjunhao](https://github.com/kohjunhao), by removing embedded HTML comments from feed descriptions, and [issue #962](https://github.com/glanceapp/glance/issues/962), with additional fallback coverage informed by [PR #1075](https://github.com/glanceapp/glance/pull/1075), by validating and resolving RSS item links before rendering so malformed or unsafe URLs cannot produce Go template `ZgotmplZ` output. Avoids unnecessary RSS image discovery and HTML image parsing for the standard list style while preserving image processing for styles that render thumbnails, adapted from [Dynacat commit `f7b5c08`](https://github.com/Panonim/dynacat/commit/f7b5c0852da85fb8ba7c1228bbed3b831a86293d). Existing relative item-link resolution also addresses upstream [issue #1155](https://github.com/glanceapp/glance/issues/1155) and [PR #1156](https://github.com/glanceapp/glance/pull/1156) by [@arnavsharma93](https://github.com/arnavsharma93). Extends HTML tag removal to namespaced, numeric, underscore and dotted attribute names, adapted from upstream [PR #1127](https://github.com/glanceapp/glance/pull/1127) by [@adityajai119](https://github.com/adityajai119), with regression coverage.
- **RSS Unicode category length** — Applies the detailed-list category limit to Unicode code points rather than UTF-8 bytes while retaining the six-category cap and hide setting. Adapted from upstream [PR #1204](https://github.com/glanceapp/glance/pull/1204) by [@garvit-pandia](https://github.com/garvit-pandia). See [RSS](widgets/rss.md).
- **RSS cross-feed deduplication and linkless articles** — Retains distinct articles sharing a URL within the same feed and articles without valid links, while preserving URL-based deduplication across different feeds and configured feed precedence. Renders linkless titles as non-clickable text in all four RSS styles and footer micro-widgets, consistent with Status Bar rendering. Adapted from upstream [PR #1154](https://github.com/glanceapp/glance/pull/1154) by [@arnavsharma93](https://github.com/arnavsharma93), addressing [issue #1153](https://github.com/glanceapp/glance/issues/1153), while preserving the original cross-feed deduplication intent of [issue #488](https://github.com/glanceapp/glance/issues/488) and [PR #494](https://github.com/glanceapp/glance/pull/494). Includes additional coverage for linkless entries across feeds, unsafe URLs, and filtering interactions.
- **Hacker News configured story limits** — Fetches enough candidate stories for limits above 40 while preserving the existing candidate pool for smaller limits, bounded request concurrency, cancellation and engagement sorting. Adapted from upstream [PR #1207](https://github.com/glanceapp/glance/pull/1207) by [@PettingFishV](https://github.com/PettingFishV). See [Hacker News](widgets/hacker-news.md#limit).
- **RSS thumbnail prefix correctness** — Restores per-feed `thumbnail-link-prefix` handling for root-relative image URLs before automatic URL resolution, preserving thumbnail source precedence, URL validation, conditional caching, and shared-resource configuration isolation. Restores functionality associated with upstream [issue #813](https://github.com/glanceapp/glance/issues/813). The regression investigation and documentation clarification were prompted by upstream [PR #1130](https://github.com/glanceapp/glance/pull/1130) by [@kayaal34](https://github.com/kayaal34). See [RSS thumbnail configuration](widgets/rss.md#thumbnail-link-prefix).
- **RSS conditional cache correctness** — Retains parsed RSS feeds across HTTP 304 responses and reapplies each feed request's presentation options, including limits, titles, links, descriptions, and images. Cache validators are isolated by configured request identity, undated publication timestamps remain stable, and stale responses cannot replace newer cache entries. Adapted from upstream [PR #1110](https://github.com/glanceapp/glance/pull/1110).
- **Markets previous-close correctness** — Uses Yahoo Finance explicit previous-close data for market percentage-change calculations when available, falls back to the most recent nonzero historical close when necessary, and safely falls back to the current price when no previous close is available. Adapted from [Dynacat commit `93a9fab`](https://github.com/Panonim/dynacat/commit/93a9fab6e7ea3f5d88120bbdbf3196151fff7d32).
- **GitHub release fetching optimization** — Optimizes GitHub release requests for repositories configured with `include-prereleases: true` by requesting only the single release that Glance consumes instead of GitHub's default page of results, reducing response size and processing overhead without changing release selection behavior. Based on [Dynacat PR #97](https://github.com/Panonim/dynacat/pull/97).
- **HTTP connection reuse hardening** — Adds a finite idle connection timeout and consistent connection-pool settings to the shared HTTP transports, preventing idle connections from being retained indefinitely. Adapted from [`matt2k7/glance` commit `b13c1f9`](https://github.com/matt2k7/glance/commit/b13c1f98699da36232933cbb3619003f8922ee5e).
- **Transient HTTP I/O failure classification** — Classifies EOF and unexpected-EOF failures from provider HTTP operations as transient refresh failures, preserving the existing centralized retry, degraded-state, stale-content, diagnostics, and recovery lifecycle while reporting these failures accurately instead of as unknown provider errors. Informed by the transient-EOF failure case addressed in upstream [PR #1084](https://github.com/glanceapp/glance/pull/1084); the fork retains its shared HTTP transport, resource caching, failure classification, and widget-lifecycle retry architecture rather than introducing provider-local Yahoo retry handling.
- **Trusted reverse-proxy boundaries** — Adds optional `server.trusted-proxies` configuration for hostnames, Docker service names, IP addresses and CIDR ranges of reverse proxies that connect directly to Glance. With `server.proxied: true` and trusted proxies configured, forwarded client identity and protocol headers are trusted only when the direct TCP peer matches a configured address, range or resolved hostname, preventing untrusted direct clients from spoofing proxy-derived identity or HTTPS state. IPv4, IPv6, and CIDR ranges are supported. Omitting `trusted-proxies` preserves the existing `proxied: true` behavior for backward compatibility, while direct TLS remains authoritative for secure-session cookies. Hostname addresses refresh automatically through bounded DNS caching. Unresolved names fail closed without retaining expired addresses.
- **Outbound credential boundaries** — Redacts URL-bearing transport errors before they reach logs, widget errors, notices, and runtime diagnostics while preserving failure classification. Shared widget HTTP clients retain same-origin redirects but reject origin changes for requests carrying authentication headers, credential query parameters, custom private headers, or replayable bodies. Public redirect chains remain supported when Go adds its automatic Referer header; explicitly configured private headers remain protected.
- **HTTP response security baseline** — Applies conservative security headers centrally to Glance responses, including `X-Content-Type-Options: nosniff` and `Referrer-Policy: strict-origin-when-cross-origin`. More restrictive deployment-dependent policies such as CSP, HSTS, and framing restrictions are not imposed globally because they can conflict with user-provided document head content, Custom API templates, extensions, external resources, embedding, or reverse-proxy TLS ownership.
- **Browser trust and bounded runtime state** — Separates externally supplied link targets from administrator-trusted URLs so provider and calendar data cannot bypass Go template unsafe-scheme filtering, requires operator-wide dashboard authorization for active frontend diagnostic commands, bounds per-identity personal-state cardinality and total persisted document size, bounds the Custom API runtime regular-expression cache, marks authenticated dynamic dashboard HTML as private/non-cacheable, and resolves configured trusted-proxy chains from the direct peer toward the first untrusted client hop while retaining legacy proxied behavior when no trusted proxy list is configured.
- **Secure local resource proxy** — Adds an optional server-side resource proxy for displaying images from explicitly authorized HTTP-only services on an HTTPS Glance dashboard without exposing upstream URLs or embedded credentials to the browser. Operators configure an exact allowlist of HTTP origins; when a Custom API template uses the `proxyURL` helper for an eligible resource, Glance registers the upstream URL behind an opaque identifier retained across reloads with unchanged normalized origin policy and serves the image through an authenticated `/api/resource-proxy/` endpoint. The proxy uses a dedicated transport that does not inherit environment proxy settings, does not forward browser cookies, authorization, or arbitrary request headers, does not relay upstream cookies, revalidates destinations before fetching, and permits redirects only within the originally authorized origin. Responses are bounded in size and restricted to supported raster image content types, while SVG and general-purpose HTML, XML, JSON, JavaScript, CSS, media, PDF, and arbitrary binary content are rejected. Allowed origins require exact normalized scheme, host or IP, and effective-port matching and do not support wildcards, CIDR ranges, user information, paths, queries, or fragments. The feature is disabled when no allowed origins are configured, preserving existing behavior, and operational errors and diagnostics identify proxy failures without logging credential-bearing upstream URLs. The opaque URL registry is bounded with least-recently-used eviction so rotating credential-bearing resource URLs cannot grow process memory without limit. Eligible configured branding/icon and provider-supplied image URLs are automatically routed through the same proxy policy so HTTP-only branding, page, widget, monitor, bookmark, footer, Docker-label, compact Status Bar, RSS, Twitch, Videos, and media images do not leak mixed-content requests into HTTPS dashboards. Browser-managed image surfaces render HTTPS and local relative images directly, proxy explicitly allowlisted HTTP origins, and omit non-allowlisted HTTP, protocol-relative, credential-bearing, or unsupported-scheme images rather than intentionally emitting insecure browser requests. Static widget presentation is refreshed after provider binding, and compatible reloads preserve existing opaque artwork URLs; changed origin policies receive a fresh registry.
- **Bounded provider responses** — Applies explicit response-body size limits to shared and direct provider HTTP paths so an unexpectedly large or unbounded external response cannot consume arbitrary process memory. Oversized responses produce a classifiable provider failure and participate in the normal degraded, retry, stale-content, diagnostics, and recovery lifecycle rather than being silently truncated or accepted.
- **YouTube uploads feed fallback** — Falls back from the Shorts-filtered `UULF` channel uploads feed to the standard `UU` uploads feed, then to the channel feed if both playlist requests fail. The final channel fallback can include Shorts. Explicit playlists and Shorts-enabled channel requests keep their existing paths, cancellation prevents the final fallback, and cached content and combined failure causes remain available through the standard partial/no-content behavior. The initial uploads-playlist fallback was adapted from [`JacksonMcDonaldDev/glance` commit `b6082e3`](https://github.com/JacksonMcDonaldDev/glance/commit/b6082e3355c36644a3eb31dadada1ea75d7d78e1).
- **Remote Server Stats mountpoint configuration** — Applies mountpoint visibility, naming, and ordering settings to system information returned by remote Glance agents. Adapted from [`rakkateichou/glance` commit `64d3b1c`](https://github.com/rakkateichou/glance/commit/64d3b1c1).
- **Server Stats configurable mountpoint ordering** — Adds optional `mountpoint-order` configuration for local and remote Server Stats entries, supporting `usage`, `name`, and `path` ordering while preserving usage-descending order as the default. The selected order consistently drives the disk headline, combined progress display, and mountpoint popover. Inspired by [Dynacat issue #159](https://github.com/Panonim/dynacat/issues/159).
- **Partial provider failure visibility** — Preserves usable data while surfacing degraded provider results that were previously easy to lose. Local Server Stats retains successfully collected host information when another local collection step fails and reports the refresh as partial, while Lobsters skips entries with malformed timestamps and reports partial content when valid entries remain. Complete source failure continues to use the existing no-content behavior.

### Incorporated upstream and platform correctness fixes

- **YAML scalar variable expansion** — Preserves literal, folded, and multiline quoted scalar context while expanding configuration variables, so a hash inside scalar content is not mistaken for a YAML comment. Real comments remain excluded from expansion, and failures retain included-file source diagnostics. Extends the earlier YAML comment parsing fix below.
- **Null remote Server Stats responses** — Rejects decoded JSON `null` system-information responses before dereferencing them. Failed servers use the existing unreachable/degraded presentation, healthy servers remain available through partial-content handling, and later valid responses recover normally.

- **Flat market chart correctness** — Renders identical historical prices as a horizontal line at the chart midpoint instead of generating invalid SVG coordinates through division by zero. Changing histories retain existing scaling and padding, and empty or single-value histories remain unchanged. Adapted from upstream [PR #1103](https://github.com/glanceapp/glance/pull/1103) by [@HocVoNgThai](https://github.com/HocVoNgThai), with regression coverage for flat positive, zero, and negative values, increasing and decreasing histories, and short inputs.

- **Monitor failure classification consistency** — Derives aggregate failure and critical status from each site’s final health classification, preventing unaccepted HTTP responses from being hidden by `show-failing-only`. Applies consistently across standard, compact, grid-card, expanded, footer micro-widget, and Status Bar presentations. Adapted from upstream [PR #1152](https://github.com/glanceapp/glance/pull/1152) by [@67-luck](https://github.com/67-luck), preserving the fork’s request-error handling, shared resources, and critical-state propagation.
- **Monitor request safety** — Validates missing site request configuration before refresh, preserves check-url-only configurations, and guards default application and direct refresh paths against nil requests. Invalid configuration uses the existing source-aware widget error presentation. Informed by [Dynacat PR #194](https://github.com/Panonim/dynacat/pull/194), adapted to this fork’s configuration, defaults, and shared resource architecture.

- **Markets quote-series validation** — Rejects provider results with missing, null, or empty quote-series arrays before indexing them, retaining valid symbols through the existing partial-content and no-content failure handling. Identified during the fork audit and protected by regression tests.

- **Collapse icon font compatibility** — Explicitly uses the bundled JetBrains Mono font for the shared expand/collapse chevron so custom typography cannot remove its glyph. Based on upstream [PR #1098](https://github.com/glanceapp/glance/pull/1098), with browser regression coverage under custom typography.


- **Popover viewport containment** — Clamps shared popover positioning to the visible viewport after above/below placement and gives oversized popover content an internal vertical scroll region so content remains reachable when neither side can contain it. Adapted and extended from [`Gloweet/glance` commit `0e12085`](https://github.com/Gloweet/glance/commit/0e12085f3bdd0533ac3c07327205bd936f9bcca4). Dashboard menu contents stay inside that scrolling region, preventing negative margins from creating scrollbars when the menu fits. Keyboard activation moves focus into interactive popovers; arrow keys navigate actions, Tab can leave the menu, and Escape restores trigger focus.

- **Server Stats dynamic multi-drive display** — Renders progress values for every configured or discovered mountpoint instead of limiting the visible combined disk bar to the first two mountpoints, matching the existing backend and popover support for arbitrary mountpoint counts. Adapted from the presentation portion of [`ToTt0G/glance` commit `c5d6059`](https://github.com/ToTt0G/glance/commit/c5d6059376a9f930d8f73c94f539591f76dca196); its separate host-root remapping changes are intentionally not incorporated.

- **ChangeDetection internal/external URL separation and page-title fallback** — Adds optional `link-url` configuration so Glance can use an internal ChangeDetection API address while generating browser-facing links from a public address, defaulting to `instance-url` for compatibility. Watch titles now fall back from explicit `title` to ChangeDetection `page_title` before deriving a title from the URL. Adapted from [`juvanj/glance` commit `bbe1b6d`](https://github.com/juvanj/glance/commit/bbe1b6d14a560d20479c0e03482735eb686e675a) and [`kirolos-esmat/glance` commit `9b580fe`](https://github.com/kirolos-esmat/glance/commit/9b580fef18eda2306cc98f9918b4e32206933fb3).

- **Custom API numeric conversion compatibility** — Extends `toInt`, `toFloat`, and decorated JSON numeric accessors to handle numeric strings, percentage strings, native numeric values, and GJSON values consistently while preserving truncation for integer conversion. Adapted from [`ToTt0G/glance` commit `19ad8e5`](https://github.com/ToTt0G/glance/commit/19ad8e505bd1395ba8918731784a027c4162e1a6) and follow-up [`408b160`](https://github.com/ToTt0G/glance/commit/408b160acba54e32e46ed946a385d532801d8d44).

- **Twitch Channels persisted-query recovery** — Updates the Twitch `StreamMetadata` persisted query after Twitch invalidated the previous hash and preserves Twitch GraphQL error messages so failures such as `PersistedQueryNotFound` remain diagnosable instead of surfacing as secondary JSON errors. Adapted from [`Gloweet/glance` commit `a143edb`](https://github.com/Gloweet/glance/commit/a143edb65f0fa81d13b1f5c5ef95d7a41b065cf2).

- **Twitch Top Games request ceiling and error visibility** — Caps directory requests at Twitch's 100-category maximum before applying exclusions, preventing large exclusion lists or display limits from producing rejected requests. Adapted from upstream [PR #1115](https://github.com/glanceapp/glance/pull/1115) by [@b84330808](https://github.com/b84330808). Also reports GraphQL operation errors through the existing widget failure handling so previous content survives a failed refresh and later successful refreshes recover normally. Regression coverage includes request boundaries, exclusion filtering, reduced results, cancellation, and failure recovery.

- **Docker category filtering for parent/child groups** — Incorporates upstream [PR #1080](https://github.com/glanceapp/glance/pull/1080), applying Docker container category filtering to top-level containers rather than filtering children independently. Children associated through `glance.parent` remain grouped with a matching parent regardless of whether the child has no category or a different category, while hidden-container behavior remains unchanged.
- **IFrame height correctness** — Adapts upstream [PR #1135](https://github.com/glanceapp/glance/pull/1135) by [@Juupeee](https://github.com/Juupeee), preserving the 300-pixel default when height is omitted and enforcing a 50-pixel minimum for explicitly configured heights. Preserves the fork’s configured-field tracking so an explicit zero remains distinct from an omitted height. Regression coverage verifies default, minimum, and explicitly configured heights.
- **Configuration validation parity** — Addresses upstream [issue #1162](https://github.com/glanceapp/glance/issues/1162) reported by [@arnavsharma93](https://github.com/arnavsharma93). Existing configuration compilation already validates reserved routes, authentication secrets and theme properties before application construction. Extends secret-key encoding and length validation to guest-only authentication, preserving source-aware diagnostics, startup recovery and transactional reload safeguards.

- **Login destination preservation** — Addresses upstream [issue #1164](https://github.com/glanceapp/glance/issues/1164) reported by [@arnavsharma93](https://github.com/arnavsharma93). Preserves requested dashboard and page routes through local, OIDC and guest authentication. Validates return paths on the server, retains OIDC flow protections and base URL support, rejects external or malformed destinations, and preserves existing dashboard authorization boundaries.

- **Generated page and dashboard slug correctness** — Adapts upstream [PR #1138](https://github.com/glanceapp/glance/pull/1138) by [@Juupeee](https://github.com/Juupeee), replacing URL separators in automatically generated slugs while preserving explicit page slugs. Extends the correction with source-aware validation of empty and duplicate effective page identities. Preserves existing dashboard collision handling, authorization reference validation, and configuration editor input restrictions. Regression coverage includes routing, dashboard membership, authorization, and editor operations. Existing validation also addresses upstream [issue #1157](https://github.com/glanceapp/glance/issues/1157); unlike [PR #1158](https://github.com/glanceapp/glance/pull/1158) by [@arnavsharma93](https://github.com/arnavsharma93), the fork rejects duplicate slugs rather than silently renaming routes.
- **Mountpoint CLI fix** — Incorporates upstream [PR #1065](https://github.com/glanceapp/glance/pull/1065), fixing the `mountpoint:info <path>` command so it can be invoked as documented instead of being rejected as an unknown command.
- **Mountpoint auto-detection fix** — Incorporates upstream [PR #1070](https://github.com/glanceapp/glance/pull/1070), addressing upstream [issue #1074](https://github.com/glanceapp/glance/issues/1074) by fixing automatic mountpoint discovery in plain containers to include Docker `overlay` filesystems while filtering out virtual filesystems such as proc, sysfs, tmpfs, and cgroups.
- **IPv6 Docker remote sources** — Incorporates upstream [PR #1064](https://github.com/glanceapp/glance/pull/1064), correctly formatting IPv6 addresses used by remote Docker sources while preserving TCP, HTTP, HTTPS, explicit-port, and default-port behavior.
- **YAML comment variable parsing** — Incorporates upstream [PR #965](https://github.com/glanceapp/glance/pull/965), preventing configuration variables inside YAML comments from being expanded while correctly preserving hashes inside quoted values and handling escaped or doubled quotes.

## Testing and regression protection

The fork includes substantially expanded automated regression coverage intended both to protect fork-specific behavior and to make future upstream synchronization safer.

Regression coverage includes configuration parsing, reload behavior, and runtime diagnostics; configuration watcher concurrency and shutdown; application and HTTP server lifecycle behavior; dashboard routing; widget refresh synchronization, telemetry, recovery, caching, cancellation, scheduler lag, and lock contention; healthy, failed, partially available, degraded, stale, canceled, and recovered transitions; retained configuration-reload rejection diagnostics; Custom API requests, templates, Sprout helper compatibility and error propagation, timeouts, stale fallback, compact Status Bar refresh failure and recovery behavior, and errors; Server Stats partial-source and cancellation behavior; Docker and provider behavior; malformed or incomplete external responses; transport failures; diagnostic sanitization; HTTP error boundaries; DNS zero-value calculations and AdGuard sub-millisecond latency rendering; application initialization and migration; and regression tests for defects discovered while stabilizing the fork.

The test suite contains hundreds of tests across application behavior, providers, lifecycle boundaries, frontend behavior, and regression cases. Coverage is measured continuously as engineering evidence rather than treated as a goal by itself or a fixed release threshold. Testing is concentrated on behavior where regressions, malformed external data, concurrency, lifecycle transitions, provider failures, and upstream changes present meaningful risk.

Concurrency-sensitive behavior is validated with Go's race detector. During stabilization, important suites were also executed repeatedly with both normal and race-enabled test runs to expose intermittent concurrency or lifecycle failures.

Goroutine lifecycle regression protection additionally uses `go.uber.org/goleak` to detect unexpected background work that survives test completion. Package-wide leak verification complements rather than replaces the race detector and existing scheduler and failure/recovery soak tests: the race detector identifies unsafe concurrent memory access, soak tests detect workload-driven goroutine growth, and goleak identifies goroutines that outlive their intended ownership boundary. Targeted leak assertions cover high-risk lifecycle paths including scheduler cancellation, application runtime shutdown, configuration-generation replacement, live-update termination, shared keyed-resource and RSS fetch completion after caller cancellation, graceful HTTP server shutdown, and profiling-listener reconciliation. The package-wide check explicitly closes idle connections owned by the process-global shared HTTP transports before final leak verification so normal connection pooling is not misclassified as leaked application work.

Native Go fuzzing provides an additional regression boundary for parsers, codecs, and security-sensitive normalization or policy logic where malformed or unexpected inputs present meaningful risk. Maintained fuzz targets cover OIDC principal decoding, V4 session-token verification, resource-proxy origin normalization and allowlist enforcement, RSS URL resolution, and YAML comment scanning. Fuzzing complements deterministic tests, the race detector, goleak, and soak testing rather than replacing them. Focused fuzzing is available through `make fuzz FUZZ=FuzzName`, while `make fuzz-all` runs the maintained targets sequentially with a bounded per-target duration. Active fuzzing is intentionally not part of the deterministic `make check` or `make validate` release gates; ordinary Go test execution still runs each fuzz target's seed corpus as regression coverage. When fuzzing discovers a production defect, the minimized failure is converted into a deterministic regression case so protection does not depend on a local fuzz cache. The initial fuzzing pass identified and permanently covered inconsistent OIDC principal-length validation and malformed RSS authorities produced during relative URL resolution.

Several production defects were discovered through this process, reproduced with regression tests, and then fixed. Those tests remain in the suite to protect against recurrence.

## Development and CI validation

Development follows a two-branch integration and release model:

```text
development branch → dev → main → formal release → production deployment → main-to-dev synchronization
```

The long-lived `dev` branch is the integration branch for ongoing development. Focused feature, fix, refactor, and documentation branches are created from a clean local `dev` branch and merged back into `dev` through pull requests. Local `dev` may intentionally contain committed work that has not yet been pushed when that work is being parked for inclusion in the next feature pull request. In that state, `origin/dev` must remain an ancestor of local `dev`; behind or diverged histories are not accepted for new branch creation.

The long-lived `main` branch is the stable, release-ready branch. Changes reach `main` only through a controlled promotion pull request from `dev`. Direct development on either `dev` or `main` is intentionally avoided.

Both `dev` and `main` are protected branches. Pull requests targeting either branch are automatically validated through the repository `make check` contract, keeping CI aligned with local pre-pull-request validation rather than maintaining a separate duplicated validation list.

The repository `Makefile` provides standardized commands for development, validation, repository inspection, GitHub pull request operations, CI monitoring, release management, and production deployment.

Common targets include:

```text
make test
make test-focused TEST_RUN=pattern TEST_PACKAGE=./internal/glance
make test-race
make test-count COUNT=10
make test-race-count COUNT=10
make fuzz FUZZ=FuzzVerifySessionTokenV4 FUZZTIME=30s
make fuzz-all FUZZTIME=10s
make build
make export EXPORT_FILE=/tmp/glance-source.zip
make test-instance-fixture-start
make test-instance-fixture-stop
make test-instance-start
make test-instance-status
make test-instance-stop
make frontend-audit
make frontend-check
make frontend-coverage
make visual-check
make visual-screenshots
make visual-docs
make visual-docs-promote
make visual-all
make visual-final
make test-prod-start
make test-prod-status
make test-prod-config-refresh
make test-prod-stop
make test-container-start TEST_RUNTIME_CONTAINER=<container>
make test-container-status
make test-container-stop
make test-all-stop
make fmt-check
make diff-check
make staged-check
make lint
make check
make validate
make validate-all
make lighthouse
make coverage
make benchmark
make pprof-capture
make pprof-summary
make vuln
make status
make staged-diff
make upstream-status
make verify-dev
make verify-main
make branch NEW_BRANCH=feature/example
make park
make ship TITLE='...' BODY_FILE=<file> RELEASE_NOTES_FILE=<reviewed-markdown>
make ship-nonruntime TITLE='...' BODY_FILE=<file>
make push
make pr-create TITLE='...' BODY_FILE=<file>
make promote-create TITLE='...' BODY_FILE=<file>
make pr-view PR=<number>
make pr-runs
make pr-merge PR=<number>
make post-merge PR=<number>
make pr-finish PR=<number>
make promote-finish PR=<number>
make sync-finish PR=<number>
make workflow-status
make image-runs
make ci-watch RUN=<id>
make ci-view RUN=<id>
make release-status
make release-notes-next
make release-notes-preview
make release-notes-preview RELEASE_NOTES_TAG=v0.8.8-samcro1967.r003
make release-notes-preview RELEASE_NOTES_FILE=<reviewed-markdown>
make release-check RELEASE_NOTES_FILE=<reviewed-markdown>
make release RELEASE_NOTES_FILE=<reviewed-markdown>
make release-finish RELEASE_NOTES_FILE=<reviewed-markdown>
make deploy-status
make deploy
make deploy-finish
```

`make export` creates a source ZIP of committed HEAD and requires a clean working tree. It refuses to overwrite an existing archive and does not include Git history or untracked runtime configuration. `make export-dirty` creates a source ZIP from the current working tree, including staged, unstaged and non-ignored untracked files. Deleted files and ignored untracked files are excluded. It supports `EXPORT_FILE`, refuses to overwrite existing archives, rejects symlinks, and leaves Git state unchanged.

`make test-focused` selects tests through `TEST_RUN` and an optional `TEST_PACKAGE` before broader validation.

`make branch` creates normal development branches from a clean `dev` branch. When local `dev` exactly matches `origin/dev`, branch creation proceeds normally. When local `dev` is strictly ahead and `origin/dev` is its ancestor, the target reports the committed parked work and intentionally carries those commits into the new feature branch. Branch creation refuses local `dev` histories that are behind or have diverged from `origin/dev`. `make pr-create` creates the normal feature-to-`dev` pull request and intentionally refuses to operate from either long-lived branch. `make promote-create` is the explicit path for creating a `dev`-to-`main` promotion pull request.

`make post-merge` determines the merged pull request's base branch automatically. After a normal feature merge it updates and leaves the repository on `dev`; after a promotion merge it updates and leaves the repository on `main`. Ordinary updates remain fast-forward-only. When parked local `dev` commits were carried by a merged feature pull request and therefore make the old local `dev` history non-fast-forwardable to the resulting remote merge commit, the target reconciles local `dev` only after verifying that the merged feature revision is contained in `origin/dev` and that the old local `dev` history is contained in that feature revision. Long-lived branches are preserved while merged local feature branches are cleaned up.

The Makefile provides high-level workflows for normal operation while retaining the individual lifecycle targets for inspection and recovery. `make ship` is the normal end-to-end workflow for runtime and code changes: it stops Makefile-managed development and test runtimes, integrates the feature through `dev`, promotes `dev` to `main`, creates and verifies the formal release, deploys and verifies production, synchronizes `main` back to `dev`, performs final workflow verification, and again stops managed development and test runtimes. When `BODY_FILE` is supplied to `make ship`, it is treated as a consumable workflow input: it is retained if the workflow fails and removed only after the complete workflow succeeds. `make ship-nonruntime` is the guarded high-level alternative for qualifying non-runtime changes and does not create a formal release or deploy production.

The lower-level composite workflow targets remain available as recovery primitives. If a high-level workflow stops, `make workflow-status` should be used first to establish repository, release, CI, image, and deployment state before selecting the appropriate resume target. `make pr-finish` validates a feature-to-`dev` pull request, watches its exact-head CI run, merges it, performs post-merge cleanup, and watches publication and scans the resulting `dev` image when the build workflow is expected to run. `make promote-finish` performs the corresponding guarded `dev`-to-`main` promotion through validation, merge, cleanup, and stable-branch verification. `make sync-finish` handles the post-release `main`-to-`dev` synchronization and watches the resulting `dev` image when required. `make workflow-status` provides a combined view of repository relationships, release state, recent CI and image activity, and deployment state.

Both feature integration and synchronization evaluate the exact merged PR revision against its first parent, using the development image workflow's committed push exclusions. Changes limited to `docs/`, `README.md`, `test-instance.yml`, `scripts/check_docs.py`, or `testdata/visual/`, and history-only merges, skip image verification because no development image is expected. Any other changed path (including Go tests and other scripts) requires the normal exact-SHA image watch; feature integration also scans the published image. Renames and deletions are included. Unrecognized workflow triggers or merge shapes retain verification, and a mismatched merge revision stops the workflow. The separate `ship-nonruntime` scope guard still controls eligibility for promotion without a formal release or deployment; it does not override the image decision. Regression tests for these decisions run in `make release-engineering-check`, included in `make check`, `make validate`, and `make validate-all`.

Shipping and the lower-level recovery targets report fixed-label `[ship-timing]` start and end records, elapsed seconds, and command exit status for major operations, including local CodeQL, PR validation and merge, image verification and scans, formal release validation and publication, deployment, synchronization, and managed runtime cleanup. Both high-level shipping workflows report total elapsed time and exit status on success or failure, including early guard failures. Nested timings describe individual components and must not be added to the enclosing stage duration. Timing is informational, does not record command arguments, and never replaces validation or changes the existing reuse decisions. Existing CodeQL SARIF reuse and image-skip messages explain when those operations are reused or unnecessary. Recovery stages can be timed independently; use `make workflow-status` before resuming.

The required PR validation job runs on every PR. On same-repository `dev` → `main` or `main` → `dev` PRs where the base is an ancestor of the head and the checkout has the identical source tree, the job may reuse the Go race suite from a successful, merged, same-repository PR within the previous 24 hours. The proof is an immutable, digest-verified artifact of a complete successful validation run, bound to its run attempt, PR head/base, checkout commit and tree, and matching hosted runner image, Go environment and C compiler. Its actual merged tree must match and its merge must be an ancestor of the current head. Missing eligible evidence, changed inputs, fork PRs, unknown metadata, lookup failures or timeouts trigger normal `make check`. Reused validations cannot publish new race evidence. All other checks (including base-sensitive formatting), the required PR job, exact-revision CodeQL, image verification, and merge safeguards still run normally. Local `make check`, `make validate` and `make validate-all` always run the race suite; `check-pr-common` is the internal CI target used only after verification.

Successful local `make test-race` runs on a clean committed tree record short-lived evidence in the current worktree's Git metadata directory. Ordinary `make check`, `make validate` and `make validate-all` still run the race suite. During guarded formal release validation only, the race suite may be reused when the earlier revision is an ancestor of the release revision, the exact tracked tree and local build/test environment match, the host and Go/C toolchains match, Go module verification succeeds, and the evidence is no more than 24 hours old. Dirty or indirect source inputs, ignored Go sources, external module replacements, nonstandard Go flags/workspaces, changed inputs, missing evidence, or verification errors require normal validation. Only race results are reused; ordinary Go tests, browser checks, vulnerability scanning, local CodeQL, formatting, GoReleaser validation and release/merge guards still run. Evidence contains a fingerprint rather than environment values, is local to the worktree, and is invalidated when another race run starts.

Go emits a new temporary build-directory suffix in its generated compiler path-mapping flag on each invocation. The local evidence fingerprint normalizes only that random numeric suffix, retaining the parent directory, destination, all other flags, and the complete remaining environment and toolchain identity. `make race-evidence-status` checks whether a receipt is currently eligible without rerunning tests. Capture failures report the stage and a sanitized reason; changed fingerprints and missing receipts still require full validation.

### Reviewed release notes

Use `make release-notes-next` to inventory changes before writing notes. It refreshes the fork and upstream references, finds the previous published formal tag on stable, and shows substantive commits across current branch, stable, and both dev refs. Separate sections identify parked commits, already promoted changes, staged and unstaged paths, and untracked source candidates. Git ignores and generated release and browser runner paths are excluded from the untracked list. The report omits merge subjects and includes net tree changes so merge resolutions can still be reviewed. Upstream commits absent from all inspected refs appear in a pending section outside the candidate inventory.

Write user-facing Markdown grouped by changes users can recognize, and call out migration steps or compatibility changes where applicable. Preview the reviewed file using `make release-notes-preview RELEASE_NOTES_FILE=/path/to/reviewed.md`. The file must contain visible UTF-8 Markdown, fit the pinned GitHub publisher's 125,000-byte limit and render within the announcement's 128 KiB HTML limit. Keep the detailed PR description in its own `BODY_FILE`. Shipping snapshots the notes before changing branches or updating remotes. It cleans up the temporary copy and retains the original reviewed file.

The annotated formal tag retains its release, upstream, and fork revision fields. The reviewed Markdown is base64-encoded in a versioned field with a SHA-256 checksum so line endings and trailing whitespace survive tag annotation. The release workflow verifies the tag and its content, then seeds the existing GoReleaser draft with those bytes. GoReleaser v2.18.1 adds a newline to its generated release body even when passed custom notes. Its `keep-existing` mode preserves the verified draft body while GoReleaser publishes the release and its assets. The workflow also supplies `--release-notes` so GoReleaser skips Git changelog generation.

After tagging, resume with `make release-finish` or use `make release-retry` to rerun an unsuccessful matching job. The tag supplies the notes even if the source file was edited or removed. A GitHub draft or published release whose body differs from the tag stops verification. Inspect the tag and the exact release record before retrying. Before a tag exists, provide the reviewed file again when resuming. Historical pre-policy releases through `v0.8.8-samcro1967.r003` remain eligible for the established historical workflow.

When the release is already published, a retry can skip GoReleaser only if GitHub records a successful publisher step in a prior attempt of that same release run for the exact revision. A failed or skipped publisher, or unavailable Actions evidence, stops recovery. Review the original run's asset and image stages before deciding how to recover a published release without publisher completion evidence.

Release completion and direct production deployment require the exact published notes and a successful formal release workflow for the same tag and SHA. Missing or unavailable verification stops formal production deployment before Docker operations. Development image deployment and non-runtime shipping retain their separate workflows.

Run `make release-engineering-check` for isolated workflow regressions and `make release-announcement-check` for desktop, tablet and mobile Chromium qualification in light and dark. Set `GLANCE_RELEASE_SCREENSHOTS` to an absolute output directory to capture the announcement, scrolled content and acknowledgment failure for each viewport and theme.

`make release-finish` remains the guarded formal-release stage for `main`: it performs release validation and tag creation, watches the formal release workflow, and reports release and deployment status. When invoked by itself it intentionally does **not** deploy production. `make deploy` remains the guarded production-deployment primitive, while `make deploy-finish` is the recovery/resume stage that deploys an already released `main`, synchronizes `main` back to `dev`, and performs final verification. The high-level `make ship` workflow intentionally composes these guarded stages and is therefore the explicit end-to-end path that crosses the production boundary.

`make check` runs the standard fast local pre-pull-request validation suite, including tests, race detection, build, formatting and whitespace checks, documentation contracts, correctness-oriented Go static analysis through `make lint`, and frontend architecture auditing through `make frontend-audit`, which enforces semantic theme and frontend diagnostic ownership contracts. The lint policy uses a pinned golangci-lint release and deliberately emphasizes correctness-oriented analyzers rather than style-only churn.

`make validate` is the authoritative comprehensive release-gate validation and extends `make check` with deterministic browser regression testing through `make frontend-check`, visual QA contract validation through `make visual-check`, and Go vulnerability analysis through `make vuln`. It then runs `make config-editor-check` using the same browser runner with the editor fixture. Serial execution keeps the runner’s test port and cleanup isolated. `make config-editor-docker-check` separately qualifies Docker bind mounts and Caddy for environments that provide them.

For ordinary browser qualification without provider credentials, set
`ATMOSPORE_API_KEY=visual-synthetic-placeholder` and
`GITHUB_TOKEN=visual-synthetic-placeholder` in the test command environment.
The ordinary fixture needs both variables to resolve its configuration. Tests
use local fixture services and can tolerate unsuccessful live provider fetches.
The editor gallery and registry use their own synthetic profile fixtures.

`make config-editor-ux-check` exercises a synthetic Hearth-style page with
three medium columns, uneven widget density, nested groups, stacks, a split
column, and an empty column. It verifies the workspace in both themes at six
viewport sizes, keyboard pane resizing, pane restoration, column focus,
readable composition, contextual actions, draft undo and redo, ungrouping and atomic movement. Set
`GLANCE_EDITOR_SCREENSHOTS` to capture its review images. The target also runs
as part of `make validate`. The full editor gallery and registry remain
available through `make config-editor-gallery` and
`make config-editor-registry-check`.

Use `make config-editor-refinement-check` for draft recovery after interrupted
capability requests, scoped Layout expansion, mobile Settings navigation and
large Bookmark and Monitor collections. Set `GLANCE_EDITOR_MEASURE_ONLY=1`
with that target to measure scoped transitions and disclosure on the synthetic
800-clock fixture. Set `GLANCE_EDITOR_RECORDINGS` to an output directory to
record the editor, Hearth or refinement browser checks with Playwright.

`make validate-all` extends that release gate with informational Go coverage, frontend execution coverage, benchmarks, Lighthouse analysis and the runtime performance check for deeper engineering analysis. The ordinary Go test suite runs once with coverage instrumentation and reports its profile; the independent Go race suite, YAML parser tests and focused browser checks still run. Standalone `make test`, `make check`, `make validate` and formal release validation retain their ordinary uninstrumented Go test pass. Standalone `make coverage` remains available, stops on test or report failure, refuses to overwrite existing profiles and removes only the temporary profile it created. Those measurements and Lighthouse scores do not become release thresholds merely by participating in the aggregate target.

Go regression fixtures that exercise configuration activation with signed sessions reuse synthetic bcrypt hashes at the normal bcrypt cost instead of hashing the same plaintext credentials on every activation. Dedicated plaintext authentication and secret-redaction coverage remains in place. The idle SSE heartbeat regression uses a short injected interval while the production handler retains its 30-second interval. Independent capability-enumeration subtests and selected stateless utility tests run concurrently using Go test parallelism. Scale fixtures, capacity limits, race detection and regression assertions remain unchanged.

`make validate-all` emits `[validate-timing]` start and end records for major validation stages, with fixed stage labels, elapsed seconds and the original command exit status. The timing output uses the existing shipping timer without changing the validation graph, running additional tests, exporting timing variables into test processes, or changing release thresholds. Browser stages include their runner setup and cleanup. Minor orchestration overhead is not measured separately; use `time make validate-all` for the overall wall-clock duration. Ordinary standalone validation and shipping retain their existing behavior.

`make lighthouse` can also be run independently against the deterministic test instance. It reports Lighthouse category scores and accessibility findings for engineering visibility, uses the maintained Chrome/test-instance infrastructure, and cleans up its temporary report and test runtime when complete.

Deterministic browser regression testing validates page recovery, desktop and mobile behavior, theme interaction, live replacement, disclosures, contained frontend failures, and authentication recovery against an isolated test instance. `make frontend-coverage` executes the maintained main frontend browser runner with native Chromium/V8 coverage enabled and reports named-function execution for Glance-owned JavaScript. `make validate-all` collects and reports that coverage during its existing frontend regression pass instead of rerunning the same browser suite; standalone `make frontend-check` and ordinary release validation retain the uninstrumented pass. Login-return, both to-do persistence modes, visual contracts, and configuration-editor browser checks remain independent and required. The coverage runner uses a private temporary directory and reports results before cleaning it up. Modules not loaded by the instrumented pages are reported separately rather than being included in the execution denominator. The result is informational coverage for identifying meaningful frontend test gaps; it is not line, statement, or branch coverage and does not enforce a percentage threshold. Repeated test targets are available for concurrency-sensitive or high-risk changes where a single successful test execution may not provide sufficient confidence.

For interactive development and browser validation, `make test-instance-start` builds the current source tree and starts an isolated Glance instance on port `18080` using `test-instance.yml`. The test configuration is a maintained regression and visual environment rather than a disposable minimal configuration. It exercises all registered widget types, hierarchical widget defaults and overrides, built-in and configured themes, semantic presentation components, and layout composition. Provider-backed widgets use real production provider data by default when that is feasible and safe, while deterministic fixture responses remain available for stable automated cases, failure modes, edge cases, or providers that cannot reasonably be exercised live. `make test-instance-status` reports both process and HTTP health, while `make test-instance-stop` stops the isolated environment and removes runtime artifacts while preserving the maintained test configuration.

The test-instance lifecycle also owns a deterministic local fixture API used by visual and Extension testing. `make test-instance-fixture-start` starts the fixture server on port `18089`, verifies its health, and records its process and log state; `make test-instance-fixture-stop` removes that runtime state. Starting the test instance automatically starts the fixture first, startup failures clean up the fixture, status reports both services, and stopping the test instance stops both. The fixture server is therefore infrastructure owned by the Makefile lifecycle rather than by individual screenshot scripts.

The repository also maintains a canonical visual QA system under `testdata/visual`. Every registered widget is classified in the visual gallery and mapped to an isolated canonical screenshot. Dedicated fixture pages cover widget families, themes, composition, and documentation examples. `make visual-check` validates registry completeness, widget screenshot coverage, visual-page configuration, and documentation-image ownership. `make visual-screenshots` captures the canonical desktop QA set, including page and isolated-widget screenshots. `make visual-screenshots VIEWPORT=mobile` captures full 430x900 mobile viewports for pages and mapped widgets, including mobile column and navigation states, without replacing canonical desktop artifacts. The screenshot and documentation workflows also support `VISUAL_DASHBOARD=<name>` or `VISUAL_PAGE=<slug>` for focused development runs. Selectors are validated and mutually exclusive, and focused runs preserve artifacts outside the selected scope while unqualified commands retain complete release-validation behavior.

Documentation screenshots use the same maintained browser-validation pages instead of being maintained as unrelated hand-created images. Desktop widget documentation captures isolate the widget element; mobile widget documentation captures preserve the full 430x900 viewport and its surrounding dashboard context. Provider-backed widget screenshots use real production provider data by default when feasible and safe; deterministic fixtures remain appropriate when stable or non-public data is required. Browser-managed documentation images live in stable `docs/images/widgets`, `docs/images/pages`, and `docs/images/themes` namespaces, while instruction images that cannot be generated from the Glance test environment remain statically managed under `docs/images/instructions`. `make visual-docs` generates browser-managed documentation images into staging, `make visual-docs-promote` promotes the generated set into the documentation tree, and the visual contract verifies that every referenced documentation image exists and that no unmanaged image remains in the managed namespace. `make visual-all` captures canonical visual QA and stages browser-managed documentation images in one browser run. `make visual-final` is the normal finalization workflow: it performs that single aggregate capture, promotes the resulting staged documentation images, and verifies the final visual contract without recapturing the same screenshots through separate component targets. This keeps widget documentation, theme examples, screenshots, and the actual current UI synchronized as the presentation system evolves.

Production-runtime browser validation uses the isolated port 18080 while
preserving the running production container. The `test-prod-start` target
builds the current source into a local test image using
`TEST_RUNTIME_CONTAINER` as its runtime reference.

Isolation is mandatory. Configuration and recovery storage are private and
writable, shared assets are read-only, and the container runs as the invoking
non-root UID and GID with all capabilities dropped and no new privileges.
Production configuration and containers remain unchanged.

The local, private `test-prod.yml` overlay is applied automatically when
present. Startup without an overlay is supported. Set
`TEST_PROD_CONFIG_APPEND_FILE` to select another overlay; an explicitly
selected missing or invalid file fails preparation before the image build.
Frontend diagnostics and proxy awareness default to enabled.
`TEST_PROD_HTTPS` defaults to false.

Use `make test-prod-status` to inspect the runtime and `make test-prod-stop`
to remove its container, local image, and private storage.

Run `make test-prod-config-refresh` to reapply the overlay and Makefile
overrides to the private baseline while the test container is running.
Refresh preserves edited include files, takes the transaction lock, and
atomically replaces the prepared root configuration. Preparation failure
leaves the existing root unchanged.

`test-prod.yml` is additive by default. Add new root keys or add properties
inside existing block mappings, using the same indentation as the target
mapping. A scalar, sequence, null value, or flow mapping already present in the
source cannot be replaced or extended by the overlay. Existing Makefile
overrides for server booleans and resource-proxy still apply first. For example,
to enable the inspector in the test container, add the following to the
private overlay and put the desired grants under `auth.config-inspector`.

```yaml
server:
  config-inspector:
    enabled: true
```

See [Configuration inspector](configuration.md#configuration-inspector) for
the grant format. Edit the overlay and run `make test-prod-config-refresh`
after each grant change. Removing a grant from the overlay removes it from
the prepared configuration on refresh.

The production-runtime test also supports explicit replacements in the private
overlay. List the complete properties under top-level `test-replace` and supply
the full replacement values at their normal YAML locations. The allowlist is
`server.config-inspector.editor`, `server.trusted-proxies`, `auth.config-inspector`,
`auth.config-inspector-writers`, and `auth.guest`. A listed property with no
source value is added. Missing overlay values, duplicate declarations, and
ambiguous source ownership fail preparation. The helper consumes `test-replace`
before publishing the YAML. Replaced entries use the overlay's formatting and
contents, including its choices about comments inside the replaced value.
Use the same indentation as the destination mapping.

Declare only the entries that the isolated test needs to control. For example,
replace the whole editor mapping to use a test HTTPS origin and an explicitly
approved HTTP origin without inheriting the production `origin`.

```yaml
test-replace: [server.config-inspector.editor]
server:
  config-inspector:
    editor:
      enabled: true
      allow-insecure: true
      origins: [https://glance-test.example, http://glance-test.lan:18080]
      recovery-directory: /app/config-editor-recovery
      coordination: cooperative
```

Let existing settings such as `auth.secret-key`, existing local users, and
`server.config-inspector.enabled` inherit when their production values are
appropriate. Add distinct test users and OIDC settings where absent. Replace
the inspector or writer grant mapping only when the test needs a different
complete grant list. HTTPS, proxy enablement and frontend diagnostics remain
Makefile-managed. Run `make test-prod-config-refresh` to reapply the overlay. The running container and its private writable mounts
are checked before the helper may replace a property. The refresh takes the
test transaction lock before preparing the new root.

For live editor acceptance, use `make test-prod-start` or
`make test-prod-restart`. Both enforce isolation and enable proxy support by default. Use `make test-prod-status` and
`make test-prod-stop` for the same container. Keep the test site's
HTTPS origin and explicit trusted proxy in the private overlay. Set
`server.config-inspector.editor.recovery-directory` to
`/app/config-editor-recovery` and give the selected local and verified OIDC
accounts writer grants. These include inspector access. Give a writer a
separate inspector grant to retain read-only access after writer revocation.
For direct HTTP and proxied HTTPS origin acceptance using isolated fixtures,
run `make config-editor-origins-check`. See the [configuration editor
setup](configuration.md#configuration-editor-api) for the opt-in and proxy
requirements.
The production-runtime test uses the invoking
non-root UID and GID, private writable config and recovery directories, a
private copy of the reference's separately mounted `.env`, and read-only
reference assets and time settings. The test container keeps the same name,
port, and networks. The protected recovery directory and generated config
are removed by `test-prod-stop`.

To exercise the production-derived editor, run `make test-prod-editor-acceptance`
while the isolated instance is running. The target reuses the test editor’s
configured HTTPS route and the existing Playwright browser. Set these values
in the private `.env.test` file:

```makefile
TEST_EDITOR_URL = https://editor-test.example
TEST_EDITOR_USERNAME = local-test-writer
TEST_EDITOR_PASSWORD = private local test password
```

Use a local account with a writer grant in the isolated configuration. The
acceptance tool signs in through the verified published loopback port and
uses the issued session in memory. It compares the HTTPS and loopback accepted
snapshot revisions before editing. The default live status bar page is
`News`. Set `TEST_EDITOR_NEWS_PAGE` if your private configuration names it
differently. The isolated instance must already be running, so the target can
preserve the current private config and reuse the existing Caddy route.

Acceptance opens the management menus and creation pickers, stages and
discards a draft, and applies a uniquely named clock micro-widget. The runner
extracts that clock into a new include, verifies the new file and original
source bytes, and inlines the reference while preserving the fragment. It
then cleans up the disposable fragment and removes the clock. It checks
activated revisions, original status bar ordering, and exact restoration of
the isolated configuration bytes and permissions. On a browser failure it
retries removal only when it can prove the remaining change is the disposable
clock insertion. It retains the isolated instance for investigation if cleanup
cannot be verified. The emitted diagnostic report contains stage results,
counts, timings and fixed reasons. The report contains no browser trace,
screenshots, configuration values or session state.

Portable fixture checks remain in `make validate`. Run `make test-prod-stop`
before the fixture suite uses the shared test port.

Refresh reapplies the private overlay to the
staged root baseline under the editor lock and preserves edited include
files. Refresh resets edits made to the generated root file. Keep any explicit HTTPS or proxy overrides consistent between startup and refresh. Restart to take a fresh copy of the reference.

The helper uses Glance's YAML parser to locate mappings and verify the
prepared result. It preserves source comments, formatting, line endings,
includes, and variable references outside the explicit overrides and
additions. New entries retain their YAML spelling. The helper checks the YAML
before Glance resolves variables and includes. It rejects duplicate keys,
aliases and tags in the overlay, and edited mappings with ambiguous ownership,
including merge keys, variable-driven keys, or an include that can supply keys
at that mapping level. This includes an unindented include at the document
root. Includes confined to an unrelated subtree remain in place. The helper
rejects a splice if reparsing changes the meaning of an existing or added
value. The Makefile builds the helper with the project's Go toolchain and
reuses the binary across refreshes until its build inputs change.

Performance investigation is supported by `make benchmark`, which executes the maintained Go benchmark suite with memory and allocation reporting, and by `make pprof-capture` and `make pprof-summary` for controlled Go profile collection and inspection against a diagnostics-enabled runtime. These tools complement `make frontend-check` and `make frontend-coverage`: benchmarks and profiles measure backend/runtime behavior, while frontend diagnostics provide browser and end-to-end timing evidence. They are diagnostic and regression-measurement tools rather than additional release gates unless a particular change requires their evidence.

Reliability and performance regression coverage also includes controlled scheduler and failure/recovery soak tests, a provider failure-contract matrix covering cancellation, deadlines, network timeouts, authentication and authorization failures, request failures, rate limiting, server failures, malformed JSON and XML, oversized responses, partial content, and successful recovery, plus Custom API regular-expression cache benchmarks. Refresh fanout is benchmarked through the real scheduler path at 1, 10, 50, 100, and 175 simultaneously due widgets. The maintained 175-widget benchmark remains well below one millisecond per dispatch cycle with about 17 KB allocated, providing evidence that the existing bounded-concurrency scheduler remains appropriate at the fork's current production scale. Regular-expression measurements likewise provide a baseline for cached and continuously changing patterns; no cache-eviction mechanism is introduced without evidence that real template workloads require one.

After changes have integrated into `dev`, `test-container-start` validates the published `ghcr.io/samcro1967/glance:dev` artifact against the same real runtime configuration. It verifies the successful development-image workflow for the current `origin/dev` revision, pulls the development image, starts an isolated container on port 18080, and verifies the expected image and revision. `test-container-status` reports container and HTTP status, while `test-container-stop` removes the isolated container while preserving the pulled image.

The canonical source test, local production-runtime test, and published-development-image test intentionally share port 18080 and are used mutually exclusively. Together they provide source-level validation against real providers and explicit deterministic fixtures where needed, pre-commit validation against the real dashboard, and post-integration validation of the exact published development artifact.

`make test-all-stop` is the aggregate cleanup target for all Makefile-managed development and test runtimes. It delegates to the existing source-test, production-runtime-test, and published-development-image stop targets rather than duplicating their cleanup logic, preserving each lifecycle's ownership semantics. The aggregate target is safe to run when one or more managed runtimes are already absent.

**Configuration editor capability refresh** — Re-evaluates writable filesystem eligibility on each capability request, including repeated requests for the same scope. Preserves edit-context identity, expiration, retained draft handles, and transaction-time filesystem safeguards. Refresh and browser reload reflect permission or metadata corrections without requiring navigation to another scope.

### Phase 4 configuration editor backlog

Use `make config-editor-coverage COVERAGE_FILE=/tmp/glance-editor-coverage.json`
to compare generated property inventories. The inventory classifies schema paths,
including those restricted by canonical validation, source ownership, or policy.
Reflected scalar probes cover discovery and encoding. Candidate mutation tests
compile representative edited sources. Persistence and runtime activation tests
exercise actual writes and accepted configuration generations.

The shared scalar control policy recognizes canonical custom icon fields and
explicitly annotated browser-navigation URLs. Creation and mutation share
these codecs; the metadata does not permit server request destinations.
Optional creation values distinguish omission from an explicit override.
Existing inspector redactions and single-source transaction checks remain
in effect. Nested forms use bounded typed field/value pairs for mappings and
structured collections, including optional and embedded pointers. Shared choice
metadata supplies finite choices to validators and controls. Configured named
theme presets expose their existing child settings, and missing block parents
can be inserted or reset when the source proof permits it. These mechanisms do
not imply complete creation or arbitrary map support. The editor now enumerates
capabilities in the selected Global, dashboard, or page context before applying
the existing budgets. Navigation retains only the current bounded response and
handles for staged edits in the same session and accepted revision; aggregate
requests remain available for diagnostics. Oversized individual contexts still
report truncation.

- Registry-backed nested widget and micro-widget lists use shared catalog references
  and the same typed creation form for append and add-after. A complete ordinary
  literal subtree can be removed when the physical source proof succeeds. More
  complex conditional required inputs, particularly protected request and template
  settings, still need explicit policy and validation metadata.
- Refine broad protected-property rules at each field’s actual security boundary;
  broader URL and other semantic controls require distinct validation policies.
- Ordinary scalar-list creation, insertion and reset share the existing typed
  codecs and source proofs. Registered widget-default mappings can be inserted
  by setting a leaf. Named preset creation/removal requires verified block
  mapping boundaries and excludes built-in names and protected definitions.
  Explicitly annotated ordinary Custom API table, chart and column maps use the
  same named-entry planner. Arbitrary request, template and unknown map shapes
  remain excluded; compact micro-widget presentation maps are canonical-invalid.
  Coverage reporting retains security-protected classifications for credentials
  and executable fields, even within an excluded compact configuration.
  IFrame browser destinations use the strict URL codec. Required media server,
  DNS, ICS and compact collection inputs are reflected in creation forms;
  protected input requirements remain unavailable rather than exposing secrets
  or server request destinations. Compact Custom API requires a primary URL;
  missing requests are recoverable widget errors, not initialization panics.
  HTTP defaults do not dereference an absent primary request on ordinary
  template-only widgets. Nested invalid micro-widgets now contribute source-aware
  recoverable diagnostics to strict validation, just like footer children.
- Global Decorations and footer capacity use the same typed source proofs as
  widget fields and collections. Cache schedules use the canonical cron parser;
  local theme background images and decoration icons use bounded semantic
  codecs. Footer removal accepts only a verified literal generated position,
  not a user-supplied position in the creation form. Registry creation regression
  tests exercise all ordinary and micro-widget types in their respective
  destinations, including inverse source restoration of accepted candidates.
  Alternative required inputs remain subject to canonical validation.
  Analytics, arbitrary provider request maps, filesystem mountpoint keys,
  arbitrary Docker metadata maps, executable templates and resource-proxy
  destinations are not opened by these presentation controls. Route identity
  and security changes retain dedicated policies.
- Verify dense individual-context limits as the supported surface grows, and
  extend creation regression contracts. The inventory protects the 1,729
  previously host-validated supported paths as a regression floor; it is not
  an independent schema or proof that every path is source-writable.
- Expand canonical mutation fixtures by shared validation rules and accepted
  runtime outcomes. Cover valid defaults, rejected values, and protected inputs
  together.

### Bounded multi-source configuration transactions

Existing-source transactions use the shared physical splice planner and one
canonical compile. Ordinary drafts may span eight verified sources; structural
operations remain exclusive, including cross-file column moves and page
membership updates. A version-2 recovery journal retains the complete batch
with per-file identities, preimages and metadata. Same-directory verified
exchanges retain original inodes for safe rollback; the runtime coordinator
publishes only the complete verified candidate. Version-1 records and the
single-file persistence path are retained. Recovery never attempts to guess
an external change. The implicit Default can be materialized when every page
identity and the root insertion point are source-proven. This mechanism does
not authorize include graph changes or executable template authoring.

## Security and dependency maintenance

The fork includes additional security and dependency maintenance beyond functional changes.

- Go and project dependencies are periodically reviewed and updated.
- GitHub Actions dependencies are maintained alongside application dependencies.
- `govulncheck` is used to identify reachable Go vulnerabilities.
- Correctness-oriented Go static analysis is performed through a pinned golangci-lint configuration as part of the standard repository validation contract.
- Container builds upgrade available Alpine packages during the image build so published images receive current package-level security fixes available from the configured Alpine repositories.
- Operational and provider diagnostics are intentionally sanitized to avoid logging authentication credentials, authorization headers, cookies, tokens, configured URLs containing sensitive query parameters, response bodies, or similar potentially sensitive information.
- Forwarded client identity and protocol headers can be restricted to explicitly trusted reverse-proxy addresses and networks, preventing untrusted direct peers from asserting proxy-derived request identity or HTTPS state.
- Glance applies a centralized conservative HTTP response security-header baseline while leaving deployment-specific TLS, framing, content-security, and external-resource policies under operator control.
- Error responses exposed to HTTP clients avoid disclosing internal template-rendering details while retaining actionable server-side diagnostics.
- Failed-login tracking has a bounded client capacity. Expired entries are reclaimed, while active client records are retained so address churn cannot reset their rate limits; new clients receive a retry response when capacity is exhausted.

Security scanning can still report vulnerabilities for which an upstream package or distribution fix is not yet available. The presence of such a report does not imply that the fork contains a project-level fix for the underlying third-party vulnerability.

## Container images

Container images for this fork are published exclusively to GitHub Container Registry.

The development image is:

```text
ghcr.io/samcro1967/glance:dev
```

This mutable tag represents the current integrated `dev` branch. A successful push to the protected `dev` branch automatically builds and publishes this image. Feature branches do not publish container images, and promotion of `dev` to `main` does not by itself publish or move a container tag.

Formal releases publish:

```text
ghcr.io/samcro1967/glance:v<upstream-version>-samcro1967.r<revision>
ghcr.io/samcro1967/glance:latest
```

For example:

```text
ghcr.io/samcro1967/glance:v0.8.5-samcro1967.r001
ghcr.io/samcro1967/glance:latest
```

The versioned tag is the immutable identity of a formal fork release. `latest` identifies the most recent formal fork release and points to the same released image. It is not a development or branch-build tag.

Formal release images are built by GoReleaser for Linux AMD64 and ARM64 and published as multi-architecture manifests. Architecture-specific image tags are used internally to construct those manifests. Formal releases of this fork do not publish standalone binary archives; users requiring a standalone executable can build the fork from source.

Published images contain OCI revision metadata identifying the source commit from which the image was built.

The resulting image lifecycle is:

```text
development branch → dev → ghcr.io/samcro1967/glance:dev

dev → main
       └─ no image publication

main → formal release tag
       ├─ ghcr.io/samcro1967/glance:v<version>-samcro1967.r<revision>
       └─ ghcr.io/samcro1967/glance:latest

formal release → guarded production deployment

main → dev synchronization
       └─ restores the post-release long-lived branch relationship
```

## Production deployment safeguards

The repository includes Makefile-based deployment tooling intended to make deployments reproducible and to ensure that production receives only a formal fork release.

`make deploy-status` performs a read-only comparison of the current source branch and revision, the locally available `ghcr.io/samcro1967/glance:latest` image and its source revision, and the currently running production container and its source revision.

`make deploy` performs a guarded production deployment. Before changing the running service it:

1. requires deployment from `main`;
2. requires a clean source working tree;
3. refreshes `origin` and requires local `main` to exactly match `origin/main`;
4. pulls `ghcr.io/samcro1967/glance:latest`;
5. reads the image's OCI source revision;
6. requires the released image revision to exactly match the source repository's current `main` revision; and
7. refuses to recreate the production service if those revisions differ.

After the image passes validation, the deployment recreates only the Glance Compose service and verifies that the running container reports the expected source revision, uses the exact validated image, the local Glance HTTP endpoint becomes ready, and recent container logs are available for immediate inspection.

Both production and development deployments use the existing `/api/healthz` endpoint for readiness verification. A successful HTTP 200 response is required; authentication redirects and recovery-mode responses do not indicate readiness. The `DEPLOY_URL` Makefile override can select the health endpoint for deployments using a different port or base URL.

Because `latest` moves only when a formal release is created, this revision check also prevents an unreleased `main` revision from being deployed. If `main` has advanced beyond the most recent formal release, production deployment remains blocked until that revision has completed the formal release process.

## Upstream compatibility and maintenance

The fork continues to track the upstream Glance repository while treating upstream compatibility as an explicit architectural constraint rather than requiring the fork's internal implementation to remain identical to upstream.

Existing upstream Glance configurations are intended to continue working without migration. Fork-specific configuration is generally optional and additive, and existing behavior is preserved when new functionality is omitted unless a documented correctness or reliability change intentionally alters it.

Upstream changes are reviewed before integration rather than being automatically applied to production. The expanded regression, race-detector, browser, visual, static-analysis, and vulnerability-validation infrastructure makes it easier to evaluate future upstream changes while protecting fork-specific functionality, architectural contracts, and previously fixed defects.

Where functionality in this fork originates from an existing upstream pull request or another Glance-derived project, the corresponding source is identified in this document. Other changes were developed specifically for this fork based on functionality or reliability requirements encountered while operating it.

Upstream issues, discussions, and pull requests relevant to fork implementations are referenced within this repository for provenance and traceability.

The fork intentionally avoids unnecessary divergence from upstream. Production changes are made when they provide required functionality, address an observed defect, improve operational reliability or maintainability, establish a useful shared architectural contract, or provide meaningful regression protection. Areas that are functioning correctly are generally left unchanged rather than modified solely to increase test coverage or introduce speculative abstractions.

This allows the implementation to evolve substantially where justified without unnecessarily creating a configuration or user-experience boundary between upstream Glance and this distribution.

### Issue reporting and upstream attribution

Report bugs affecting this fork through the [fork issue tracker](https://github.com/samcro1967/glance/issues/new/choose), using the existing bug-report template and including the running fork version, relevant configuration, reproduction steps, and diagnostic evidence where available. Feature requests should use the corresponding feature-request template.

Issues confirmed to affect upstream Glance independently of fork-specific functionality may also be relevant to the [upstream issue tracker](https://github.com/glanceapp/glance/issues). Reference existing upstream issues or pull requests when applicable, while keeping fork-specific regression reports and implementation discussions in this repository.

Security vulnerabilities should be reported privately through the repository security-reporting process rather than disclosed in public issues.

## Current stability

The fork has undergone a focused stabilization and architectural consolidation effort covering configuration handling, application lifecycle behavior, widget refresh and recovery, provider failure handling, HTTP infrastructure, frontend lifecycle ownership, live updates, concurrency, shutdown and reload behavior, diagnostics, security, regression testing, CI validation, and production deployment.

Core architecture has been consolidated around explicit ownership boundaries while preserving existing behavior. Configuration compilation owns ordinary configuration validation and routing normalization before application construction; widget construction and type-specific capability metadata share a single explicit registry; equivalent keyed provider resources use shared cache, request-coalescing, generation-independent shared-fetch ownership, caller cancellation, and idle-retention mechanics while resources with different semantics remain independent; Calendar and ICS Events share common ICS source-default and event-ordering mechanics while retaining widget-specific behavior; refreshable widgets share common failure, degraded, partial-content, cancellation, retry, stale-content, recovery, and committed-render-snapshot semantics; and browser initialization distinguishes content-root lifecycle ownership from page-global lifecycle ownership so live replacement does not create parallel frontend implementations.

The stabilization process included targeted race-detector testing and repeated execution of concurrency-sensitive tests. Multiple defects discovered during this work were first reproduced through regression tests and then corrected, leaving those tests in place to protect against recurrence.

The codebase is now treated as a production baseline rather than an active stabilization project. Runtime failures and degraded states use a common lifecycle contract, exception-oriented logging surfaces actionable state transitions without routine refresh noise, authenticated in-memory diagnostics provide current refresh, scheduler, and configuration-reload state for operational investigation, correctness-oriented static analysis provides another pre-integration defect boundary, and deterministic browser, visual, frontend-coverage, and Lighthouse tooling provide additional evidence about user-facing behavior.

Future changes are expected to focus on required functionality, observed production defects, worthwhile upstream changes, dependency and security maintenance, maintainability improvements supported by concrete evidence, and regression protection for newly discovered issues.

The intent is to keep the fork maintainable, transparent, upstream-compatible, and operationally dependable while allowing its internal architecture to evolve where doing so provides demonstrated value.

See the [configuration documentation](configuration.md#configuring-glance) for details on using the additional widgets and functionality.

## Seasonal decorations

[Decorations](decorations.md) add opt-in viewport lights and footer artwork,
with built-in designs, custom shared-icon references, and browser-local annual
scheduling. Presets live in an embedded YAML catalog; Twemoji extends the shared
icon resolver without bundling artwork or an additional JavaScript library.
Decoration timers belong to the page lifecycle, not the widget scheduler.

---

[Glance README](../README.md) · [Contributing](../CONTRIBUTING.md) · [Configuration](configuration.md) · [Widgets](widgets.md) · [Back to top](#about-this-fork)

## Retired Reddit and Playwright integration

The fork removes the native Reddit widget, its authentication, proxy and browser session code, runtime Chromium CDP integration, and RSS `use-playwright` option following continuing Reddit access failures. The configuration editor, defaults, documentation and visual fixtures no longer advertise these features. Ordinary HTTP RSS, existing shared forum widgets, and development-only Playwright browser testing remain supported. See [migration instructions](configuration.md#retired-integrations).

Upgrade compatibility: known retired configuration is recognized independently of the active widget registry and editor schema. The compiler ignores legacy Playwright settings, Reddit defaults and provider profiles, and the retired RSS feed flag without making the editor read-only; remaining Reddit widgets retain an error placeholder without active retrieval or editable properties. Retirement diagnostics identify source locations without values or secrets. The variable expansion path skips only source-proven retired scalar tokens, rechecks their context after expansion and retains strict validation for active settings and shared aliases. Editor transactions preserve the original retired YAML and continue enforcing all existing authorization and source-proof checks.

Historical attribution: the retired native widget previously included clickable thumbnails adapted from [grayespinoza/glance commit 6c055fea](https://github.com/grayespinoza/glance/commit/6c055fea), and proxy challenge routing addressing [upstream issue #1016](https://github.com/glanceapp/glance/issues/1016).

## CodeQL security validation

The repository-managed CodeQL workflow analyzes Go, JavaScript/TypeScript,
Python and GitHub Actions. It runs on pull requests targeting `dev` or
`main`, pushes to those branches, and the scheduled default-branch scan.

The existing `Validate` workflow remains required. The shared `pr-watch`
and `pr-merge` targets additionally verify successful CodeQL analysis for
the current pull request revision. Merges are bound to the verified head
commit. Missing, failed, cancelled or stale analysis must not be treated
as successful security validation.

GitHub code scanning rules enforce security finding thresholds on the
protected integration and production branches. Successful analysis alone
does not establish that existing security alerts have been resolved.

Run `make pr-security-check` for the security orchestration regression
suite. This suite is also included in `make check`. The
`CODEQL_WAIT_TIMEOUT` Makefile variable controls the analysis readiness
wait in seconds and defaults to 3600.

Do not dismiss findings, exclude affected source files or reduce scanner
coverage to obtain a passing security check. Investigate findings and
verify corrections against fresh analysis results.

### Local development gate

Local CodeQL uses the same four languages and the bundle's default code-scanning
suites. It blocks medium, high and critical security findings and error-level
non-security findings. Lower-severity findings are shown in the terminal. The
public GitHub repository is eligible to use CodeQL without additional licensing
charges under the [GitHub CodeQL terms](https://github.com/github/codeql-cli-binaries/blob/main/LICENSE.md).

On Linux x86-64, use Python 3.11 or newer, Git, curl, tar, taskset and the
Go version from `go.mod`. Permit HTTPS access to GitHub's release assets
and to the public Go module proxy and checksum database.

```sh
make codeql-install
make codeql-status
make codeql-check
make codeql LANGUAGE=go
make codeql
```

Use `LANGUAGE=javascript-typescript`, `LANGUAGE=python` or `LANGUAGE=actions`
to investigate a single language. Git-index paths define the snapshot. Stage
new source files you intend to ship before scanning them. For indexed files the
scanner takes working-tree bytes, so regular unstaged edits are included. Keep
deployment files, local credentials and generated output outside the Git index.
Snapshot and scan subprocesses use a private directory and isolated caches.
Git-linked submodules and symbolic links require an explicit scoping decision.
Run the gate on source you trust. Go autobuild runs repository build
commands with the development user’s permissions. The scan verifies the
indexed snapshot and permits local Go replacements only inside that snapshot.
Go autobuild can normalize module files in the isolated snapshot. The runner
records changed module-file digests and restores the input before the other
language scans.

`make check` runs the tooling tests. `make validate` requires successful
analysis for all four languages. `make push` checks the clean candidate
before transmitting its exact commit, and `make pr-create` rechecks the
candidate before invoking GitHub. A complete result can be reused when source,
index, scanner, policy, toolchain and analysis settings match, and each SARIF
checksum and required analysis category can be verified. GitHub still scans
the PR merge revision and enforces the protected-branch policy.

Read the language, rule, severity and file location printed for each finding.
Exit 1 from the scanner script means findings blocked the gate. Exit 2 means
analysis could not be verified. Fix the affected source and run the gate
again. Accepted findings identify their historical alert number. The local
exception file binds each entry to one rule, path, CodeQL fingerprint and the
hashes of the source that justifies it. Reported code-flow locations must also
match. Context changes, duplicate findings or
new sinks require review. Full scans flag historical entries that no longer
match. Local reports stay on the development machine.

The default is two CPUs, a 3072 MiB CodeQL memory budget and a 3600-second
deadline per extraction or analysis command. Set `CODEQL_THREADS`,
`CODEQL_RAM` (MiB), and `CODEQL_TIMEOUT` (seconds) as Make variables.
CPU affinity limits child processes. The scanner's memory budget controls its
query engine and is advisory for subprocesses. Leave at least 3 GiB free on
the cache filesystem before installation or a fresh scan. Databases are
removed after each language by default. Set `CODEQL_KEEP_DATABASES=1` to run
a fresh scan and retain databases for inspection. `make codeql-clean`
clears this checkout's reports, databases and Go caches and keeps the shared
bundle installed. Storage is under `glance-local-codeql` within
`${XDG_CACHE_HOME:-~/.cache}`. Different worktrees have separate analysis
directories. Operations in the same worktree take an exclusive lock.

The pinned bundle and query-pack versions are visible in `make codeql-status`.
For upgrades, compare the CLI version reported by the GitHub job, review the
official release, update the version, asset digest and query-pack inventory in
`scripts/local_codeql.py`, then reinstall and rerun all four analyses. Review
extraction coverage, rule changes and exception identities before accepting
the upgrade. GitHub's v4 action can roll forward independently. Local Go
autobuild uses the repository's Linux/amd64 toolchain, including
`third_party/yaml.v3`. Both standalone and automatically managed Go
toolchains are supported. The exact version required by `go.mod` is
resolved before analysis, then executed directly with automatic toolchain
switching disabled. The selected toolchain is included in analysis
provenance and rechecked before accepting results. GitHub also supplies event metadata, hosted build
dependencies and service-side alert state. Compare scanner versions and query
inventories before treating differences as regressions.
