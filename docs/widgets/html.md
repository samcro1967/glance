# HTML

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Render trusted HTML directly inside a Glance page.


![HTML widget](../images/widgets/html.png)

**Mobile preview:**

![Html mobile preview](../images/widgets/mobile/html.png)

## Quick start

```yaml
- type: html
  source: |
    <p>Hello, <span class="color-primary">World</span>!</p>
```

## Configuration

| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `source` | string | no | empty |

The HTML widget renders the supplied fragment directly. It has no standard widget header or content wrapper. Use classes in the fragment itself when styling standalone HTML. A containing Group can use the title and icon from the [shared widget properties](../widgets.md#shared-properties) for the widget's tab.

### `source`

HTML rendered directly by Glance. Use YAML block syntax (`|`) for multiline content. An omitted or empty `source` renders an empty fragment.

> [!WARNING]
>
> The HTML widget renders trusted HTML without sanitizing it. Only configure content you control and trust.



---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#html)
