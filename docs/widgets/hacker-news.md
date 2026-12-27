# Hacker News

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Display stories from [Hacker News](https://news.ycombinator.com/) with configurable sorting and comment links.

## Quick start

```yaml
- type: hacker-news
  limit: 15
  collapse-after: 5
```

![Hacker News widget displaying a list of stories](../images/widgets/hacker-news.png)

**Mobile preview:**

![Hacker News mobile preview](../images/widgets/mobile/hacker-news.png)

## Configuration

| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `limit` | integer | no | `15` |
| `collapse-after` | integer | no | `5` |
| `comments-url-template` | string | no | Hacker News comments URL |
| `sort-by` | string | no | `top` |
| `extra-sort-by` | string | no | — |

All widgets also support the [shared widget properties](../widgets.md#shared-properties).

### `limit`

Sets the maximum number of stories displayed. Glance fetches up to the greater of 40 or the configured limit (subject to available story IDs), then applies the configured sorting and display limit. Larger limits require more provider requests.

### `collapse-after`

Sets how many stories are visible before the **SHOW MORE** control appears. Set it to `-1` to disable collapsing.

### `comments-url-template`

Overrides the destination for story comments, which is useful with an alternative Hacker News front end.

```yaml
comments-url-template: https://www.hckrnws.com/stories/{POST-ID}
```

The `{POST-ID}` placeholder is replaced with the Hacker News story ID.

### `sort-by`

Selects the Hacker News story feed. Supported values are `top`, `new`, and `best`.

### `extra-sort-by`

Applies an additional local sort after stories are fetched. The supported value is `engagement`, which favors stories with more points and comments while also prioritizing newer stories.

## HTTP request timeout

Configure `timeout` on the widget, or inherit it from global/type defaults. The built-in default is 5s; explicit `0s` selects the central 5s baseline. The limit applies per HTTP request rather than to the complete refresh. See [HTTP request timeouts](../request-timeouts.md) for supported scopes, precedence, cache behavior, and exceptions.

---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#hacker-news)
