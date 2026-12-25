# Monitor

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)


Display a list of sites and whether they are reachable (online) or not. This is determined by sending a GET request to the specified URL, if the response is 200 then the site is OK. The time it took to receive a response is also shown in milliseconds.

Example:
## Quick start


```yaml
- type: monitor
  cache: 1m
  title: Services
  sites:
    - title: Jellyfin
      url: https://jellyfin.yourdomain.com
      icon: /assets/jellyfin-logo.png
    - title: Gitea
      url: https://gitea.yourdomain.com
      icon: /assets/gitea-logo.png
    - title: Immich
      url: https://immich.yourdomain.com
      icon: /assets/immich-logo.png
    - title: AdGuard Home
      url: https://adguard.yourdomain.com
      icon: /assets/adguard-logo.png
    - title: Vaultwarden
      url: https://vault.yourdomain.com
      icon: /assets/vaultwarden-logo.png
```

Preview:

![Monitor widget](../images/widgets/monitor.png)

**Mobile preview:**

![Monitor mobile preview](../images/widgets/mobile/monitor.png)

You can hover over the "ERROR" text to view more information.

## Critical status

When any configured site is failing according to the Monitor widget's existing health semantics, the widget is marked critical. Status codes configured in `alt-status-codes` continue to be treated as healthy, and no additional health check or failure classification is introduced.

A critical widget uses the shared negative-state header treatment. When the widget is inside a `group`, its tab and the containing group are also marked critical, including through nested groups, so a failure remains visible when another tab is selected. The critical state clears automatically when all monitored sites recover.

This behavior requires no additional configuration.

## Configuration

This widget also supports the [shared widget properties](../widgets.md#shared-properties).

| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| sites | array | yes | |
| style | string | no | |
| show-failing-only | boolean | no | false |

### `show-failing-only`
Shows only a list of failing sites when set to `true`. Filtering uses the same health status as each individual site: HTTP 200 and explicitly accepted alternate status codes are healthy, while other responses and request errors are failing.

### `style`
Used to change the appearance of the widget. Possible values are `compact` and `grid-cards`.

`grid-cards` displays monitored sites as square application cards that automatically wrap based on the available widget width. The entire card is the link and opens in a new tab. Site status and response-time information remain visible on each card.

```yaml
- type: monitor
  style: grid-cards
  sites:
    - title: Jellyfin
      url: https://jellyfin.yourdomain.com
      icon: si:jellyfin
    - title: Gitea
      url: https://gitea.yourdomain.com
      icon: si:gitea
```

![Monitor grid-card style](../images/widgets/monitor-grid.png)

Preview of `compact`:


### `sites`

Properties for each site:

| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| title | string | yes | |
| description | string | no | |
| url | string | required if `check-url` is omitted | |
| check-url | string | required if `url` is omitted | |
| error-url | string | no | |
| icon | string | no | |
| timeout | string | no | 5s |
| allow-insecure | boolean | no | false |
| headers | key & value | no | |
| same-tab | boolean | no | false |
| alt-status-codes | array | no | |
| basic-auth | object | no | |

`title`

The title used to indicate the site.

`description`

Optional text displayed beneath the site title in the standard monitor style. It is omitted from the compact style.

`url`

The browser destination when a user clicks the site title. Glance uses this address for the status check when `check-url` is omitted. Set only `check-url` for a check without a normal browser link. The configuration editor exposes this link for existing sites with a separate, literal `check-url`.

`check-url`

The URL which will be requested and its response will determine the status of the site. If not specified, the `url` property is used.

`error-url`

When a site is classified as failing, its link uses `error-url` instead of `url`. This includes connection errors, timeouts, HTTP error responses and other HTTP status codes not accepted by the Monitor. Status codes configured in `alt-status-codes` remain healthy and retain the normal link. When the site recovers, the normal link is restored automatically. If `error-url` is omitted, the normal link remains in use. This behavior also applies to footer and Status Bar Monitor micro-widgets.

`icon`

See [Icons](../configuration.md#icons) for more information on how to specify icons.

`timeout`

How long to wait for a response from the server before considering it unreachable. The value is a string and must be a number followed by one of s, m, h, d. Example: `5s` for 5 seconds, `1m` for 1 minute, etc.

`allow-insecure`

Whether to ignore invalid/self-signed certificates.

`headers`

Optional HTTP headers sent with the server-side health check to `check-url`, or `url` when no check URL is configured. Headers can be inherited through hierarchical widget defaults and overridden per site. Use environment variable substitution for secrets.

```yaml
- type: monitor
  sites:
    - title: Protected Service
      url: https://service.example.com
      headers:
        Authorization: "Bearer ${SERVICE_TOKEN}"
    - title: Internal Service
      url: https://service.example.com
      check-url: http://192.168.1.100/health
      headers:
        Host: service.example.com
```

The `Host` header is recognized case-insensitively and overrides the HTTP request host, not the connection destination, TLS server name, or browser link. Use one spelling of `Host` across inherited defaults and site headers; conflicting values with different capitalization are rejected. A Host override differing from the URL host is subject to shared cross-origin redirect protection. Configured `basic-auth` credentials take precedence over an explicit `Authorization` header.

`same-tab`

Whether to open the link in the same or a new tab.

`alt-status-codes`

Status codes other than 200 that you want to return "OK".

```yaml
alt-status-codes:
  - 403
```

`basic-auth`

HTTP Basic Authentication credentials for protected sites.

```yaml
basic-auth:
  username: your-username
  password: your-password
```


## Expanded view

The expanded view presents the currently monitored services as a status table with service, status, HTTP code, response time, and any current request error. Use the filter to narrow the displayed services, or select a sortable column heading to cycle through ascending, descending, and original order. The interaction is client-side and temporary; the view uses the statuses from the normal widget refresh and does not perform additional health checks.

![Monitor expanded view](../images/widgets/monitor-expanded.png)

## Shared resource freshness

A shorter configured `cache` interval also limits reuse of the underlying shared result. A scheduled `cache-cron` refresh requests fresh data. Equivalent in-flight requests can still be shared across widgets with different schedules.

## HTTP request timeout

Configure `timeout` on entries in `sites`, or inherit it from global/type defaults. The built-in default is 5s; explicit `0s` selects the central 5s baseline. The limit applies per HTTP request rather than to the complete refresh. See [HTTP request timeouts](../request-timeouts.md) for supported scopes, precedence, cache behavior, and exceptions.

---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#monitor)
