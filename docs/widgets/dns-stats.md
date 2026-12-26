# DNS Stats

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Display statistics from a self-hosted ad-blocking DNS resolver such as AdGuard Home, Pi-hole, Technitium, Blocky, or Control D.

Example:
## Quick start


```yaml
- type: dns-stats
  service: adguard
  url: https://adguard.domain.com/
  username: admin
  password: ${ADGUARD_PASSWORD}
```

Preview:

![DNS Stats widget](../images/widgets/dns-stats.png)

**Mobile preview:**

![Dns Stats mobile preview](../images/widgets/mobile/dns-stats.png)

> [!NOTE]
>
> The available summary metrics depend on the provider. AdGuard Home reports average latency; Pi-hole and Technitium report blocked-domain totals; Blocky can report both latency and denylist cache entries.

## Configuration

This widget also supports the [shared widget properties](../widgets.md#shared-properties).

| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| service | string | yes | — |
| timeout | duration string | no | |
| allow-insecure | bool | no | false |
| url | string | yes |  |
| username | string | when service is `adguard` |  |
| password | string | when service is `adguard` or `pihole-v6` |  |
| token | string | when service is `pihole`, `technitium`, or `controld` |  |
| hide-graph | bool | no | false |
| hide-top-domains | bool | no | false |
| hour-format | string | no | 12h |

### `service`
Select `adguard`, `blocky`, `controld`, `technitium`, `pihole` (major version 5 and below), or `pihole-v6` (major version 6 and above). Glance requires an explicit service. Blocky reads Prometheus-format metrics directly from the configured URL and does not provide the time-series graph or top-domain list. Control D uses the reporting API and requires a token.

### `timeout`
The maximum time to wait for a response from the DNS service.

### `allow-insecure`
Whether to allow invalid/self-signed certificates when making the request to the service.

### `url`
The base URL of the service.

### `username`
Only required when using AdGuard Home. The username used to log into the admin dashboard.

### `password`
Required when using AdGuard Home, where the password is the one used to log into the admin dashboard.

For Pi-hole version 6+, this field is required if you have set a password to log into Pi-hole. You can either use the password you use to log into the admin dashboard or the application password, which can be found in `Settings -> Web Interface / API -> Configure app password`.

Passwords containing quotes, backslashes, Unicode, or other special characters are supported. Supply the original password using valid YAML string syntax; Glance handles JSON encoding for the authentication request automatically.

### `token`
Required when using Pi-hole major version 5 or earlier. The API token which can be found in `Settings -> API -> Show API token`.

Also required when using Technitium; an API token can be generated at `Administration -> Sessions -> Create Token`.

Required when using Control D and sent as a bearer token to its reporting API.

### `hide-graph`
Whether to hide the graph showing the number of queries over time.

The graph displays the last 24 hours. AdGuard Home can return daily statistics when retention exceeds seven days. When daily data is returned, Glance automatically suppresses the hourly graph and displays an explanation while preserving summary metrics and top blocked domains. The graph returns automatically when hourly data becomes available again. The configured `hide-graph` setting is not changed.

Pi-hole v6 may return fewer than 24 hours of history after a new installation or restart. Glance displays the available history, padding earlier missing intervals with zeros and retaining the latest 144 ten-minute samples. Valid empty history does not generate a partial-content warning. Failed or malformed history responses still retain the existing error handling.

### `hide-top-domains`
Whether to hide the list of top blocked domains. AdGuard Home and Technitium entries without a domain name are omitted; named entries retain their percentages relative to the provider's total blocked queries. Pi-hole v5 ranks the top five by exact query count (domain name breaks ties), then calculates the displayed integer percentages.

### `hour-format`
Selects `12h` or `24h` clock labels for the graph.


## Expanded view

The expanded view enlarges the current DNS summary, query activity, and top blocked domains using the statistics already returned by the configured DNS service. Provider capabilities and the existing hide options are preserved.

![Dns Stats expanded view](../images/widgets/dns-stats-expanded.png)

## HTTP request timeout

Configure `timeout` on the widget, or inherit it from global/type defaults. The built-in default is 5s; explicit `0s` selects the central 5s baseline. The limit applies per HTTP request rather than to the complete refresh. See [HTTP request timeouts](../request-timeouts.md) for supported scopes, precedence, cache behavior, and exceptions.

---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#dns-stats)
