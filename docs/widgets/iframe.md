# iframe

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Embed an iframe as a widget.

Example:

![iframe widget](../images/widgets/iframe.png)

**Mobile preview:**

![Iframe mobile preview](../images/widgets/mobile/iframe.png)

## Quick start


```yaml
- type: iframe
  source: https://example.com/
  height: 400
```

## Configuration

This widget also supports the [shared widget properties](../widgets.md#shared-properties).
| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| source | string | yes | |
| height | integer | no | 300 |

### `source`
The source of the iframe.

### `height`
The height of the iframe in pixels. Omit it for a height of `300`. Values below `50` are raised to `50`. The legacy explicit value `50` also selects the `300`-pixel height.


---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#iframe)
