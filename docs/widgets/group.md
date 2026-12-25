# Group

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Group multiple widgets into a tabbed interface. Each child widget becomes a tab, making Group useful when several widgets should share the same dashboard space.

Groups can contain other groups for nested tab navigation. A `split-column` widget cannot be placed inside a Group.

## Quick start

```yaml
- type: group
  widgets:
    - type: rss
      title: PC Gamer
      collapse-after: 6
      feeds:
        - url: https://www.pcgamer.com/rss/
    - type: rss
      title: Games
      feeds:
        - url: https://www.eurogamer.net/feed
    - type: rss
      title: Rock Paper Shotgun
      feeds:
        - url: https://www.rockpapershotgun.com/feed
```

### Preview

![Group widget with multiple tabbed child widgets](../images/widgets/group.png)

**Mobile preview:**

![Group mobile preview](../images/widgets/mobile/group.png)

## Configuration

This widget also supports the [shared widget properties](../widgets.md#shared-properties).

| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `widgets` | array | no | empty |

### `widgets`

Child widgets displayed as tabs. Add at least one child to populate the tab list. The child widget title is used as its tab label.

A standalone Group with a title displays its own header unless `hide-header` is set. An untitled Group displays only its tabs. Child headers are suppressed because their titles appear in the tabs.

## Nesting rules

- Groups can contain other Groups.
- A `split-column` cannot be placed inside a Group.
- [Status Bars](status-bar.md) require `head-widgets` or `bottom-widgets` directly on a page.

## Nested groups

A group can contain other group widgets to create multiple levels of tabs. The title of each nested group is used as the tab title in its parent group.

### Example

```yaml
- type: group
  widgets:
    - type: group
      title: Major Leagues
      widgets:
        - type: custom-api
          title: MLB
          url: https://example.com/mlb.json
          template: |
            <p>{{ .JSON.String "name" }}</p>

        - type: custom-api
          title: NFL
          url: https://example.com/nfl.json
          template: |
            <p>{{ .JSON.String "name" }}</p>

    - type: group
      title: College
      widgets:
        - type: custom-api
          title: NCAAF
          url: https://example.com/ncaaf.json
          template: |
            <p>{{ .JSON.String "name" }}</p>

        - type: custom-api
          title: NCAAM
          url: https://example.com/ncaam.json
          template: |
            <p>{{ .JSON.String "name" }}</p>
```

This produces an outer set of tabs for `Major Leagues` and `College`, with each tab containing its own inner set of tabs.

### Preview


## Reusing configuration with YAML anchors

Use a [YAML anchor](https://support.atlassian.com/bitbucket-cloud/docs/yaml-anchors/) on the first widget to reuse its settings in later widgets. An explicitly specified property overrides the merged value.

### Example

```yaml
- type: group
  widgets:
    - &shared-properties
      type: rss
      collapse-after: 6
      title: PC Gamer
      feeds:
        - url: https://www.pcgamer.com/rss/
    - title: Rock Paper Shotgun
      feeds:
        - url: https://www.rockpapershotgun.com/feed
      <<: *shared-properties
    - title: Eurogamer
      feeds:
        - url: https://www.eurogamer.net/feed
      <<: *shared-properties
```


---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#group)
