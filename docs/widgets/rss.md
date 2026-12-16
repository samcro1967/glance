# RSS

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Display articles from one or more RSS or Atom feeds, with list and card layouts for different dashboard sizes.

## Quick start

```yaml
- type: rss
  title: News
  feeds:
    - url: https://feeds.bloomberg.com/markets/news.rss
      title: Bloomberg
    - url: https://moxie.foxbusiness.com/google-publisher/technology.xml
      title: Fox Business
```

![RSS widget](../images/widgets/rss.png)

**Mobile preview:**

![Rss mobile preview](../images/widgets/mobile/rss.png)

## Styles

The RSS widget supports four layouts:

- `vertical-list` — compact list suitable for full and small columns
- `detailed-list` — article summaries suitable for full columns
- `horizontal-cards` — horizontally scrolling cards suitable for full columns
- `horizontal-cards-2` — alternate horizontal card layout suitable for full columns

### Vertical list

![RSS vertical-list layout](../images/widgets/rss-vertical-list.png)


### Detailed list

![RSS detailed-list layout](../images/widgets/rss-detailed-list.png)


### Horizontal cards

![RSS horizontal-cards layout](../images/widgets/rss.png)


### Horizontal cards 2

![RSS horizontal-cards-2 layout](../images/widgets/rss-horizontal-cards-2.png)


## Configuration

| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `style` | string | no | `vertical-list` |
| `feeds` | array | yes | — |
| `thumbnail-height` | float | no | style default |
| `card-height` | float | no | style default |
| `limit` | integer | no | `25` |
| `include` | array of strings | no | — |
| `exclude` | array of strings | no | — |
| `preserve-order` | boolean | no | `false` |
| `sort` | string | no | `chronological` |
| `rarity-base` | float | no | `72` |
| `rarity-exponent` | float | no | `2.5` |
| `single-line-titles` | boolean | no | `false` |
| `collapse-after` | integer | no | `5` |

