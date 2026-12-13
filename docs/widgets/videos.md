# Videos

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Display the latest videos from YouTube channels or playlists in card, list, or grid layouts.

Video thumbnails link to the same video as their title. Both follow `new-tab` from the [global or Videos type defaults](../configuration.md#widget-defaults).

## Quick start

```yaml
- type: videos
  channels:
    - UCXuqSBlHAE6Xw-yeJA0Tunw
    - UCBJycsmduvYEL83R_U4JriQ
```

![Videos widget using the grid-cards layout](../images/widgets/videos.png)

**Mobile preview:**

![Videos mobile preview](../images/widgets/mobile/videos.png)

## Configuration

| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `channels` | array | conditional | — |
| `playlists` | array | conditional | — |
| `limit` | integer | no | `25` |
| `style` | string | no | `horizontal-cards` |
| `collapse-after` | integer | no | `7` |
| `collapse-after-rows` | integer | no | `4` |
| `include-shorts` | boolean | no | `false` |
| `video-url-template` | string | no | YouTube video URL |

At least one channel or playlist must be configured. All widgets also support the [shared widget properties](../widgets.md#shared-properties).

### `channels`

A list of YouTube channel IDs.

Open a channel description to locate the channel sharing controls:

![YouTube channel description showing the channel information panel](../images/instructions/videos-channel-description.png)

Choose **Share channel**, then **Copy channel ID**:

![YouTube Share channel menu with the Copy channel ID option](../images/instructions/videos-copy-channel-id.png)

### `playlists`

A list of YouTube playlist IDs. Channels and playlists can be used together.

```yaml
- type: videos
  playlists:
    - PL8mG-RkN2uTyZZ00ObwZxxoG_nJbs3qec
    - PL8mG-RkN2uTxTK4m_Vl2dYR9yE41kRdBg
```

The playlist ID is the value of the `list` parameter in a YouTube playlist URL.

### `limit`

Sets the maximum number of videos displayed after results from all configured channels and playlists are combined and sorted.

### `style`

Supported values are `horizontal-cards`, `vertical-list`, and `grid-cards`.

#### Horizontal cards

![Videos horizontal-cards layout](../images/widgets/videos-horizontal-cards.png)

#### Vertical list

![Videos vertical-list layout](../images/widgets/videos-vertical-list.png)


#### Grid cards

![Videos grid-cards layout](../images/widgets/videos.png)


### `collapse-after`

Sets the number of videos visible before **SHOW MORE** when using `vertical-list`. Set it to `-1` to disable collapsing.

### `collapse-after-rows`

Sets the number of visible rows before **SHOW MORE** when using `grid-cards`. Set it to `-1` to disable collapsing.

### `include-shorts`

Controls whether YouTube Shorts are included for channel sources. The default is `false`, so Glance attempts to use the channel feed containing regular uploads. If that feed cannot be resolved, Glance falls back to the standard uploads feed.

### `video-url-template`

Overrides the destination URL for videos, which is useful when using an alternative YouTube front end.

```yaml
video-url-template: https://invidious.your-domain.com/watch?v={VIDEO-ID}
```

The `{VIDEO-ID}` placeholder is replaced with the YouTube video ID.

## Expanded view

The expanded view presents the already-fetched videos in a larger responsive card grid. Channel, playlist, Shorts, limit, and custom video URL behavior are unchanged, and opening the view does not fetch another feed.

![Videos expanded view](../images/widgets/videos-expanded.png)

## HTTP request timeout

Configure `timeout` on the widget, or inherit it from global/type defaults. The built-in default is 5s; explicit `0s` selects the central 5s baseline. The limit applies per HTTP request rather than to the complete refresh. See [HTTP request timeouts](../request-timeouts.md) for supported scopes, precedence, cache behavior, and exceptions.

---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#videos)
