# ChangeDetection.io

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Display a list watches from changedetection.io.

Example
## Quick start


```yaml
- type: change-detection
  instance-url: https://changedetection.mydomain.com/
  token: ${CHANGE_DETECTION_TOKEN}
```

Preview:

![ChangeDetection.io widget preview](../images/widgets/change-detection.png)

**Mobile preview:**

![Change Detection mobile preview](../images/widgets/mobile/change-detection.png)

## Configuration

This widget also supports the [shared widget properties](../widgets.md#shared-properties).

| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| instance-url | string | no | `https://www.changedetection.io` |
| link-url | string | no | `instance-url` |
| token | string | no |  |
| timeout | duration string | no | |
| allow-insecure | boolean | no | false |
| headers | key & value | no | |
| limit | integer | no | 10 |
| collapse-after | integer | no | 5 |
| watches | array of strings | no |  |

### `instance-url`
The URL pointing to your instance of `changedetection.io`.

### `link-url`
The base URL for diff links in the widget and the expanded review table. It defaults to `instance-url`. Set it when Glance reaches the API at an internal address and users open diffs at a different address. Watch links use the destinations returned by the API, and API requests use `instance-url`.

### `token`
The API access token which can be found in `SETTINGS > API`. Optionally, you can specify this using an environment variable with the syntax `${VARIABLE_NAME}`.

### `timeout`
The maximum time to wait for requests to the ChangeDetection.io instance.

### `allow-insecure`
Whether to allow invalid/self-signed certificates when contacting the ChangeDetection.io instance.

### `headers`
Optional HTTP headers sent with requests to the ChangeDetection.io instance. The dedicated `token` setting remains authoritative for its authentication header.

### `limit`
The maximum number of watches to show.

### `collapse-after`
How many watches are visible before the "SHOW MORE" button appears. Set to `-1` to never collapse.

### `watches`
Omit `watches` to discover the available watches on each refresh, up to the
configured display limit. Set a list of UUIDs to keep the widget focused on
specific watches:

```yaml
  - type: change-detection
    watches:
      - 1abca041-6d4f-4554-aa19-809147f538d3
      - 705ed3e4-ea86-4d25-a064-822a6425be2c
```


## Expanded view

The expanded view presents the current watches in a review table with last-change time, previous hash, and a direct link to the existing ChangeDetection.io diff. Use the filter to narrow the displayed watches; Watch and Last changed are sortable while Previous hash and Review remain action/reference columns. The interaction is client-side and temporary. Glance does not fetch or render diff contents inside the expanded view.

![Change Detection expanded view](../images/widgets/change-detection-expanded.png)

## HTTP request timeout

Configure `timeout` on the widget, or inherit it from global/type defaults. The built-in default is 5s; explicit `0s` selects the central 5s baseline. The limit applies per HTTP request rather than to the complete refresh. See [HTTP request timeouts](../request-timeouts.md) for supported scopes, precedence, cache behavior, and exceptions.

---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#changedetectionio)