All widgets also support the [shared widget properties](../widgets.md#shared-properties).

### `limit`

Sets the maximum number of articles displayed across the configured feeds.

### `collapse-after`

Sets how many articles are visible before the **SHOW MORE** control appears. Set it to `-1` to disable collapsing.

### `preserve-order`

When `true`, articles retain the order supplied by the feeds instead of being sorted by publication time. When combining large feeds, consider setting a per-feed `limit` so one feed does not dominate the result.

### `sort`

Controls article ordering when `preserve-order` is `false`:

- `chronological` (default): newest articles first.
- `rarity`: boosts articles from less frequently posting feeds using the median gap between returned publication dates. Feeds with only one article assume a 24-hour posting interval.
- `tier`: sorts feeds by configured integer `tier` (lower first), newest first within each tier; feeds without a tier appear last.

`preserve-order: true` takes precedence over `sort`. Sorting is applied before the widget's overall `limit`. Feed-level `limit` still restricts which articles enter the sort.

### `rarity-base`

For `sort: rarity`, the posting interval in hours that receives neutral weighting (default `72`). Zero selects the default.

### `rarity-exponent`

For `sort: rarity`, controls how strongly posting frequency changes ranking (default `2.5`). Zero selects the default.

Example:

```yaml
- type: rss
  sort: tier
  feeds:
    - url: https://example.com/important.xml
      tier: 0
    - url: https://example.com/other.xml
      tier: 1
```

### `single-line-titles`

Truncates article titles to one line when `style` is `vertical-list`.

### `thumbnail-height`

Overrides the thumbnail height for `horizontal-cards`. Values are measured in `rem`. When omitted, the built-in style determines the height.

### `card-height`

Overrides the card height for `horizontal-cards-2`. Values are measured in `rem`. When omitted, the built-in style determines the height.

## Feed configuration

Each entry in `feeds` supports its own request and presentation options.

| Property | Type | Required | Default | Notes |
| --- | --- | --- | --- | --- |
| `url` | string | yes | — | Feed URL |
| `title` | string | no | feed title | Overrides the title supplied by the feed |
| `hide-categories` | boolean | no | `false` | Applies to `detailed-list` |
| `hide-description` | boolean | no | `false` | Applies to `detailed-list` |
| `limit` | integer | no | — | Maximum articles from this feed |
| `include` | array of strings | no | — | Additional feed-specific required words or phrases |
| `exclude` | array of strings | no | — | Additional feed-specific excluded words or phrases |
| `tier` | integer | no | — | Feed priority for `sort: tier` (lower first) |
| `item-link-prefix` | string | no | — | Prefix for relative item links |
| `thumbnail-link-prefix` | string | no | — | Override prefix for root-relative thumbnail links |
| `timeout` | duration | no | inherited | Request timeout |
| `allow-insecure` | boolean | no | `false` | Allows invalid or self-signed certificates |
| `headers` | map | no | — | Additional HTTP request headers |
| `basic-auth` | object | no | — | HTTP Basic Authentication credentials |
| `use-playwright` | boolean | no | `false` | Fetch supported Reddit Atom feeds through Chromium |

### Article filtering: `include` and `exclude`

Both fields are optional at the widget and per-feed levels. Each is a YAML list of literal words or contiguous phrases, matched case-insensitively against the article title, description/content, and categories (not the article URL). HTML markup is removed before comparison. A phrase must occur in order; it is not a search expression or regular expression. The beginning and end of a word or phrase are respected, so `go` does not match `google`. Punctuation is literal: `C++`, `C#`, `.NET`, `AT&T`, and `self-hosted` require no regex escaping. Quote YAML-sensitive strings as needed.

Within each include list, **any** matching entry is sufficient; the same OR semantics apply to exclude lists. An article must satisfy *each configured include level* (widget and feed), and **any exclude match rejects it**, even when an include also matches. An omitted include list imposes no restriction. With neither property configured, behavior is unchanged. Filtering occurs before the per-feed article limit and before aggregate sorting and limits; excluded entries do not occupy those slots.

```yaml
- type: rss
  title: Technology
  include:
    - Docker
    - Linux
  exclude:
    - sponsored
  feeds:
    - url: https://example.com/security.xml
      include:
        - security
        - release
      exclude:
        - beta
    - url: https://example.com/general.xml
      exclude:
        - advertisement
```

In this example, the first feed requires either Docker or Linux **and** either security or release; neither sponsored nor beta may match. The second feed requires Docker or Linux and rejects sponsored or advertisement. Changes are applied to newly refreshed content through the existing RSS lifecycle. No new network requests, authentication, or publishing endpoints are introduced.

### Per-feed `limit`

Limits the number of articles accepted from a specific feed. This is useful when one high-volume feed would otherwise push articles from other feeds out of the widget.

### `item-link-prefix`

Prepends the configured string to each article link before validating the result. For example, use `https://example.com` for a feed that returns links such as `/posts/first`. Leave this setting empty to resolve relative links against the feed link and feed URL automatically.

### `thumbnail-link-prefix`

Overrides the prefix for root-relative thumbnail URLs beginning with a single `/`. For example, setting `thumbnail-link-prefix: https://cdn.example.com` converts `/images/article.jpg` into `https://cdn.example.com/images/article.jpg`.

An optional path in the prefix is preserved. Absolute URLs and network-relative URLs beginning with `//` are not rewritten. Other relative URLs continue to use automatic resolution against the feed link or feed URL.

When omitted, Glance resolves thumbnail URLs automatically. Resulting URLs must pass the existing HTTP/HTTPS URL validation; invalid candidates are skipped in favor of the next available thumbnail source.

### `timeout`

Sets the maximum time to wait for this feed request. When omitted, an applicable inherited HTTP timeout may be used.

### `allow-insecure`

Allows invalid or self-signed TLS certificates when fetching this feed.

### `headers`

Adds HTTP headers to the request for a specific feed:

```yaml
- type: rss
  feeds:
    - url: https://domain.com/rss
      headers:
        User-Agent: Custom User Agent
```

### `basic-auth`

Supplies HTTP Basic Authentication credentials for a feed.

### Browser-backed Reddit Atom feeds

Set `use-playwright: true` on an individual Reddit Atom feed to retrieve the XML through the authenticated Chromium session instead of the ordinary HTTP client:

```yaml
- type: rss
  title: Reddit - Selfhosted
  feeds:
    - url: https://www.reddit.com/r/selfhosted/.rss
      use-playwright: true
```

Configure the top-level [`playwright.endpoint`](../playwright.md) first. The browser can reuse a persistent authenticated Reddit session, with optional credentials for login recovery. Only HTTPS `reddit.com` or `www.reddit.com` URLs of the form `/r/subreddit/.rss` are supported. Feed-level `headers`, `basic-auth`, and `allow-insecure` are incompatible with this option. Other feeds continue using the ordinary HTTP transport.

Browser operations have a 60-second overall deadline; the feed `timeout` applies to CDP discovery, not the full browser operation. The existing RSS parser, sorting, limits, and widget refresh cache still apply. A browser session does not guarantee a successful Reddit response.

## HTTP request timeout

Configure `timeout` on entries in `feeds`, or inherit it from global/type defaults. The built-in default is 5s; explicit `0s` selects the central 5s baseline. The limit applies per HTTP request rather than to the complete refresh. See [HTTP request timeouts](../request-timeouts.md) for supported scopes, precedence, cache behavior, and exceptions.

---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#rss)
