# Extension

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

Display content from an endpoint that already speaks the Glance Extension
format. Use `presentation-v1` for a service that returns structured data and
let Glance render it. For a general-purpose JSON API without an Extension
response, use [Custom API](custom-api.md).


![Extension widget rendered by the deterministic local fixture](../images/widgets/extension.png)

**Mobile preview:**

![Extension mobile preview](../images/widgets/mobile/extension.png)

## Quick start


Set the URL of an Extension you operate or trust. This example uses the
structured format for a build-status endpoint.

```yaml
- type: extension
  title: Build status
  url: https://ci.example.com/glance/build-status
  fallback-content-type: presentation-v1
  parameters:
    project: dashboard
```

The endpoint can return this response and declare `Widget-Content-Type: presentation-v1`.

```json
{"blocks":[{"type":"status","text":"Build passing","variant":"positive"}]}
```

The fallback handles endpoints that omit the format header. Without a valid
format header or fallback, Glance shows the response as text. See the
[Extensions guide](../extensions.md) if you are building the endpoint.

## Configuration
| Property | Type | Required | Default |
| --- | --- | --- | --- |
| `url` | string | yes | — |
| `fallback-content-type` | string | no | — |
| `allow-potentially-dangerous-html` | boolean | no | `false` |
| `timeout` | duration | no | inherited |
| `allow-insecure` | boolean | no | `false` |
| `follow-redirects` | boolean | no | `true` |
| `headers` | map | no | — |
| `basic-auth` | object | no | — |
| `parameters` | map | no | — |

All widgets also support the [shared widget properties](../widgets.md#shared-properties). The Extension widget uses a default `cache` duration of `30m`.

## Response metadata

Extension endpoints can control widget presentation with response headers including `Widget-Title`, `Widget-Title-URL`, `Widget-Content-Type`, and `Widget-Content-Frameless`. `Widget-Content-Type: presentation-v1` enables strictly validated JSON rendered with native Glance presentation primitives without granting raw HTML trust. See the [extension development guide](../extensions.md) for the complete producer-side contract.

### `url`
The absolute HTTP or HTTPS URL of the extension. Userinfo and URL fragments are not allowed. If `parameters` is configured, those values replace any query string already present in `url`.

### `fallback-content-type`
Optionally specify the fallback content type of the extension if the URL does not return a valid `Widget-Content-Type` header. Supported values are `html` and `presentation-v1`.

The configuration editor can select or reset `presentation-v1` when raw HTML is disabled and the existing fallback is empty or `presentation-v1`.

### `timeout`
The maximum time to wait for the extension request.

### `allow-insecure`
Whether to allow invalid/self-signed certificates when requesting the extension.

### `headers`
Optionally specify the headers that will be sent with the request. Example:

```yaml
headers:
  x-api-key: ${SECRET_KEY}
```

### `follow-redirects`

Set to `false` to stop at the initial response. When omitted or set to `true`, Extension follows redirects subject to its request policy. With custom headers or Basic Authentication configured, redirects must stay on the original origin.

### `basic-auth`
Optional HTTP Basic Authentication credentials for the extension request.

### `allow-potentially-dangerous-html`
Whether to trust the extension endpoint to return raw HTML that is rendered directly inside the Glance page.

> [!WARNING]
>
> Enabling this grants the extension same-page HTML trust, not just formatting permission. Only enable it for endpoints you fully trust and control or have independently verified.

### `parameters`
A map of query parameter names to values. Use a list for a repeated parameter.
When present, these parameters replace any query string already included in
`url`. Supply credentials through `headers` or `basic-auth` so they do not
appear in URLs recorded by upstream servers or proxies.


## HTTP request timeout

Configure `timeout` on the widget, or inherit it from global/type defaults. The built-in default is 5s; explicit `0s` selects the central 5s baseline. The limit applies per HTTP request rather than to the complete refresh. See [HTTP request timeouts](../request-timeouts.md) for supported scopes, precedence, cache behavior, and exceptions.

---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#extension)
