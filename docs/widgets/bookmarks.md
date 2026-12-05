# Bookmarks

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Organize frequently used links into configurable groups with optional colors, icons, descriptions, and link-target behavior.

## Quick start

```yaml
- type: bookmarks
  groups:
    - links:
        - title: Gmail
          url: https://mail.google.com/mail/u/0/
        - title: Amazon
          url: https://www.amazon.com/
        - title: Github
          url: https://github.com/
        - title: Wikipedia
          url: https://en.wikipedia.org/
    - title: Entertainment
      color: 10 70 50
      links:
        - title: Netflix
          url: https://www.netflix.com/
        - title: Disney+
          url: https://www.disneyplus.com/
        - title: YouTube
          url: https://www.youtube.com/
        - title: Prime Video
          url: https://www.primevideo.com/
    - title: Social
      color: 200 50 50
      links:
        - title: Reddit
          url: https://www.reddit.com/
        - title: Twitter
          url: https://twitter.com/
        - title: Instagram
          url: https://www.instagram.com/
```

## Preview

![Bookmarks widget with multiple groups of links](../images/widgets/bookmarks.png)

**Mobile preview:**

![Bookmarks mobile preview](../images/widgets/mobile/bookmarks.png)


## Configuration

| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `groups` | array | yes | — |
| `style` | string | no | — |

### `style`

Set to `horizontal` to display compact icon-and-title links from left to right, wrapping automatically as the available width changes. Groups remain separate, and descriptions, icons, link targets, and arrow settings work as in the default vertical style. The default style remains vertical.

```yaml
- type: bookmarks
  style: horizontal
  groups:
    - title: Shortcuts
      links:
        - title: GitHub
          url: https://github.com/
          icon: si:github
        - title: Go
          url: https://go.dev/
          icon: si:go
```

![Bookmarks horizontal style](../images/widgets/bookmarks-horizontal.png)

![Bookmarks horizontal style on mobile](../images/widgets/mobile/bookmarks-horizontal.png)

Set to `grid-cards` to display bookmark links as square application cards. Cards automatically wrap based on the available widget width, while bookmark groups remain separate. Grid-card links always open in a new tab.

```yaml
- type: bookmarks
  style: grid-cards
  groups:
    - title: Applications
      links:
        - title: GitHub
          url: https://github.com/
          icon: si:github
        - title: Docker
          url: https://www.docker.com/
          icon: si:docker
```

![Bookmarks grid-card style](../images/widgets/bookmarks-grid.png)

All widgets also support the [shared widget properties](../widgets.md#shared-properties).

### `groups`
An array of groups which can optionally have a title and a custom color.

#### Group properties
| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `title` | string | no | — |
| `color` | HSL | no | theme primary color |
| `links` | array | yes | — |
| `same-tab` | boolean | no | `false` |
| `hide-arrow` | boolean | no | `false` |
| `target` | string | no | — |

> [!TIP]
>
> You can set `same-tab`, `hide-arrow` and `target` either on the group which will apply them to all links in that group, or on each individual link which will override the value set on the group.

#### Link properties
| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `title` | string | yes | — |
| `url` | string | yes | — |
| `description` | string | no | — |
| `icon` | string | no | — |
| `same-tab` | boolean | no | `false` |
| `hide-arrow` | boolean | no | `false` |
| `target` | string | no | — |

##### `icon`

See [Icons](../configuration.md#icons) for more information on how to specify icons.

##### `same-tab`

Whether to open the link in the same tab or a new one.

##### `hide-arrow`

Whether to hide the colored arrow on each link.

##### `target`

Sets the browser link target. YAML accepts `_blank`, `_self`, `_parent`, `_top`, and named browsing contexts. A link-level target takes precedence over the group target. The effective target takes precedence over `same-tab` in the vertical and horizontal layouts. Grid cards open in a new tab. [Browser link targets](https://developer.mozilla.org/en-US/docs/Web/HTML/Element/a#target)


---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#bookmarks)
