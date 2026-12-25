# Stack

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Stack multiple widgets vertically and treat them as one compositional unit. Stack is especially useful inside a Group when a single tab should display several widgets at the same time.


Child widgets are configured with the `widgets` property.

## Quick start

```yaml
- type: group
  widgets:
    - type: stack
      title: News
      widgets:
        - type: hacker-news
          collapse-after: 5

        - type: lobsters
          collapse-after: 5

    - type: stack
      title: Social
      widgets:
        - type: rss
          title: Self Hosted
          feeds:
            - url: https://selfh.st/rss/

        - type: rss
          title: Home Lab
          feeds:
            - url: https://www.jeffgeerling.com/blog.xml
```

## Configuration

This widget also supports the [shared widget properties](../widgets.md#shared-properties).

| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `widgets` | array | no | empty |

### `widgets`

Child widgets rendered vertically in their configured order.

A Stack cannot directly contain another `stack`, a `group`, or a `split-column`. A [Status Bar](status-bar.md) uses a page-level region.

## How it works

In this example, the group has two tabs: `News` and `Social`. Selecting `News` displays both the Hacker News and Lobsters widgets vertically, while selecting `Social` displays both RSS widgets vertically.

### Preview

![Group tabs containing vertically stacked child widgets](../images/widgets/stack.png)

**Mobile preview:**

![Stack mobile preview](../images/widgets/mobile/stack.png)


---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#stack)
