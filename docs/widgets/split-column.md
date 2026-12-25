# Split Column

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Arrange child widgets across multiple equal-width columns. Split Column automatically collapses to fewer columns when the available width is insufficient, including a single-column layout on smaller screens.

## Quick start

Two widgets side by side in a `full` column:

![Two widgets displayed side by side with Split Column](../images/widgets/split-column.png)

**Mobile preview:**

![Split Column mobile preview](../images/widgets/mobile/split-column.png)

<details>
<summary>View <code>glance.yml</code></summary>
<br>

```yaml
# ...
- size: full
  widgets:
    - type: split-column
      widgets:
        - type: hacker-news
          collapse-after: 3
        - type: lobsters
          collapse-after: 3

    - type: videos
# ...
```
</details>
<br>

## Configuration

This widget also supports the [shared widget properties](../widgets.md#shared-properties).

| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `max-columns` | integer | no | `2` |
| `widgets` | array | no | empty |

### `max-columns`

Maximum number of columns used by the layout. The minimum effective value is `2`; values below `2` are normalized to `2`.

### `widgets`

Child widgets arranged across the available columns. Split Column can contain normal widgets as well as Group widgets. A [Status Bar](status-bar.md) uses a page-level region.

A Split Column cannot be placed inside a Group.

## Layout examples

### Three columns

Three equal-width columns:

![Split Column with three columns](../images/widgets/split-column-three-columns.png)


<details>
<summary>View <code>glance.yml</code></summary>
<br>

```yaml
pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: split-column
            max-columns: 3
            widgets:
              - type: rss
                title: Self Hosted
                collapse-after: 15
                feeds:
                  - url: https://selfh.st/rss/
              - type: rss
                title: Home Lab
                collapse-after: 15
                feeds:
                  - url: https://www.jeffgeerling.com/blog.xml
              - type: rss
                title: Infrastructure
                collapse-after: 15
                feeds:
                  - url: https://blog.cloudflare.com/rss/
```
</details>
<br>

### Four columns

Four equal-width columns on a page configured with `width: wide`:

![Split Column with four columns](../images/widgets/split-column-four-columns.png)


<details>
<summary>View <code>glance.yml</code></summary>
<br>

```yaml
pages:
  - name: Home
    width: wide
    columns:
      - size: full
        widgets:
          - type: split-column
            max-columns: 4
            widgets:
              - type: rss
                title: Self Hosted
                collapse-after: 15
                feeds:
                  - url: https://selfh.st/rss/
              - type: rss
                title: Home Lab
                collapse-after: 15
                feeds:
                  - url: https://www.jeffgeerling.com/blog.xml
              - type: rss
                title: Linux
                collapse-after: 15
                feeds:
                  - url: https://www.phoronix.com/rss.php
              - type: rss
                title: Infrastructure
                collapse-after: 15
                feeds:
                  - url: https://blog.cloudflare.com/rss/
```
</details>
<br>

### Masonry layout

A masonry layout with up to five equal-width columns on a page configured with `width: wide`:

![Split Column with uneven-height masonry-style content](../images/widgets/split-column-masonry.png)


<details>
<summary>View <code>glance.yml</code></summary>
<br>

```yaml
pages:
  - name: Home
    width: wide
    columns:
      - size: full
        widgets:
          - type: split-column
            max-columns: 5
            widgets:
              - &feed-settings
                type: rss
                collapse-after: 5
                title: Self Hosted
                feeds:
                  - url: https://selfh.st/rss/
              - title: Technology
                feeds:
                  - url: https://www.theverge.com/rss/index.xml
                <<: *feed-settings
              - title: Home Lab
                feeds:
                  - url: https://www.jeffgeerling.com/blog.xml
                <<: *feed-settings
              - title: Infrastructure
                feeds:
                  - url: https://blog.cloudflare.com/rss/
                <<: *feed-settings
              - title: Linux
                feeds:
                  - url: https://www.phoronix.com/rss.php
                <<: *feed-settings
              - title: PC Gamer
                feeds:
                  - url: https://www.pcgamer.com/rss/
                <<: *feed-settings
              - title: Rock Paper Shotgun
                feeds:
                  - url: https://www.rockpapershotgun.com/feed
                <<: *feed-settings
              - title: Games
                feeds:
                  - url: https://www.eurogamer.net/feed
                <<: *feed-settings
              - title: Markets
                feeds:
                  - url: https://feeds.content.dowjones.io/public/rss/mw_topstories
                <<: *feed-settings
```
</details>
<br>

A `split-column` can contain other widget types, including `group` widgets. A `split-column` widget cannot be placed inside a `group` widget.


---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#split-column)
