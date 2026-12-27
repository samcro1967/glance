# Configuring Glance

> Configure Glance itself: files, secrets, authentication, server settings, branding, pages, columns, dashboards, and widget defaults.

[Glance README](../README.md) · [Widgets](widgets.md) · [Themes](themes.md) · [Preconfigured pages](preconfigured-pages.md)

## On this page

- [Getting started](#preconfigured-page)
- [Configuration file](#the-config-file)
  - [Startup configuration recovery](#startup-configuration-recovery)
  - [Widget loading and refresh](#widget-loading-and-refresh)
  - [Auto reload](#auto-reload)
  - [Environment variables & secrets](#environment-variables)
  - [Including other config files](#including-other-config-files)
  - [Widget defaults](#widget-defaults)
  - [Icons](#icons)
  - [Config schema](#config-schema)
- [Authentication](#authentication)
- [Server](#server)
- [Configuration inspector](#configuration-inspector)
- [Analytics](#analytics)
- [Document](#document)
- [Branding](#branding)
- [Theme](#theme)
- [Pages & columns](#pages--columns)
  - [Named dashboards](#named-dashboards)
  - [Columns](#columns)
- [Widgets](#widgets)
- [Footer micro-widgets](#footer-micro-widgets)

---

## Preconfigured page
If you don't want to spend time reading through all the available configuration options and just want something to get you going quickly you can use [this `glance.yml` file](glance.yml) and make changes to it as you see fit. It will give you a page that looks like the following:

![Preconfigured page preview](images/pages/configuration-overview.png)

Configure the widgets, add more of them, add extra pages, etc. Make it your own!

## The config file

### Startup configuration recovery

If reading or validating configuration fails at startup, Glance serves a recovery
page on `0.0.0.0:8080` (all interfaces), without a base URL. This includes missing or
unreadable main files, missing includes, malformed YAML, unresolved variables, and
invalid structural settings. The page identifies the affected file and line when
the existing configuration diagnostics can locate them. Some errors have no
meaningful line number. Safe summaries appear in the browser; detailed errors
remain in the container logs because parser messages can contain sensitive values.

The recovery page is unauthenticated and exposes only recovery guidance and
bundled documentation, including the starter configuration. No configuration is
created or overwritten. It returns HTTP `503 Service Unavailable` so HTTP health
checks can distinguish a running process from a usable dashboard. Documentation
requests return their normal HTTP status codes.

Glance rereads configuration every two seconds, including when directories or
included files did not previously exist. Repeated identical errors are not logged
on every retry. The browser page refreshes every five seconds. After recovery,
Glance closes the recovery listener and starts normally using the corrected host,
port, base URL, and authentication. Open the configured address if it differs from
the recovery address. Existing recoverable item-level errors still allow a
degraded dashboard and do not activate the recovery page.

Publish container port `8080` to reach recovery even if your normal dashboard uses
another port. A proxy configured only for another port or base URL may need
adjustment. Failure to bind the recovery listener remains fatal and is logged.
Application initialization failures after configuration validation (for example,
OIDC discovery or persistence failures) and normal listener failures still stop
startup. This recovery mode does not change CLI validation or printing commands.
After successful startup, rejected reloads continue serving the last working
dashboard through the existing reload mechanism.


### Widget loading and refresh

The page becomes visible once its HTML and structural controls are ready. Optional
widget enhancements initialize independently afterward, so a slow module or stored-state
request does not keep the entire page behind its loading indicator. Individual controls
become interactive as their initialization finishes.

Refreshable widgets show a loading indicator while their first result is queued
or being fetched. Static widgets render immediately. A successful empty result is
loaded content, not a pending fetch. Invalid widget configuration and completed
fetch failures remain errors; a later retry does not hide the previous failure.

During subsequent fetches, Glance serves the previous committed presentation
without waiting for the provider. Existing content, partial-result notices, and
failure indicators retain their normal meanings. Current monitoring results that
report an unhealthy service remain visible. Cards, grouped children, footer
micro-widgets, status bars, and expanded views share the presentation boundary.
Status-bar child completion updates its containing bar without scheduling a
second provider request. When the live-update connection opens, pending visible
widgets are reconciled so completion before subscription cannot strand a loader.

The caches are in memory. Container/process restarts require fresh provider
requests; compatible configuration reloads continue to reuse unchanged widgets.
No loading configuration is required. Loading text remains available to assistive
technology, and spinner animation respects reduced-motion preferences.

### Auto reload
Automatic config reload is supported, meaning that you can make changes to the config file and have them take effect on save without having to restart the container/service. Reloads are transactional: Glance prepares the replacement application while the current application continues serving requests, switches to the new configuration only after it has been successfully constructed, and then retires the previous application generation. Changes to `server.host` or `server.port` are rejected during automatic reload because they change the process listener and therefore require a manual restart. Making changes to environment variables does not trigger a reload and also requires manual restart. If a watched configuration file is deleted, Glance keeps serving the last working configuration and can reload when the file is recreated. File and parent-directory watches also preserve reload recovery when editors replace the main file or an included file during a save that contains an unresolved include.

> [!NOTE]
>
> Glance distinguishes recoverable item-level configuration errors from structural, routing, security, persistence, and process-level failures. Recoverable errors in widgets, footer micro-widgets, analytics, themes, widget defaults, and the optional custom assets path are reported with source information where available while Glance continues with the remaining valid configuration or a safe fallback. The `config:validate` command remains strict and returns a failure for these errors so they are not silently accepted during validation. Malformed YAML, unresolved includes or configuration variables, and invalid routing/authentication/authorization settings detected during configuration validation activate startup configuration recovery. Application initialization failures such as unsupported personal-state document versions, and listener failures, remain fatal during startup. Corrupt or empty personal-state files are quarantined and replaced with an empty store so ancillary browser state cannot prevent startup. During automatic reload, unrecoverable candidate configurations are rejected and the currently running application generation continues serving requests.

> [!CAUTION]
>
> Compatible configuration reloads reuse unchanged refreshable widgets, preserving their cached data, committed presentation, refresh timing, and diagnostics. Changed widgets are rebuilt, and changing `server.base-url` or the resource-proxy allowlist disables widget reuse for that reload. Rebuilt widgets may require new provider requests, so frequent changes can still contribute to API rate limiting. Caches remain in memory and are not preserved across process or container restarts.

### Unknown and deprecated properties

Glance warns about unknown configuration properties during startup and automatic reload while continuing to load the recognized settings. An unknown property is ignored by the running version; a spelling mistake, removed setting, or setting introduced in a newer release can therefore produce the same warning. These warnings do not disable an otherwise valid widget or activate startup configuration recovery.

Warnings identify the original file and line, configuration path, property name, and widget type when applicable. Included files and YAML aliases retain their original source locations. Reused aliases produce one warning per source property and widget type in each configuration load. Property values and source snippets are not logged. Warnings are generated during configuration loading, not on widget refreshes.

Property checks cover application, page, column, widget, nested widget, micro-widget, and widget-default settings. Shared inline properties and custom mapping or scalar forms remain supported. User-defined names in maps such as headers, Custom API options, subrequests, theme presets, and dashboards are allowed; structured values inside those maps are still checked against their configuration type.

The `config:validate` command returns a nonzero exit status for unknown properties as well as existing configuration errors. Supported deprecated properties produce a warning without failing validation. The legacy `stocks` property on Markets widgets remains supported as a compatibility fallback; use `markets` instead. Deprecation warnings are based on known compatibility settings rather than guesses about an unknown property's history. Explicitly recognized [retired integrations](#retired-integrations) also produce warning-only diagnostics. Other unknown properties, unknown widget types, invalid values, and unrecoverable configuration errors retain the existing strict behavior.

### Environment variables
Use `${ENV_VAR}` or `${env:ENV_VAR}` to substitute an environment variable in configuration values. Glance resolves `$include` paths before substitution, so each directive needs a literal path. If a referenced variable in active configuration is missing, startup enters configuration recovery and a reload keeps serving the last working configuration. Source-proven variables used only in [retired integrations](#retired-integrations) are not expanded. For example:

```yaml
server:
  host: ${HOST}
  port: ${PORT}
```

Can also be in the middle of a string:

```yaml
- type: rss
  title: ${RSS_TITLE}
  feeds:
    - url: http://domain.com/rss/${RSS_CATEGORY}.xml
```

Works with any type of value, not just strings:

```yaml
- type: rss
  limit: ${RSS_LIMIT}
```

To keep `${NAME}` as literal text, prefix it with a single backslash in the YAML source:

```yaml
branding:
  logo-text: \${NOT_AN_ENV_VAR}
```

#### Other ways of providing tokens/passwords/secrets

You can use [Docker secrets](https://docs.docker.com/compose/how-tos/use-secrets/) with the following syntax:

```yaml
# This will be replaced with the contents of the file /run/secrets/github_token
# so long as the secret `github_token` is provided to the container
token: ${secret:github_token}
```

Alternatively, load the contents of a file whose absolute path comes from an environment variable:

`docker-compose.yml`
```yaml
services:
  glance:
    image: ghcr.io/samcro1967/glance:latest
    environment:
      - TOKEN_FILE=/home/user/token
    volumes:
      - /home/user/token:/home/user/token
```

`glance.yml`
```yaml
token: ${readFileFromEnv:TOKEN_FILE}
```

> [!NOTE]
>
> The contents of the file will be stripped of any leading/trailing whitespace before being used.

### Including other config files
Use `$include` with a relative or absolute file path. A relative path is resolved against the directory of the file containing that directive, including in nested includes. Included contents support environment substitution, and changes to watched files trigger automatic reload. Glance also accepts `!include` with the same syntax. For example:

```yaml
pages:
  - $include: home.yml
  - $include: videos.yml
  - $include: homelab.yml
```

The file you are including should not have any additional indentation, its values should be at the top level and the appropriate amount of indentation will be added automatically depending on where the file is included. Example:

`glance.yml`

```yaml
pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - $include: rss.yml
  - name: News
    columns:
      - size: full
        widgets:
          - type: group
            widgets:
              - $include: rss.yml
              - type: lobsters
```

`rss.yml`

```yaml
- type: rss
  title: News
  feeds:
    - url: ${RSS_URL}
```

The `$include` directive can be used anywhere in the config file, not just in the `pages` property, however it must be on its own line and have the appropriate indentation.

Duration values outside the representable range are rejected instead of wrapping to a different timeout or cache interval.

Glance preserves source-file mappings through multiline variable substitution and while expanding `$include` directives and reports the original included filename and line for supported source-aware configuration diagnostics. Raw YAML parser failures or errors that cannot be mapped to a semantic configuration location may still be easier to inspect in the fully expanded document. In those cases, use the `config:print` command and pipe it into `less -N`:

```sh
glance --config /path/to/glance.yml config:print | less -N
```

This is a bit more convoluted when running Glance inside a Docker container:

```sh
docker run --rm -v ./glance.yml:/app/config/glance.yml ghcr.io/samcro1967/glance:latest config:print | less -N
```

This assumes that the config you want to print is in your current working directory and is named `glance.yml`.

### Widget defaults

The optional top-level `widget-defaults` property lets you define shared widget settings once and inherit them across the dashboard. Existing configurations do not need to use `widget-defaults`; when it is omitted, existing widget syntax and built-in behavior remain unchanged.

Invalid global widget defaults are reported as recoverable configuration errors and the global defaults block is ignored for that application generation. Invalid type-specific defaults are isolated to the affected widget type so other valid defaults and explicit widget configuration remain active. `config:validate` remains strict and reports these errors instead of treating the configuration as valid.

Defaults can be defined globally and refined for a particular widget type:

```yaml
widget-defaults:
  global:
    cache: 30m
    new-tab: true

  types:
    rss:
      cache: 15m
      collapse-after: 8
    monitor:
      timeout: 5s
```

#### Resolution and precedence

Defaults are resolved from least specific to most specific:

```text
built-in widget default
        ↓
widget-defaults.global
        ↓
widget-defaults.types.<widget-type>
        ↓
widget instance
        ↓
child/source setting, where supported
```

The most specific explicitly configured value wins. Explicit widget and child/source settings therefore continue to override inherited defaults.

For example:

```yaml
widget-defaults:
  global:
    cache: 30m
  types:
    rss:
      cache: 15m

pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: rss
            feeds:
              - url: https://example.com/news.xml

          - type: rss
            cache: 5m
            feeds:
              - url: https://example.com/updates.xml
```

The first RSS widget uses the RSS type default of `15m`. The second uses `5m` because the widget instance is more specific.

Container widgets do not implicitly pass their type defaults to their children. Each child widget resolves defaults according to its own widget type. For example, an RSS widget inside a Status Bar, Group, or Stack still resolves RSS defaults independently.

#### Common capabilities

The following capabilities are common to registered widgets and may be configured under `widget-defaults.global` or `widget-defaults.types.<type>`:

| Name | Type | Description |
| ---- | ---- | ----------- |
| `title` | string | Default widget title |
| `icon` | string | Default widget title icon |
| `title-url` | string | Default URL opened by the widget title |
| `hide-header` | boolean | Whether the widget header is hidden |
| `css-class` | string | Default custom CSS class |
| `cache` | duration | Default duration-based refresh/cache interval where the widget supports configurable caching |
| `cache-cron` | string | Default cron-based refresh schedule where the widget supports configurable caching |
| `new-tab` | boolean | Whether links governed by the widget's common link policy open in a new tab |

`cache` and `cache-cron` are alternative forms of the same refresh scheduling capability and cannot both be configured at the same precedence level. A more-specific setting replaces either form inherited from a broader level. For example, a type-level `cache-cron` replaces a global `cache`, while an explicit widget `cache` replaces an inherited `cache-cron`.

`cache-cron` uses standard five-field cron expressions in minute, hour, day-of-month, month, and day-of-week order: `minute hour day-of-month month day-of-week`. Standard wall-clock descriptors such as `@hourly` and `@daily` are also supported. Seconds fields are not supported. The duration-style `@every` descriptor is intentionally not supported; use `cache` for duration-based scheduling.

Cron schedules use the Glance process timezone, which normally means the timezone configured for the Glance process or container. `CRON_TZ=` and `TZ=` prefixes are not supported.

Cron scheduling changes only the normal refresh cadence. A newly started or reloaded widget remains immediately eligible for its initial refresh. Existing refresh, retry, cancellation, degraded-state, stale-content, and live-update behavior remains unchanged.

`new-tab` is the canonical hierarchical setting for link destination, including the link on a visible widget title. When a widget or child exposes its own link setting, such as `same-tab`, that more specific setting controls the links it applies to.

#### Capability-specific defaults

Some capabilities are meaningful only for particular widget types. They can be configured under `widget-defaults.types.<type>` and, where supported, directly on widget instances or their child/source entries.

| Name | Type | Description |
| ---- | ---- | ----------- |
| `limit` | integer | Maximum number of displayed items |
| `collapse-after` | integer | Number of visible items before the remainder is collapsed |
| `collapse-after-rows` | integer | Number of visible rows before the remainder is collapsed |
| `timeout` | duration | HTTP request timeout |
| `allow-insecure` | boolean | Allow invalid/self-signed TLS certificates |
| `headers` | map | HTTP request headers |
| `basic-auth` | object | HTTP Basic Authentication credentials |

YAML aliases and merges preserve explicitly configured values, including `false` and `0s`, ahead of global and type defaults. Declared defaults have matching capability implementations; ARR, Seerr, Latest Media, Media History, Now Playing, and Torrenting inherit `allow-insecure`, and their supported type-level collapse settings apply consistently.

Applicability and inheritance scope are validated. A capability is applied only to widget types and scopes for which it has defined semantics; unsupported combinations are rejected rather than silently changing unrelated behavior.

List capabilities such as `limit` and `collapse-after` are not global defaults. They are available only for compatible widget types. `basic-auth` is also intentionally not global and is available only for compatible type, instance, or child/source scopes.

Shared HTTP clients allow same-origin redirects, but reject origin changes for requests carrying authentication, private custom headers, credential query parameters, or a replayable request body. Public GET redirects remain supported. Transport errors retain their safe cause and classification without exposing the request URL in logs or widget errors.

HTTP defaults apply only to widgets whose endpoint semantics support them. Timeout support is declared explicitly for server-fetching widgets, including provider-owned services; this does not automatically enable headers, authentication, or insecure TLS options. See [HTTP request timeouts](request-timeouts.md) for the complete scope table, centralized five-second baseline, and documented exceptions.

#### Child and source settings

Some widgets contain child entries or independently configurable remote sources. Supported defaults can flow to those entries while preserving explicit child/source overrides.

For example:

```yaml
widget-defaults:
  global:
    timeout: 10s
    headers:
      User-Agent: Glance

  types:
    rss:
      timeout: 5s
      basic-auth:
        username: reader
        password: ${RSS_PASSWORD}

pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: rss
            feeds:
              - url: https://example.com/feed.xml
              - url: https://example.com/private.xml
                timeout: 15s
```

The first feed inherits the RSS type timeout of `5s`. The second explicitly uses `15s`.

Inherited HTTP headers are merged with more-specific headers. When the same
name is configured at several levels, the most-specific value wins regardless
of capitalization. For a Monitor `Host` override, use the same spelling at
every level so the request's [Host validation](widgets/monitor.md#sites) can
distinguish an override from conflicting entries. Dedicated authentication
settings take precedence over an inherited or custom `Authorization` header.

#### Backward compatibility

`widget-defaults` is additive and optional. A valid configuration that does not use it continues to use the existing widget-specific syntax and built-in defaults. Existing names such as `same-tab` remain valid and do not produce deprecation warnings merely because `new-tab` is the canonical hierarchical capability name.

## Decorations

Optional global lights and footer artwork are configured under `decorations`.
See [Decorations](decorations.md) for presets, custom designs, annual schedules,
defaults, artwork sources, and complete examples. Decorations are independent
of the existing Glance theme picker.

## Icons

The common widget `icon` property adds an optional icon immediately before the widget title. It accepts a direct image URL or an icon name from one of the supported libraries using the prefixes below. The same icon syntax is also used by widget-specific item and service icons, such as Monitor entries, Bookmarks, and Docker containers.

```yml
icon: si:immich # si for Simple icons https://simpleicons.org/
icon: sh:immich # sh for selfh.st icons https://selfh.st/icons/
icon: di:immich # di for Dashboard icons https://github.com/homarr-labs/dashboard-icons
icon: hla:linux # hla for Homelab SVG Assets https://github.com/loganmarchione/homelab-svg-assets
icon: mdi:camera # mdi for Material Design icons https://pictogrammers.com/library/mdi/
icon: twemoji:1f383 # Twemoji jack-o'-lantern (Unicode codepoint)
```

Widget title icons are rendered only when the widget has a non-empty title. When `title-url` is configured, the icon and title are part of the same link. `hide-header: true` suppresses the title icon together with the header. Group child icons appear in their group tabs, while widgets inside a Stack render title icons in their normal headers.

Title icons participate in `widget-defaults`, so they can be configured globally, by widget type, or on an individual widget using the normal precedence rules. An explicit empty value (`icon: ""`) suppresses an inherited title icon. Widget-specific item or service icons remain independent of the widget title icon.

The `twemoji:` prefix accepts a lowercase Unicode codepoint sequence, such as
`twemoji:1f47b` (ghost) or `twemoji:1f1fa-1f1f8` (US flag). It loads pinned
Twemoji SVG artwork from jsDelivr without automatic color inversion. See
[artwork sources and attribution](decorations.md#artwork-and-preset-maintenance).

Prefix an icon value with `auto-invert ` to automatically invert it for dark themes. The `si:` and `mdi:` prefixes enable auto-inversion automatically.

The `sh:` and `di:` prefixes request SVG icons by default. If an icon is only available as a PNG, add the extension to its name. The `hla:` prefix uses Homelab SVG Assets, which provides SVG icons:

```yaml
icon: sh:unmanic.png
```

> [!NOTE]
>
> The icons are loaded externally and are hosted on `cdn.jsdelivr.net`, if you do not wish to depend on a 3rd party you are free to download the icons individually and host them locally.

Icons from the Simple icons library as well as Material Design icons will automatically invert their color to match your light or dark theme, however you may want to enable this manually for other icons. To do this, you can use the `auto-invert` prefix:

```yaml
icon: auto-invert https://example.com/path/to/icon.png # with a URL
icon: auto-invert sh:glance-dark # with a selfh.st icon
```

This expects the icon to be black and will automatically invert it to white when using a dark theme.

If there is no `.svg` version available for a `selfh.st` or `Dashboard` icon, then you can add the image extension of the format you wish to use.
```yaml
icon: sh:glance.png # use the .png version of the icon
icon: sh:glance.webp # use the .webp version of the icon
```

## Config schema

For property descriptions, validation and autocompletion of the config within your IDE, @not-first has kindly created a [schema](https://github.com/not-first/glance-schema). Massive thanks to them for this, go check it out and give them a star!

## Authentication

To make sure that only you and the people you want to share your dashboard with have access to it, Glance supports local username/password authentication and OpenID Connect (OIDC). Both methods are configured through the top-level `auth` property and can be enabled independently or together. After authentication, Glance returns users to the originally requested dashboard or page when the route remains valid. This also applies to guest authentication. Existing dashboard and page authorization still applies; restricted destinations remain inaccessible. Invalid or unknown return paths fall back to the normal landing page. Only the page path is preserved, not arbitrary query parameters.

For local username/password authentication:

```yaml
auth:
  secret-key: # this must be set to a random value generated using the secret:make CLI command
  users:
    admin:
      password: 123456
    user:
      password: 123456
```

To generate a secret key, run the following command:

```sh
./glance secret:make
```

Or with Docker:

```sh
docker run --rm ghcr.io/samcro1967/glance:latest secret:make
```

### OpenID Connect (OIDC)

Glance can authenticate users through an OpenID Connect identity provider. OIDC can be used by itself or alongside local username/password authentication.

```yaml
auth:
  secret-key: ${GLANCE_AUTH_SECRET_KEY}
  oidc:
    issuer: https://accounts.google.com
    client-id: ${GLANCE_OIDC_CLIENT_ID}
    client-secret: ${GLANCE_OIDC_CLIENT_SECRET}
    provider-name: Google
    allowed-users:
      - user@example.com
      - another-user@example.com
```

`issuer`, `client-id`, and `client-secret` are required when OIDC is configured. `provider-name` is optional and controls the provider name displayed on the login page and for the signed-in user. When omitted, Glance uses a generic SSO label rather than inferring a provider name from the issuer.

Glance requests the `openid` and `email` scopes. The authorization flow uses state, nonce, and PKCE protection. Logging out ends the Glance session and returns to the Glance login page; it does not log the user out of the external identity provider.

`allowed-users` is optional. When omitted or empty, any identity that successfully authenticates with the configured OIDC provider can access Glance. When entries are configured, the provider must supply a verified `email` claim and the email address must exactly match an allowed entry, ignoring letter case and surrounding whitespace. Other identity claims are not used as authorization fallbacks.

Register the externally accessible Glance callback URL with the identity provider. For example:

```text
https://glance.example.com/auth/oidc/callback
```

If Glance is hosted beneath a configured `server.base-url`, include that base path in the externally registered callback URL.

Glance normally derives the callback URL from the incoming request host, the recognized scheme, and `server.base-url`. Use `auth.oidc.redirect-url` to set a fixed callback URL when the provider-facing address cannot be derived from the request. The value must be an absolute HTTPS URL and must point to the Glance callback route, including any external base path. Register that exact URL with the provider.

OIDC should be exposed through HTTPS so authentication cookies can be handled securely. When TLS terminates at a reverse proxy, configure `server.proxied` appropriately and use `server.trusted-proxies` where possible so forwarded HTTPS state is accepted only from trusted proxy peers.

Client secrets and the Glance authentication secret should not be committed directly to configuration files. Glance configuration variable substitution can be used, as shown above, to provide them through the environment or another supported secret mechanism.

OIDC configuration participates in normal Glance configuration reloads. Glance checks `allowed-users` at sign-in and on subsequent requests from existing OIDC sessions. After an accepted reload, an OIDC session whose identity is absent from a nonempty allowlist loses access on its next request. Older OIDC sessions without a verified email must sign in again to use a nonempty allowlist. Rotating `secret-key` invalidates existing Glance sessions globally.

### Guest dashboard access (fork feature)

Guest access is **disabled by default**. To show a **Continue as Guest** button on the login page, configure an authentication secret and explicitly grant named dashboards and optionally their pages:

```yaml
auth:
  secret-key: ${GLANCE_AUTH_SECRET_KEY}
  guest:
    enabled: true
    hide-footer: true
    dashboards:
      Default:
        - sports  # only the Sports page is guest-accessible
```

The dashboard names must match `dashboards` keys; page entries must match pages belonging to that dashboard. An omitted or empty page list grants all pages of that dashboard. Unknown names and duplicate page grants fail configuration validation. Guest access requires at least one dashboard and a configured authentication secret. Guest-only configurations have the same secret-key encoding and length requirements as local and OIDC authentication. Generate the secret using `secret:make`. Local accounts and OIDC may remain enabled alongside guests.

When HTTPS terminates at a reverse proxy, configure `server.proxied: true` so Glance recognizes the forwarded HTTPS request. Configure `server.trusted-proxies` for the direct proxy peers where possible. Otherwise, same-origin guest login requests can be rejected with HTTP 403 because the browser uses HTTPS while Glance sees an HTTP connection.

Guest sessions use a distinct signed V4 identity and expire like other sessions. Removing guest access invalidates guest sessions on subsequent requests. Dashboard and page navigation, direct routes, page content, widget content, search, and live-update subscriptions are restricted to granted pages. Guest sessions cannot access operator diagnostics, personal-state storage, the resource proxy, or documentation routes. Do not place sensitive information in a guest-accessible widget or page; guest grants are not widget-level redaction rules.

`auth.guest.hide-footer` optionally suppresses the entire footer for authenticated guest sessions, including custom footer content, decorations and footer micro-widgets. It defaults to `false` for backward compatibility. Named users and the login page retain their normal footer behavior. Guest restrictions on direct global widget requests remain in effect regardless of this setting.

### Dashboard authorization

When named dashboards are configured, Glance can restrict each dashboard to specific authenticated users or reusable groups. Dashboard authorization works with both local username/password authentication and OIDC.

```yaml
auth:
  secret-key: ${GLANCE_AUTH_SECRET_KEY}

  users:
    mark:
      password-hash: ${MARK_PASSWORD_HASH}
    kellie:
      password-hash: ${KELLIE_PASSWORD_HASH}

  groups:
    family:
      users:
        - mark
        - kellie
    admins:
      users:
        - mark

  access:
    dashboards:
      Default:
        groups:
          - family
      Admin:
        groups:
          - admins
        users:
          - admin@example.com
```

`groups` defines reusable sets of authorization identities. Groups contain users directly and cannot contain other groups. Defining groups by itself does not enable dashboard authorization.

For example, adding `pages: [sports]` beneath a `Default` dashboard access rule limits that rule to the Sports page. Page names must match pages assigned to that dashboard; unknown or duplicate page grants fail configuration validation.

`access.dashboards` defines the dashboard access policy. A dashboard is accessible when the authenticated identity is listed directly under `users` or belongs to any group listed under `groups`. Direct users and groups can be combined in the same rule.

For local authentication, the authorization identity is the configured username and matching is case-sensitive. For OIDC, dashboard authorization uses the provider's verified `email` claim, normalized for letter case and surrounding whitespace. An OIDC identity without a verified email cannot use dashboard authorization. `oidc.allowed-users` remains a separate global OIDC authentication admission control: an identity must first be admitted by `allowed-users`, when configured, before dashboard authorization is evaluated.

Dashboard authorization is optional. When `auth.access.dashboards` is omitted or empty, existing authentication and dashboard behavior is unchanged. Once at least one dashboard access rule is configured, authorization is enabled and dashboards are deny-by-default: every accessible dashboard must have an explicit rule granting the authenticated identity access. Dashboard access rules require named dashboards and do not apply to legacy configurations that use standalone pages without dashboards.

Dashboard access rules can optionally include a `pages` list to restrict an authenticated identity to specific pages in that dashboard. When `pages` is omitted or empty, all pages in the granted dashboard are accessible. A page is accessible when it belongs to at least one dashboard through which the identity is permitted to access that page. This means a page shared by multiple dashboards remains accessible through any authorized containing dashboard, while a page that belongs only to unauthorized dashboards is inaccessible. Dashboard navigation is filtered to dashboards available to the current identity.

Authorization preserves the existing dashboard routing topology. Granting access to a page through one dashboard does not create a new route for that page through another dashboard. For example, a page assigned only to an `Admin` dashboard does not become available at the Default dashboard's page route merely because the current user can access `Admin`.

After authentication, requests for unauthorized dashboards and pages return HTTP 404 so their existence is not advertised through normal dashboard routing. Unauthenticated requests continue to use the normal authentication flow.

Dashboard authorization participates in normal Glance configuration reloads. A successfully reloaded policy is used for subsequent requests from existing authenticated sessions; changing dashboard grants therefore does not require those users to sign in again. Glance also continues to enforce the separate `oidc.allowed-users` policy for OIDC sessions.

These rules protect dashboard and page access through the Glance UI and normal page routes. They are not a general resource-level or multi-tenant security boundary: widgets do not have independent ACLs. Guest sessions have additional page-aware widget-content and live-update restrictions, but static assets and other underlying resources are not a general multi-tenant isolation boundary. Do not rely on dashboard authorization to protect secrets that those resources themselves expose.

### Using hashed passwords

If you do not want to store plain passwords in your config file or in environment variables, you can hash your password and provide its hash instead:

```sh
./glance password:hash mysecretpassword
```

Or with Docker:

```sh
docker run --rm ghcr.io/samcro1967/glance:latest password:hash mysecretpassword
```

Then, in your config file use the `password-hash` property instead of `password`:

```yaml
auth:
  secret-key: # this must be set to a random value generated using the secret:make CLI command
  users:
    admin:
      password-hash: $2a$10$o6SXqiccI3DDP2dN4ADumuOeIHET6Q4bUMYZD6rT2Aqt6XQ3DyO.6
```

### Preventing brute-force attacks

Glance will automatically block IP addresses of users who fail to authenticate 5 times in a row in the span of 5 minutes. In order for this feature to work correctly, Glance must know the real IP address of requests. If you're using a reverse proxy such as nginx, Traefik, NPM, etc, you must set the `proxied` property in the `server` configuration to `true`:

```yaml
server:
  proxied: true
```

When set to `true`, Glance can use `X-Forwarded-For` to determine the original client address. When `trusted-proxies` is configured, Glance walks the forwarded chain from the direct peer toward the client, skips only explicitly trusted proxy hops, and uses the first untrusted address. Legacy `proxied: true` configurations without `trusted-proxies` retain the historical rightmost-forwarded-address behavior, so the reverse proxy must continue to normalize the header safely.

For additional protection against spoofed forwarding headers, configure `trusted-proxies` with the hostnames, IP addresses or CIDR ranges of the reverse proxies that connect directly to Glance. When configured, forwarding headers from other peers are ignored.

## Server
Server configuration is done through a top level `server` property. Example:

```yaml
server:
  port: 8080
  assets-path: /home/user/glance-assets
```

### Properties

| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| host | string | no |  |
| port | number | no | 8080 |
| https | boolean | no | false |
| proxied | boolean | no | false |
| trusted-proxies | list | no | |
| base-url | string | no | |
| assets-path | string | no |  |
| personal-state | object | no | disabled |
| resource-proxy | object | no | disabled |
| frontend-diagnostics | boolean | no | false |
| config-inspector | object | no | [disabled](#configuration-inspector) |

#### `host`
The address which the server will listen on. Setting it to `localhost` means that only the machine that the server is running on will be able to access the dashboard. By default it will listen on all interfaces. Changing this property while Glance is running requires a manual restart; an automatic configuration reload that changes it is rejected while the existing application continues running.

#### `port`
A number between 1 and 65,535, so long as that port isn't already used by anything else. Changing this property while Glance is running requires a manual restart; an automatic configuration reload that changes it is rejected while the existing application continues running.

#### `https`

Treats incoming requests as HTTPS for authentication cookies and OIDC callback URL generation. Deploy Glance behind an HTTPS endpoint before enabling this setting. The Glance listener still serves HTTP. With a TLS-terminating reverse proxy that sends `X-Forwarded-Proto`, use `proxied` and `trusted-proxies` to detect HTTPS from trusted peers.

#### `personal-state`

Optionally stores supported user-specific widget state on the Glance server instead of only in the browser. This is disabled by default and requires authentication so state can be isolated by the authenticated user identity.

```yaml
server:
  personal-state:
    enabled: true
    path: /app/data/personal-state.json
```

| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| enabled | boolean | no | false |
| path | string | when enabled | |

The `path` must be absolute. Glance creates the parent directory when the first state write occurs and writes the state file atomically with private file permissions. If an existing state file is empty or malformed, Glance quarantines it with a timestamped `.corrupt-*` suffix, logs the recovery, and starts with an empty store. Unsupported format versions remain fatal so an unknown or newer state format is never overwritten. Each identity may store up to 512 IDs per supported namespace and the complete persisted document is limited to 8 MiB; writes that would exceed those bounds are rejected. When running Glance in a container, place this path on a persistent writable volume if the state should survive container replacement.

When enabled, the To-do and Timer widgets use authenticated server-side state. On first use, if no server value exists for a widget, Glance migrates valid state from that browser profile's existing local storage and removes the local copy only after the server write succeeds. After migration, server state is authoritative. Disabling this feature restores the existing browser-local behavior.

Personal state is keyed by authenticated identity, widget type, and widget `id`; raw usernames or OIDC principals are not used as on-disk keys.

#### `proxied`
Set to `true` if you're using a reverse proxy in front of Glance. This will make Glance use the `X-Forwarded-*` headers to determine the original request details.

#### `trusted-proxies`
An optional list of hostnames, IP addresses or CIDR ranges for reverse proxies that connect directly to Glance. When configured, Glance only trusts `X-Forwarded-*` headers when the direct peer matches a configured address, range or resolved hostname. This prevents an untrusted client that can connect directly to Glance from spoofing forwarded request information.

Individual IPv4 and IPv6 addresses, CIDR ranges, local hostnames, fully qualified domain names and Docker service names are supported. These may be mixed in the same list. This property requires `proxied` to be `true`. If omitted, `proxied: true` retains the existing behavior for backward compatibility.

Hostnames use the system resolver, including Docker DNS. Results are cached for 15 seconds and refreshed on demand with a two-second resolution deadline. Address changes require no restart or reload. Expired answers are replaced, and failed or empty answers do not grant trust. Numeric addresses remain independent of DNS failures. Unresolved names never enable legacy unrestricted trust. Only configure names whose DNS resolution and ownership you trust. Cached addresses may remain trusted until expiration; hostname trust is not cryptographic authentication.

#### `base-url`
The base URL that Glance is hosted under. No need to specify this unless you're using a reverse proxy and are hosting Glance under a directory. If that's the case then you can set this value to `/glance` or whatever the directory is called. Note that the forward slash (`/`) in the beginning is required unless you specify the full domain and path.

> [!IMPORTANT]
> You need to strip the `base-url` prefix before forwarding the request to the Glance server.
> In Caddy you can do this using [`handle_path`](https://caddyserver.com/docs/caddyfile/directives/handle_path) or [`uri strip_prefix`](https://caddyserver.com/docs/caddyfile/directives/uri).

#### `assets-path`
The path to a directory that will be served by the server under the `/assets/` path. This is handy for widgets like the Monitor where you have to specify an icon URL and you want to self host all the icons rather than pointing to an external source. If a configured assets path is unavailable or is not a directory, Glance reports a recoverable configuration error, disables the custom assets path for that application generation, and continues serving the remaining dashboard. `config:validate` remains strict and reports the configuration as invalid.

#### `resource-proxy`

The optional resource proxy allows an HTTPS Glance dashboard to display images provided by explicitly authorized HTTP-only services without exposing the upstream resource URL or credentials embedded in that URL to the browser. The proxy is disabled when `resource-proxy` is omitted or when no allowed origins are configured.

```yaml
server:
  resource-proxy:
    allowed-origins:
      - http://plex:32400
      - http://sonarr:8989
      - http://radarr:7878
```

Each entry in `allowed-origins` must be an HTTP origin consisting only of a scheme, host or IP address, and optional port. Matching is performed against the exact normalized origin, including the effective port. Wildcards and CIDR ranges are not supported, and configured origins cannot contain user information, paths other than `/`, queries, or fragments. Private and loopback addresses are permitted when explicitly configured so the proxy can intentionally reach internal services.

Custom API templates opt individual resource URLs into this behavior with the `proxyURL` helper:

```gotemplate
<img src="{{ proxyURL $imageURL }}">
```

When `$imageURL` belongs to an allowed HTTP origin, `proxyURL` returns a Glance-local `/api/resource-proxy/` URL containing an opaque identifier rather than the upstream URL. This is useful when an internal service requires credentials in an image URL: the credential-bearing upstream URL remains server-side instead of being rendered into browser HTML, browser history, or normal resource requests. Template-level `proxyURL` calls retain their existing passthrough behavior for URLs that are not eligible for the configured proxy. Browser-managed image surfaces apply a stricter policy: HTTPS and local relative images are rendered normally, allowlisted HTTP images are proxied, and non-allowlisted HTTP, protocol-relative, credential-bearing, or unsupported-scheme images are omitted rather than emitted as insecure browser requests. Configured branding images, icon fields, and provider images from RSS, Twitch, and Videos use this browser-image policy automatically, alongside the existing page, widget, bookmark, monitor, footer micro-widget, Docker-label, Status Bar Custom API, and media image integrations.

Static widget HTML is refreshed after image-provider binding. Existing opaque registrations survive reloads with the same normalized allowed-origin policy, preserving artwork in reused widget data. Policy changes and process restarts create a new registry; registry capacity remains bounded.

The resource endpoint uses normal Glance authentication. Upstream requests use a dedicated HTTP transport that does not inherit environment proxy settings. Browser cookies, authorization, and arbitrary request headers are not forwarded upstream, and upstream cookies are not relayed to the browser. Redirects are followed only when they remain within the originally authorized origin; redirecting to another origin is rejected even when that second origin is separately allowlisted.

Proxy responses are limited to 10 MiB and supported raster image content types: JPEG, PNG, GIF, WebP, AVIF, and ICO. SVG and general-purpose HTML, XML, JSON, JavaScript, CSS, video, audio, PDF, and arbitrary binary responses are rejected. Proxy failures retain normal HTTP failure semantics while server diagnostics avoid logging the credential-bearing upstream URL.

#### `frontend-diagnostics`
Enables additional runtime diagnostics intended for development, troubleshooting, and performance investigation. It defaults to `false` and is not required for normal dashboard operation.

When enabled, Glance records structured browser lifecycle, error, live-update, page-loading, and performance telemetry in the server logs. Performance diagnostics include page-content and initialization timing, live widget replacement timing, browser performance snapshots, long-task observations, and page resource and DOM measurements. Backend HTTP request timing is also recorded so browser-side observations can be correlated with server-side request latency.

Validated browser telemetry is also retained in a bounded in-memory diagnostic store for the lifetime of the running application and is summarized by `/api/diagnostics/report`. The report includes aggregate browser activity, problem counts, a bounded recent-problem history, and up to 20 recent results from actively requested browser diagnostics without treating historical browser problems as current backend degradation. When frontend diagnostics are disabled, the report states that explicitly; when enabled but no browser telemetry has been received, it reports that state rather than implying browser health.

Enabled diagnostics also provide a typed backend-to-browser diagnostic command channel over the existing live-update connection. When dashboard authorization is configured, operator authorization means the authenticated identity can access every configured runtime dashboard. The operator-authorized `POST /api/frontend-diagnostics/performance-snapshot`, `POST /api/frontend-diagnostics/long-task-capture`, and `POST /api/frontend-diagnostics/runtime-state` endpoints broadcast the corresponding operation to currently connected Glance browsers and return HTTP 202 with a command ID; browser results arrive asynchronously and include that command ID for correlation in structured logs and the `RECENT ACTIVE DIAGNOSTIC RESULTS` section of `/api/diagnostics/report`. A performance snapshot reports browser performance, navigation, resource, and memory observations. Long-task capture observes long tasks for a fixed 30-second interval. Runtime state reports visibility, online and live-update connection state, and in-flight or pending live widget replacements. A request can therefore produce results from multiple connected pages or browser sessions. The command channel accepts only diagnostic operations explicitly implemented by Glance and does not provide arbitrary command arguments or remote JavaScript execution.

Go `pprof` endpoints are enabled at the same time on a separate loopback-only listener at `127.0.0.1:6060`. The profiling listener is not registered on the normal Glance HTTP router and is therefore intended for local diagnostic access from the Glance host. The repository Makefile provides controlled capture and summary targets for development use.

> [!IMPORTANT]
>
> When installing through docker the path will point to the files inside the container. Don't forget to mount your assets path to the same path inside the container.
> Example:
>
> If your assets are in:
> ```
> /home/user/glance-assets
> ```
>
> You should mount:
> ```
> /home/user/glance-assets:/app/assets
> ```
>
> And your config should contain:
> ```
> assets-path: /app/assets
> ```

##### Examples

Say you have a directory `glance-assets` with a file `gitea-icon.png` in it and you specify your assets path like:

```yaml
assets-path: /home/user/glance-assets
```

To be able to point to an asset from your assets path, use the `/assets/` path like such:

```yaml
icon: /assets/gitea-icon.png
```

## Configuration inspector

The configuration inspector is disabled by default. Enable it to give selected
administrators a read-only view of dashboard membership, page and widget
structure, supported properties, and include ownership. It uses the existing
local or OIDC login. Writing requires separate editor enablement and grants.

```yaml
server:
  config-inspector:
    enabled: true
auth:
  config-inspector:
    local-users: [admin]
    oidc-users: [admin@example.com]
```

Use `local-users` for configured local accounts and `oidc-users` for email
addresses verified by the configured OIDC provider. OIDC email matching uses
the same exact, case-insensitive comparison as `auth.oidc.allowed-users` and
ignores surrounding whitespace. Sessions without a verified email cannot use
an email grant. The global OIDC allowlist and existing dashboard and page
access rules still apply. Only explicitly granted users who can access every
dashboard and page can open the inspector. Guests cannot use it.

For a grant pinned to a specific provider account, use the optional
`oidc-subjects` list under `auth.config-inspector`. Each entry contains the
exact configured `issuer` and the provider-assigned `subject` (`sub`).
`oidc-users` and `oidc-subjects` grant access independently. An email grant
follows the address if the provider assigns it to another account. A subject
grant stays with the original account if its email changes. Review email
grants when addresses are reassigned or the configured provider changes.

Accepted reloads apply grant and enablement changes to subsequent requests,
including requests from a workspace opened earlier. Disable the inspector
in the same change if removing its last grant.

Select **Inspect config** in the dashboard switcher or the mobile
navigation menu. Select a node in **Structure** or a card in **Layout**
to inspect its properties. The layout displays structural placeholders for
widgets. Use the arrow keys to move through the structure tree, Right and
Left to expand or collapse a branch, and Enter or Space to select a node.
On narrow screens, switch among **Structure**, **Layout**, and **Settings**
using the panel buttons. On desktop, use **Panel widths** to give one panel
more space.

Inspect and Edit share the same workspace styling, structural presentation,
search, pane controls and navigation. Inspect displays the already authorized
snapshot values and never acquires writable capabilities or presents mutation
controls. Choose **Global** in the Configuration selector for global settings
and **Files & includes**. The read-only source inventory, diagnostics and widget
reference remain available for inspection. A source definition can
appear in more than one include occurrence. The inspector labels these with
opaque numbers and marks protected or ambiguous ownership. Values are shown
only for supported properties with safe provenance. Credentials, variable
references, Custom API templates and other protected values remain hidden.
Files reached through symlinks are protected, including links to files inside
the configuration directory and links in parent directories. Includes reached
through a protected source remain protected. Glance still loads these files
normally. If the platform cannot verify a rooted lookup without symlinks, the
inspector treats the source as protected.

The inspector requires complete source ownership for exposed scalar values and
their field names. A value near an include boundary may remain hidden if its
end cannot be established from the YAML parser's source locations. Aliases
and structure supplied by variable expansion can also leave parts of the
snapshot opaque.

Refresh the snapshot after a manual edit. If Glance rejected the reload, the
inspector distinguishes the last accepted snapshot from the rejected source.

The inspector supports up to 262,144 expanded YAML lines and 8 MiB of expanded
YAML, subject to the independent source and snapshot limits. Source capture
counts each include occurrence, including repeat reads of the same file, against
256 occurrences and 4 MiB of source bytes. Expansion can exceed that byte count
because it adds indentation. The inspector also bounds syntax traversal at
65,536 nodes and depth 96, and bounds projection at 1,600 pages, 1,600 dashboards,
1,600 widget and widget-default entries, 3,200 dashboard page memberships,
24 widget nesting levels, and 4 MiB of snapshot JSON. If a nested include crosses
the line budget, the displayed count reflects the completed root expansion.

### Configuration editor API

The editor is disabled by default. To enable its API, configure a dedicated
private recovery directory and give each operator a writer grant. A writer
grant also permits inspection. Use `auth.config-inspector` for readers and
for writers who should retain inspection after their writer grant is
removed. For example, an existing local account called `operator` can use
this configuration.

```yaml
server:
  config-inspector:
    enabled: true
    editor:
      enabled: true
      origin: https://glance.example.net
      recovery-directory: /var/lib/glance/config-recovery
      coordination: cooperative
auth:
  config-inspector-writers:
    local-users: [operator]
```

Writer grants accept the same local usernames, verified OIDC emails and pinned
subjects as inspector grants. Access still requires authority for every
dashboard and page. HTTPS is required by default. Existing deployments can
continue to use the singular `origin` property. Use `origins` to approve
multiple addresses. Configure one of these properties. Glance rejects both
properties together, empty lists, and duplicate origins after normalization.

Each origin is an exact scheme, hostname or IP address, and effective port.
Hostname case and explicit default ports are normalized. Put IPv6 literals in
brackets. Leave off the trailing slash, paths, queries, fragments, credentials,
and wildcards. A different scheme, hostname, or nondefault port requires its
own entry. Editor API requests stay same-origin with the destination even
when both origins are approved. An editor draft and its transaction receipt
belong to the origin that issued them.

For HTTP-only local-writer access over a LAN or VPN, replace the `origin`
in the example above and add `allow-insecure` under the same `editor` mapping:

```yaml
      allow-insecure: true
      origin: http://osu.glance:8092
```

For both a TLS-terminating reverse proxy and direct HTTP, replace `origin`
with the following properties:

```yaml
      allow-insecure: true
      origins:
        - https://glance.example.net
        - http://osu.glance:8092
```

HTTP exposes authentication credentials, session cookies, and configuration
traffic to anyone who can observe or modify that traffic. HTTPS is recommended.
An origin list does not restrict which clients can reach the server. Apply
network restrictions independently. OIDC setup continues to require an
HTTPS callback URL.

For Caddy or another reverse proxy, set `server.proxied`, explicitly list
the direct proxy peers under `server.trusted-proxies`, and pass the public
Host and scheme. Any forwarded host must match Host. Direct HTTP access
can coexist with proxy support when it comes from a peer outside the trusted
proxy list. If `server.https` forces secure authentication cookies, ordinary
HTTP clients may be unable to authenticate. Prefer trusted proxy scheme
detection in mixed deployments to keep HTTPS cookies secure.

If **Edit config** is unavailable, check the URL against the approved origin,
the transport and proxy settings, and the signed-in user's writer and dashboard
grants. Check Glance's startup or reload diagnostics for invalid settings and
verify that the editor's recovery directory and writable configuration
sources are available. A change to the approved origins takes effect when
Glance accepts the configuration reload. The editor cannot modify its own
origin settings or grant itself authority.

On Docker, configure the reverse proxy service name (for example, caddy) under server.trusted-proxies when Glance and the proxy share a network with trusted DNS resolution. A reserved proxy IP address or dedicated trusted network CIDR can also be used, provided every member is trusted to assert forwarding headers. Leave the backend port unpublished.

Open **Edit config** from a dashboard page. Use **Configuration** to select
**Global** or a dashboard by name. Selecting a dashboard makes its **Page**
picker available. **Structure** contains the selected page and its
widgets, including page-owned status bars, or the global configuration areas.
Structure and Layout share column width labels, group names and member counts.
Both distinguish columns and nested containers with subtle shaded surfaces.
Generated group names summarize the first two members and indicate additional
members. Unnamed widgets use a source-verified inherited title when available,
otherwise a readable type name. Protected titles remain redacted. Local asset
and Unicode icon previews reuse verified editor controls; other icons retain
the generic fallback. The configured YAML and source identities remain unchanged. Selecting an item in either pane reveals the corresponding
selection in the other where available. Selecting a Layout item outside the
Structure search results clears that search to reveal the item.
On a narrow screen, selecting an item opens **Settings**. Use **Structure**
to return to the configuration tree, or **Layout** to work on the page.
Tablet layouts keep Settings alongside Structure or Layout. Desktop gives
most space to Layout by default. Use the **Structure**, **Layout** and
**Settings** buttons next to **Panel widths** to show or hide each panel
independently. At least one available panel must remain visible. Resize the
visible panels using the splitters or their arrow keys when a splitter is
available. Layout also shows global settings, themes, widget defaults, footer, files
and includes.
Desktop panel visibility and sizing preferences apply only to this browser.
The editor uses the active Glance theme, compact navigation actions,
and subtle surfaces to distinguish columns and nested widget groups.
On touch screens, controls retain larger hit targets; keyboard focus
and system reduced-motion preferences are respected.

Layout shows the configured order and size labels, including empty columns
and the head and bottom widget areas. In the editor, side-by-side canvas
columns start at equal widths. Drag a column divider or use its arrow keys
to adjust adjacent columns. **Reset column widths** restores equal widths
for that column count. The browser remembers these canvas widths locally.
When there is too little space, the columns stack in configuration order.

To change the dashboard itself, select the page or one of its columns and
use **Dashboard column sizes** in Layout. The choices follow the page’s
supported column combinations. Review and apply the change to update YAML
and keep existing widgets in their columns. Use **Column 1**, **Column 2**,
and the other column controls to focus a column, then choose **All columns**
to show the page. Staging a structural operation shows the entire page so
its effects and destination can be seen together.
Groups list their members vertically. Split columns stay side by side where
there is room. Use the disclosure beside a container heading to expand it;
the number beside its name shows the member count. Selection and expansion
are separate controls. Empty regions offer **Add widget** when the source
permits creation.

The Settings form shows the selected item’s own properties. Its context line
identifies the enclosing configuration. Use Structure or Layout to select a
different item. **Find properties** searches the current item when it has
properties. **Show all settings** reveals additional eligible defaults and
inherited settings. **Source** shows the verified relative filename, line when
available, and shared usage as noninteractive text. Use Global **Files & includes**
to manage eligible root include references.
The dashboard link
shows **Inspect config** when the session has read access and the editor
cannot confirm writable fields. The workspace explains why editing is
unavailable for an authorized writer. When an edit session expires, the
workspace shows its read-only state next to **Refresh**. Use **Refresh** to
start a new session and stage any discarded changes again. Controls follow
the property type.
The reset control (with the accessible label **Use default** or
**Use inherited value**) removes an eligible override when applied. Boolean
controls keep their native checkbox behavior, with a mixed state for
values that are not explicitly set. **Review & apply** shows the
staged changes and asks for confirmation when an operation removes an item or
affects multiple dashboards. **Apply changes** submits the reviewed edits.
You can stage up to 16 ordinary edits across at most eight verified source
files in one Apply. Review groups changes under verified relative filenames,
with a generic source label when a filename cannot be shown. **Undo** and
**Redo** restore previous unapplied draft states in the current editing
context. Switching configuration areas keeps the current draft, but clears
undo history because obsolete handles may no longer be valid. Remove an
individual change in review, or use **Discard** and confirm to clear the
draft. Use the layout controls to switch between a staged structural preview
and the accepted layout. The preview does not write YAML, activate widgets,
or run templates.
After a conflict, review the refreshed
configuration before staging again. If the Apply response is interrupted,
use **Check apply status** to retrieve its outcome.

#### Structural editing

Structure is a read-only navigator in both Inspect and Edit. Select any
page, column, region, widget or collection member there to synchronize its
selection with Layout. All management controls are in **Layout**. Select a
card to reveal its verified **Add**, **Remove**, **Move up**, **Move down**,
include and other eligible same-container actions. Dismiss an item menu
with Escape or by clicking outside. **Settings** shows only scalar and
template properties of the selected item, with reset/default and inheritance
information; child properties and management controls never appear there.
Column insertion must satisfy the page width and grid constraints. Remove
widgets from a nonempty column before removing the column.

**Duplicate**, **Duplicate to**, **Move to another location**, and
multi-widget cross-container transfers are retired. Existing same-container
item reordering stays available, including inside nested property collections.
The editor never offers retired operations or accepts them through a forged
or stale write selector.

Create groups through the widget library and add compatible widgets
inside them. **Ungroup** removes an eligible group wrapper and keeps its
children in order. Ungrouping requires literal, contiguous entries in a
verified source.
Group wrappers with settings other than the title and member list remain
operator-managed for ungrouping. Shared includes, incompatible container
types, invalid last-child removals, and protected settings may limit the
actions. A structural operation is staged as one transaction. Apply,
discard, or undo it before staging a different structural operation.

The editor retrieves capabilities for the selected Global or page/dashboard
context. It checks at most 12,000 candidate controls and returns at most 4,096
write handles per context, so an unrelated page cannot consume the selected
page's budget. Direct page settings and structural controls are prioritized.
An individual context can still exceed its limits; the editor identifies this
condition and does not imply that missing controls were checked. Navigation
keeps the same edit revision, expiry and file grouping, retaining at most the
16 handles for a staged draft in addition to the current context's handles.
If the context or its draft can no longer be verified, editing stops and the
workspace explains that the draft needs to be staged again. Simultaneous
workspaces for the same writer share the existing session context and may
invalidate each other's draft handles; use one workspace for a staged edit.
All available controls still use the same source and transaction safeguards.
Refresh the workspace or reload the browser after correcting source filesystem permissions or metadata. Editing eligibility is checked again even when the accepted configuration contents are unchanged.

The writable profile requires a local Linux ext filesystem with writable
configuration directories. Individual-file mounts, symlinks, hardlinks and
unverified metadata leave the affected sources read-only. An Apply may change
at most eight physical sources, with at most 4 MiB of captured preimages and
4 MiB of replacement bytes across the batch. Ordinary supported settings are discovered from Glance's
configuration definitions, including settings in existing nested objects and
list items. Omitted fields can be set in an eligible block mapping. Glance can
remove overrides on their own lines when the edit preserves comments. A shared
page setting shows the affected dashboard count before Apply. Configuration
with ambiguous ownership remains protected.

The **Add** control for an eligible destination in Layout opens its
creation form. Destinations include page regions, columns, nested widget groups,
footer regions, status bars, and supported collections. Add can append a widget
to a proven block list, fill an explicit empty list, or
create an omitted list when the surrounding mapping has a verified insertion
point. The footer and status bar use the micro-widget catalog. Footer additions
use the first available position on that side. Required widget settings still
have to pass Glance's normal validation. The generated form can select nested
widget types from the same registry catalog (for example, a new status bar
with its required micro-widget list). Supported named mappings, including
Custom API charts and Docker display labels, can be supplied in the same
creation form. Add-after uses the same typed form and
placement rules as append. Removing a nested definition requires the complete
literal subtree and physical source extent to be proved; protected, commented,
flow-style or ambiguous definitions can remain read-only.

For optional creation settings, **Set** distinguishes an explicitly configured
value from omission, including false, zero and empty values. Changing the
control selects Set; clearing Set restores its initial display and omits the
setting. Required creation fields are submitted even when optional settings
are omitted.

Ordinary navigation-link settings with an explicit browser-link policy can
use the URL control. It accepts absolute HTTP(S) links without credentials,
query strings, fragments or substitutions. Server request destinations remain
restricted. The icon control retains the configured shorthand, extension and
`auto-invert` modifier. Known icon libraries, approved `/assets/` image paths
and eligible HTTPS images are supported; HTTP proxy sources, expressions and
unproven values remain restricted. Omitted link and icon overrides do not
reveal potentially derived effective values. Existing inspector redactions
remain in place.

Select a widget in Layout to see its available removal and same-container ordering
actions. Reordering moves a verified nested block together with the source
it owns. Sibling entries can also be reordered through a common writable
include parent when each moved reference represents exactly one complete item.
The included files remain unchanged. Removal can also detach a complete,
verified include occurrence from its writable parent (including a shared
included file), without modifying or deleting that file. This applies to
widgets, eligible collection items, empty columns and page membership;
existing last-child and protected-setting restrictions still apply. A
uniquely owned multi-item include can still be edited at its proven inline
entry. Partial includes, ambiguous source ranges,
and substituted or shared source definitions remain restricted. Creation controls support compatible head, bottom, column, group, stack and split-column lists. New items are created in their chosen container; existing items can only
be reordered inside that container. Cross-page movement and duplication are
not writable operations. Protected settings retain their existing redaction
and ownership policy during same-container reordering.
An empty column can be
removed when the remaining layout is valid. Stage one structural action per
Apply.

Use the selected dashboard or page in **Layout** to create, rename,
reorder or remove pages where the source permits. A page rename preserves its route and dashboard references.
**Change page route** updates the page slug and its dashboard references in one
transaction. Use lowercase letters, digits and single hyphens. Existing URLs may
stop working after Apply. To migrate a page referenced by explicit access or
guest rules, an operator must enable
`server.config-inspector.editor.access-rule-migration` and grant the writer
through `auth.config-editor-route-writers`. This grant uses the same
`local-users`, `oidc-users`, and `oidc-subjects` forms as editor writer grants.
The writer must also retain ordinary editor access. The review lists the
affected source files and asks for confirmation. Apply updates verified literal
page references in those rules alongside the page definition and dashboard
membership.
Select a dashboard in Structure to manage its membership in Layout.
Use **Add page** to create a definition. On named dashboards other than
Default, **Reference existing page** adds an existing definition. Default
can create pages but cannot attach an existing definition through the editor;
restoring an existing page to Default requires an operator-managed source edit.
Each page's ellipsis offers the verified membership
ordering and removal actions, including pages other than the currently open page.
Block membership lists may contain standalone comments, including disabled page
references. Moving a membership leaves these comments in their original gaps;
inline comments move with their page. Removing a membership leaves standalone
comments and page definitions intact.
Literal single-line membership lists support the same actions without converting
them to block lists.
**Reference existing page** adds membership. **Remove from dashboard** keeps
the definition. **Delete page definition** removes the definition and all
affected references, so all affected source files must be writable within the
batch limits.
An inline page can be created beside existing includes if the `pages:` key and
dashboard membership are in the same file. A verified included page definition
can instead be extended together with its dashboard membership in another file. Existing include directives and
their files are preserved. Duplicating a page requires a complete safe copy
of its layout and widgets.

Named dashboards can be added, renamed, removed, and reordered where the
source is verified. **Add dashboard** requires an explicit initial page choice.
Choose **Use existing page** to share an eligible page across dashboards.
Changes to the page apply everywhere it is used. Choose **Create new page**
to provide an independent page name and initial column layout. The editor
creates the dashboard and its new page together in one Apply. New dashboards
require compatible access rules. Renaming or removing a dashboard that appears in a guest or named access rule would also
require a policy edit. The dashboard menu shows **Remove dashboard** for every
named dashboard other than Default; the action is disabled with an explanation
when access rules or source verification prevent removal. **Default** cannot
be renamed or removed. For an omitted dashboard mapping, **Add dashboard**
can materialize Default with all existing page routes in their original order
and create a named dashboard with the initial page you choose. It requires literal page
identities (at most 256 pages) and a verified top-level insertion point in the
root configuration.
Removal preserves all page definitions and can detach a complete dashboard
include or its member-list includes. Verified dashboard membership blocks can
contain standalone comments, blank lines or multiline flow lists; removal
preserves standalone comments and blank lines in the physical owner. Literal
single-line dashboard mappings also support removal without reserializing
remaining entries. The editor
never removes or rewrites a guest or named access rule to enable removal.
Explicit empty or ambiguous mappings remain restricted.

Entries with ambiguous comment ownership remain unavailable. Glance validates
the entire candidate with the same rules as `config:validate`.

#### Include management

Select **Files & includes** under **Global**, then use Layout to see the root
file and its direct includes in configuration order. Filenames are noninteractive; protected paths
stay hidden. The file inventory and include relationships remain available to
source verification internally.

For a verified direct include supplying a single page under the root
`pages:` list, its contextual menu can move it up or down among adjacent page
includes or **Remove from configuration**. The root controls add an existing
page file or create a page file. Source order is separate from the tab order
of explicit dashboards. Removal keeps the file on disk, and Review lists any
dashboard memberships that will be removed with it. Memberships governed by
access rules or unverifiable source stay protected. Changing the target is no
longer offered in the editor; removing and adding a file may require restoring
its dashboard memberships explicitly.

New pages can be created under an existing writable `pages/` directory.
Enter `pages/example.yml` as the filename. The editor can also add membership
to an eligible dashboard in the same Apply. It will never overwrite a file.
Adding an unreferenced existing page file accepts a single literal page
without further includes or variable expressions. To open a page in the
visual editor, give it membership in a dashboard.

Select a page definition, widget or literal template and stage **Extract to
new include** with a sibling filename ending in `.yml` or `.yaml`. One Apply
creates the fragment with mode `0600` and installs its `$include:` directive.
The name may contain ASCII letters, digits, underscores and hyphens before the
extension, beginning with a letter or digit. The parent directory must already
exist within the qualified configuration tree and outside served assets. Include extraction preserves the
selected definition and changes only the verified parent range.

**Attach existing include** uses a qualified sibling fragment that expands to
the same definition. Page and widget add controls create definitions inline
by default. When the insertion and any dashboard membership change belong to
one verified source file, the form can instead create the definition directly
in a new sibling include. **Inline and keep include file** removes one verified
directive by restoring its definition inline. The referenced file and its other
uses remain in place. Review identifies affected sources and shows dashboard
sharing when confirmation is required.

The editor needs a complete literal block with a proven source boundary.
A leaf fragment that contains an entire eligible definition can be inlined.
Nested directives inside the moved block, flow definitions, variable
expressions, unsafe paths and linked files require an operator-managed edit.
The editor cannot change the configuration outside the approved source tree.

#### Browser navigation

The editor supports the documented browser targets for Bookmarks and Search.
Search engines and bangs, Hacker News discussion links, and video
links can use their documented placeholders in the path or as a complete
query parameter value on a fixed HTTP(S) origin. Literal query values,
credentials, and placeholders in the hostname remain outside the editor
control. These settings affect browser navigation. Server-side suggestion
and provider connectivity settings have their own configuration.

#### Approved provider profiles

An approved provider profile is a reusable recipe for adding a widget that
reads from a service or an approved file. Use profiles when dashboard editors
need to place the same integration on several pages, or when an administrator
wants editors to use a service without granting access to its credentials,
request settings, or server paths. Profiles are optional. An operator can
continue to configure widgets directly in YAML.

##### Use a profile in the visual editor

1. Open **Edit config** and select the destination in **Layout**, such as a
   page column or the appropriate micro-widget area. Choose a compatible recipe
   in **Add widget from provider profile**.
2. To reconfigure an existing widget, select it and choose a recipe of the
   same type in **Replace widget from provider profile**. Replacement uses
   the entire approved definition, including its initial presentation settings.
3. To delete a widget where source and layout rules permit, select it and
   choose **Remove profiled widget**. Review each operation in
   **Review & apply** and confirm with **Apply changes**.

After adding a widget, use **Settings** for the presentation controls that
Glance makes available for that item, such as its title where editable. The
administrator still controls the approved destinations, credentials, request
settings, and file paths. To change how the widget reaches a service, have an
administrator approve another recipe and replace the widget with it.

##### Share a read-only operations status widget

Suppose your operations status service returns
`{"status":{"summary":"All services healthy"}}`. Define a Custom API recipe
to request that endpoint with a read-only credential and show only its public
summary. Merge this example into an already enabled editor configuration for
an existing local account named `dashboard-editor`.

```yaml
server:
  config-inspector:
    editor:
      restricted-templates: true
      provider-profiles:
        operations-status:
          type: custom-api
          settings:
            title: Operations status
            url: https://monitor.example.org/api/status
            method: GET
            headers:
              Authorization: "${GLANCE_STATUS_AUTHORIZATION}"
            editor-template-json-fields: [status.summary]
            template: '<p>{{ .EditorValue "status.summary" }}</p>'
auth:
  config-editor-profile-writers:
    local-users: [dashboard-editor]
```

Set `GLANCE_STATUS_AUTHORIZATION` in the Glance process environment to the
complete header value, including the `Bearer` prefix if your service uses it.
The editor chooses `operations-status` in Layout. The widget renders the status
summary, and its YAML keeps the credential reference.

##### Administrator setup and request boundaries

Define recipes under `server.config-inspector.editor.provider-profiles` and
grant each authorized user through `auth.config-editor-profile-writers`. Users
also need ordinary editor access and access to every dashboard and page.

Add `micro: true` to target a footer or status-bar micro-widget. Each
`settings` mapping uses the chosen widget's canonical YAML fields.
Custom API profiles can carry request parameters, bodies, options and named
subrequests. Template content still follows the existing restricted-template
policy. Use complete operator-configured references for credentials and header
values. Display fields, browser links and other settings require literal values.
The editor sends the profile identifier to the browser and copies
the approved source settings into the widget without writing resolved secrets.
New copies carry `editor-provider-policy: isolated-v1`. This policy is
compiled from the copied definition. Ordinary presentation defaults can
apply. Operator request defaults for headers, basic authentication, timeouts,
TLS overrides, limits and refresh schedules are excluded, including
for child requests.

Copied providers use their configured HTTP(S) origins and the selected
provider's built-in service endpoints. The scheme, host and effective port
must match. Fixed provider paths still come from the provider implementation.
The HTTP transport stops redirects, ignores deployment proxy variables and
rejects alternate HTTP authorities for these copies. Custom API and Extension
also persist `follow-redirects: false`, including Custom API named requests.
A Docker recipe must name the socket or endpoint.
Image requests through Glance's resource proxy continue under its separately
configured origin allowlist.

##### Existing copies, removal and downgrade

Profiles are creation recipes. Each widget has its own YAML definition and
does not follow later changes to the catalog. Modifying a recipe, disabling it
with `disabled: true`, or removing it changes the choices available in the
editor. Revoking a profile grant removes that user's profile actions. Existing
widgets continue to use their copied settings and credential references.
To withdraw runtime access, remove or edit those widget definitions or revoke
the credential at its source. Disabled recipes still participate in ordinary
configuration parsing and variable expansion.

Existing YAML without the marker keeps its prior request behavior. This
includes earlier copies. Replacing an older definition from an approved
profile applies the new policy. Before downgrading to a build that predates
the policy, remove or disable affected widgets. Older builds can ignore the
marker.

A granted profile writer can remove a source-proven marked widget after its
recipe changes or disappears. For an earlier unmarked copy, a current matching
recipe also permits removal. Operators can set
`server.config-inspector.editor.allow-legacy-provider-removal: true` to permit
granted profile writers to remove source-proven supported provider definitions
without a matching recipe. This includes equivalent hand-written YAML because
older copies have no provenance marker. Source ownership, last-child rules
and transaction confirmation still apply.

#### Approved stylesheets

A writer with the separate profile grant can choose an operator-approved
stylesheet for the global theme, an existing theme preset, or a page theme.
Each profile uses a literal short label and a literal local `/assets/`
stylesheet route. Keep the trusted stylesheets under the configured
`server.assets-path`.

```yaml
server:
  assets-path: /app/assets
  config-inspector:
    editor:
      asset-profiles:
        compact:
          stylesheet: /assets/themes/compact.css
auth:
  config-editor-profile-writers:
    local-users: [reviewer]
```

The profile editor shows the approved asset labels. A selection is
available when the file is contained in the active assets directory and is a
regular file. Apply checks containment and file type again. Keep the profile
definitions and served stylesheets under operator control. Apply writes the
selected asset route as that theme scope's `custom-css-file`.

#### Approved local content files

An operator can authorize individual Markdown and ICS files under a
dedicated filesystem root. Use literal profile labels, kinds and relative
paths. A compatible provider profile can select an approved file for
Markdown, Calendar or ICS Events.

```yaml
server:
  config-inspector:
    editor:
      file-profile-root: /app/content
      file-profiles:
        notice:
          kind: markdown
          path: announcements/notice.md
        team-calendar:
          kind: ics
          path: team/calendar.ics
      provider-profiles:
        team-notice:
          type: markdown
          settings:
            file-profile: notice
        team-events:
          type: calendar
          settings:
            sources:
              - file-profile: team-calendar
```

The editor writes the file label into the widget. On Linux, each refresh
opens the file within the operator root and requires a regular file up to
4 MiB. Symlinks, hard links and mounts below the root are unavailable to
these profiles. Keep the approved directory and files under operator
control. Use the existing profile writer grant for application through
the editor. Leave any `source`, `file` or `url` alternative unset on the
same widget or event source. A Markdown provider profile with inline
`source` accepts literal Markdown up to 32 KiB.

#### Restricted template authoring

An operator can opt in with
`server.config-inspector.editor.restricted-templates: true`. This enables
replacement of verified inline or included HTML widget source and ordinary
Custom API templates, including expanded templates. It also enables static
template input when creating these widgets. Existing template text remains
private in the workspace. A missing template or an eligible inline literal
block can be authored directly to a new sibling include. New content can use
balanced text markup such as
paragraphs, lists, emphasis and code. Tags with attributes, scripts, embedded
resources, URL references and variable expressions are excluded.

Ordinary Custom API templates may optionally place
`{{ .EditorValue "public.name" }}` in the text. The operator must declare each
exact path from the primary response on that widget, for example
`editor-template-json-fields: [public.name]`. Grant only fields suitable for
every dashboard viewer. Projections return escaped scalar JSON values. Objects,
arrays, ungranted paths, request options, headers, subrequests, server request
helpers and arbitrary template expressions are unavailable. The browser uses
the same restricted validation for replacements, and Glance enforces declared
paths at render time. Existing operator-authored templates retain their
normal capabilities. Status bar Custom API widgets use their fixed JSON format.

Ordered collection members inside widgets are individually selectable in
Layout, including bookmark groups and links, feeds, monitored sites, search
shortcuts, and Custom API subrequests. Select a member to view only its
properties in Settings. Use Layout to add an entry, remove it, or move it
up or down within the existing collection. The editor derives them from the collection's configuration
type and the verified item range. Structured lists offer generated creation
forms on eligible destinations. The forms use the same reflected scalar fields,
choices and required-field metadata as editing, including typed nested mappings
and lists of structured items or ordinary literal scalars. Scalar lists can be
appended to when absent, explicitly empty, or populated, including within nested
widget settings; supported inline lists retain their delimiters and spacing when adding, removing or reordering items.
Removing a list item and resetting an entire list override are distinct operations.
Opt in to optional parents and individual settings;
explicit false, zero and empty overrides are different from omission. Creation
is bounded to four nested levels, 16 items per collection and 256 value nodes.
A declared required input that cannot be represented is shown as unavailable.
Glance applies its normal defaults and validation to omitted fields. Required
clock timezones accept validated IANA names, not arbitrary paths or expressions.
Reordering can preserve literal protected fields without revealing their values.
Additional controls appear only for operations the source and schema allow.

The Global view includes Decorations and a Footer section with a widget list and Add action for each side alongside the capacity setting. Ordinary
presentation fields, literal light-color lists and annual schedule entries use
the same source-proven controls as widget collections. Canonical validation
still requires valid colors, dates, non-overlapping schedules and complete
custom designs. Dependent settings may need to be staged together; an invalid
intermediate candidate cannot be applied. Footer icon values are restricted to
supported library references and safe local assets. Theme background images and branding logo, favicon and app icon settings
use existing safe `/assets/` image paths. Remote branding URLs and asset
uploads remain operator-managed. The footer capacity cannot be reduced below existing placements.

Cache schedules use the existing canonical five-field cron parser and wall-clock
descriptors. Changing between `cache` and `cache-cron` at the same precedence
level requires resetting one and setting the other in the same transaction.
The editor does not execute cron commands, accept timezone prefixes, or accept
`@every` as a cron schedule.

Settings in existing configured theme presets appear in the Theme presets view.
Built-in presets are not materialized by discovery. Ordinary missing parent
mappings can be inserted with a setting when the raw and expanded sources both
prove absence and a physical insertion point is verified. Resetting a final
setting can remove a comment-free, single-child parent chain if doing so leaves
the remaining mapping valid; it does not delete a named preset. Existing flow
mappings, ambiguous comments, aliases and unproven boundaries remain restricted.
The Theme presets view also offers typed creation and removal of eligible named
presets. Names must be lowercase ASCII letters, digits and hyphens, begin with
a letter, and contain at most 64 characters. Built-in names and `default` are
reserved. Removal requires a complete comment-free ordinary definition; the
last removed entry may also remove empty parent mappings.

Under Widget defaults, the tree lists configured definitions and always shows
Global defaults. Choose **Add widget defaults** to find an eligible widget type
and set its first defaults. The picker excludes configured types. You can reset
individual verified properties or remove an eligible definition. Explicit
widget settings keep precedence.

Choose **Page theme** under a page to configure supported theme
settings. Unset values inherit the active theme. Use **Use inherited** to reset
a property or **Remove page theme override** to remove a verified definition.
Both actions go through staged review and source checks.

The Server pane shows the reverse proxy setting when it is safe to read.
Server and authentication changes are operator-managed. Protected authentication
and security values are hidden.

The same named-settings mechanism supports typed
Custom API table, chart and column definitions on ordinary widgets, with
canonical presentation choices and bounded literal names. Resetting a scalar
must not implicitly delete a named definition; remove that definition explicitly
when its source can be proved. Compact micro-widget presentation maps, arbitrary
request data and existing flow mappings remain restricted. Use the separate
restricted template controls for eligible template replacements.

Provision the recovery directory outside the configuration tree and served
assets. It must belong to the Glance process UID with mode `0700`. It holds a
stable `transaction.lock`, at most one pending record, and one previously
committed preimage. Recovery records have mode `0600` and can contain secrets.
Keep the directory private. The browser API never serves recovery contents.

The editor also writes a small per-root transaction witness beside `glance.yml`
on the configuration filesystem. Keep this directory writable by the Glance UID
when using the editor, and persist it across container replacement. In Docker,
use separate persistent configuration and private recovery mounts. Keep the
configuration mount path and root filename stable while a transaction is pending.
The witness is created only for a write. It has mode `0600` and records a scope
identity and a fingerprint of the corresponding journal. It contains no YAML,
credentials or private recovery paths. Names starting with `.glance-edit-witness-`
are reserved and excluded from configuration includes and served assets. A clean
installation needs no witness provisioning. Existing deployments without the
editor retain ordinary startup when there is no unresolved evidence.

Glance checks unresolved records against the current source at startup, even
if editing has since been disabled. A witness without its corresponding journal
prevents runtime activation. Single-file version-1 records are checked against
the live source and its identity before activation.
For multiple existing files, a version-2 record holds the complete bounded
preimages, replacement digests and physical identities, and the before/after
configuration digests. Glance stages and syncs every replacement before
publishing and syncing the private journal. It then writes and syncs the witness
and its directory before the first live rename or exchange. An interruption
before that point cannot change live files, but can leave stages or incomplete
evidence. Each individual batch replacement exchanges two verified
names in the same directory and retains the original inode until the complete
batch is durable. Once a complete image has been verified and synchronized,
Glance removes the witness, syncs the configuration directory, then retires
the journal and syncs the recovery directory. An interruption during this final
cleanup can leave only the journal, which remains sufficient to verify the
complete image. The in-process coordinator prevents the watcher from publishing
an intermediate editor transaction. Other filesystem readers can still see
intermediate names during a multi-file edit.

A version-3 journal records the absent preimage of a new fragment. Glance
installs the fragment with an atomic no-replace rename before changing its
reference. If publication fails partway, a verified rollback parks the new
inode under its private staging name and cleans up that stage. A competing
file at the new destination is preserved. Version 4 uses the same exchange
and whole-graph verification for changes to existing include references.

A verified interruption can roll back the exchanges in reverse order, retaining
original file identities and metadata. At startup, readable version 2, 3 and 4 journals can be reconciled before an
application generation starts. A mixed
image must reproduce both complete, canonically valid source graphs before
rollback is allowed. A complete preimage or postimage can retire the pending
record without rewriting YAML. If any live or retained image differs from the
journal, recovery preserves the evidence. While running, unresolved recovery
blocks editor writes and automatic activation. Restore the original recovery
mount, journal, configuration mount and stage files, and keep the original
settings long enough to resolve the transaction. On Linux, if storage or pending
evidence cannot be verified, startup serves the configuration recovery page.
Reconcile with the original journal or restore a separately verified complete
configuration and its matching recovery state while Glance and writers are
stopped. Do not delete the witness, pending record or stage files as a way to
force startup. The browser never returns journal bytes.

For an upgrade, verify that the previous deployment has no pending or uncertain
transactions before replacing either mount. The first edit on the new version
creates the witness. Keep both mounts in backups and take a quiescent snapshot
with Glance and external writers stopped, or while the coordination lock is held
and you have confirmed there is no pending transaction. Restore a consistent
pair. A pending transaction relies on the exact verified files and metadata,
including filesystem identities. A file copy that changes those identities
can require operator reconciliation. Glance cannot detect a missing transaction
when both independent evidence locations are lost, or when an older deployment
lost a journal before witnesses were introduced. Keep verified configuration
backups for those cases.

Schedule manual changes outside browser Apply operations or have external
tools take an exclusive advisory `flock` on the same `transaction.lock` before
editing any participating source. Keep the lock file in place and hold the lock
until the complete update is ready. Glance leaves the last accepted generation
active while the lock is held and retries with capped backoff. Releasing the lock
is enough, even without another file event. The watcher reads, validates and
publishes under the lock. A rejected final configuration keeps the previous
accepted generation. This protects cooperating processes. Glance cannot infer
the intended state of an external edit if the external writer exits after
leaving a valid but incomplete update, or changes files without the lock.

The JSON API lives under `/api/config-inspector/editor` and honors the configured
base URL. A GET returns a short-lived edit revision, a CSRF token, and opaque
handles for the eligible values. The workspace uses `?scope=global`,
`?scope=page:<dashboard-index>:<page-index>` or
`?scope=dashboard:<dashboard-index>` using the accepted snapshot's indexes.
Subsequent scoped requests pass the current edit revision in
`X-Glance-Config-Base` and a comma-separated list of staged handles (at most 16)
in `X-Glance-Config-Retain`. Retained handles must already belong to that exact
session and accepted revision. The response contains the requested `scope`;
only its current fields and retained draft handles remain eligible for Apply.
Capabilities identify affected physical source occurrences with `sources` and,
for column movement choices, `optionSources`.
An unscoped GET still returns the bounded aggregate view for diagnostics, not
an inventory of all writable fields in a large configuration. Apply uses POST on `/transactions` with
`Content-Type: application/json`, the `X-Glance-Config-CSRF` header, and a body
containing `requestId`, `baseRevision`, and `operations` with a `handle` and
`value` for each operation. Use the JSON type indicated by the capability,
including a string from `options` when present. A removable override accepts
`reset: true` in place of `value`. Dynamic forms submit a creation type
followed by alternating field names and typed values in an array. Nested
mappings contain another array of field/value pairs; collections contain arrays
of item pair arrays. Each field and nested shape must be allowed by the server
for that specific destination and type.
Shared edits require `confirmShared: true` at
the request level. Request IDs should be random and use 16–64
ASCII letters, digits, hyphens or underscores. A current writer can check their
transaction with GET on `/transactions/{id}`, using the client request ID or the
returned transaction ID. An identical retry from the same session returns the
recorded result while it remains available. Transaction receipts are retained
for ten minutes, with at most 64 per writer and 512 across the process. At
capacity, a new Apply is refused before persistence; existing unexpired receipts
remain available for status checks and identical retries. The editor explains
the limit and requests a fresh review after earlier receipts expire. A stale
draft requires a fresh capability and review.

## Analytics

Glance can optionally load a web analytics provider on dashboard pages. Analytics is disabled when the top-level `analytics` property is omitted.

GoatCounter is currently supported:

```yaml
analytics:
  provider: goatcounter
  endpoint: https://analytics.example.com
```

The `endpoint` is the origin of the GoatCounter site and may use HTTP or HTTPS, including an explicit port. Do not include `/count`, `/count.js`, another path, credentials, a query string, or a fragment; Glance derives the GoatCounter collection and script URLs from the configured origin.

Analytics is loaded only on normal dashboard page documents. Dashboard navigation uses normal document loads, so GoatCounter's standard page-load tracking is sufficient; widget refreshes, live widget updates, page-content requests, and SSE activity do not create analytics pageviews.

Analytics is strictly noncritical to Glance operation. Invalid analytics configuration is reported as a recoverable configuration error and analytics is disabled for that application generation; `config:validate` still reports the configuration as invalid. The provider script is loaded asynchronously in the browser, so an unavailable analytics service, blocked request, browser extension, or deployment policy does not prevent the dashboard from rendering or operating. Glance does not proxy analytics requests, send them through its widget lifecycle, or require an analytics API key.

If your deployment applies a Content Security Policy, allow the configured analytics origin in the directives required for its script and collection requests, typically `script-src` and `connect-src`. Glance does not weaken or generate deployment-specific CSP rules for analytics, and enabling analytics does not require `unsafe-inline`.

Privacy, retention, session tracking, referrer collection, user-agent collection, location-derived reporting, and other analytics behavior remain controlled by the analytics provider and its configuration.

## Document
If you want to insert custom HTML into the `<head>` of the document for all pages, you can do so by using the `document` property. Example:

```yaml
document:
  head: |
    <script src="/assets/custom.js"></script>
```

## Branding
You can adjust the various parts of the branding through a top level `branding` property. Example:

```yaml
branding:
  custom-footer: |
    <p>Powered by <a href="https://github.com/samcro1967/glance">Glance</a></p>
  logo-url: /assets/logo.png
  favicon-url: /assets/logo.png
  app-name: "My Dashboard"
  app-icon-url: "/assets/app-icon.png"
  app-background-color: "#151519"
```

### Properties

| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| hide-footer | bool | no | false |
| show-announcements | bool | no | true |
| show-whats-new | bool | no | true |
| show-github-star | bool | no | true |
| custom-footer | string | no |  |
| logo-text | string | no | G |
| logo-url | string | no | |
| favicon-url | string | no | |
| app-name | string | no | Glance |
| app-icon-url | string | no | Glance's default icon |
| app-background-color | string | no | Glance's default background color |

#### `hide-footer`
Hides the footer when set to `true`.

#### `show-announcements`

Shows **Announcements** below **Docs** in the dashboard menu. A dot marks
unread entries on the menu trigger and the menu action. Open the dialog to
see up to 20 applicable announcements with their titles, local publication
times and Wiki links. **Mark as read** acknowledges one item. **Mark all as
read** acknowledges the items displayed when you click it. Closing the
dialog or following a link leaves read status unchanged.

```yaml
branding:
  show-announcements: false
```

An omitted setting enables the feature. Disabling it stops retrieval and
removes the announcement controls. The setting can be changed in the
configuration editor. It is independent of **What's new**, which shows the
installed release notes, and **Star on GitHub**.

The server requests the public GitHub Wiki index around every six hours
and revalidates its cache conditionally when GitHub provides an ETag.
During an outage it can display the last valid index for up to 48 hours
after successful validation. GitHub can see ordinary network connection
metadata such as the public source IP. The index request sends no
installation identifier, application version, user identity or read
receipt. Glance only retrieves index metadata. Following a Wiki link is a
separate browser navigation.

Authenticated users with server personal state enabled use server-only
acknowledgments. Others use browser-local IndexedDB scoped to the
application and signed-in identity, or to the anonymous dashboard.
Guests do not see project announcements. Each scope retains up to 512
read identifiers. When full, new writes fail with a visible message and
existing read status is preserved. This also preserves acknowledgment of
withdrawn entries if they return with the same identifier.

See the [Wiki publication workflow](fork.md#publishing-project-announcements)
for the index format and audience rules.

#### `show-whats-new`
Shows installed formal release notes automatically until acknowledged using **Got it**, and provides a permanent What's new menu action. Closing without acknowledgment leaves the release eligible on a subsequent visit. Acknowledgments retain the highest acknowledged release, including across rollbacks. Authenticated users with server personal state enabled use server-only storage; other users use browser-local storage scoped to the application and identity. Development builds and unavailable notes are never announced automatically. This option is independent of footer visibility. Generated full-SHA changelogs omit commit hashes and internal shipping merge entries; other Markdown is preserved subject to safe rendering. The full original release remains linked on GitHub.

#### `show-github-star`
Shows a Star on GitHub menu action and a small invitation in the release dialog when enabled. No star counts, tracking, or additional GitHub API requests are used.

#### `custom-footer`
Specify custom HTML to use for the footer.

#### `logo-text`
Specify custom text to use instead of the "G" found in the navigation.

#### `logo-url`
Specify a URL to a custom image to use instead of the "G" found in the navigation. If both `logo-text` and `logo-url` are set, only `logo-url` will be used.

#### `favicon-url`
Specify a URL to a custom image to use for the favicon.

#### `app-name`
Specify the name of the web app used by the browser and in the installed app. The installed app opens the dashboard at the configured `server.base-url`.

#### `app-icon-url`
Specify the installed app icon (512 × 512 PNG). Use `favicon-url` for the browser tab icon.

#### `app-background-color`
Specify background color for PWA. Must be a valid CSS color.

## Theme

Glance includes a native theme system for customizing colors, typography, page backgrounds, headers, navigation, widgets, cards, groups and tabs, controls, footers, surfaces, and other visual presentation through YAML configuration.

A top-level `theme` defines the default appearance. Individual pages can provide partial theme overrides, and the theme picker can switch between the built-in Glance Dark and Glance Light themes and explicitly named user themes. Custom CSS remains available for advanced styling beyond the native theme options.

See the **[Themes documentation](themes.md)** for the complete theme reference, supported values, inheritance and page overrides, theme picker behavior, custom CSS, examples, and ready-to-use themes.

## Footer micro-widgets

Footer micro-widgets provide compact page-level information and shortcuts on the left and right sides of the standard Glance footer. They do not occupy page columns or count as normal page widgets.

![Footer micro-widgets showing information and shortcuts on both sides of the Glance footer](images/instructions/footer-micro-widgets.png)

`max-per-side` defaults to `5` and may be set from `1` through `10`. Each micro-widget requires a `position` between `1` and `max-per-side`. Positions must be unique within each side; the same position may be used once on the left and once on the right.

Supported types are `astronomy`, `astrology`, `bookmark`, `clock`, `custom-api`, `dns-stats`, `docker`, `environment`, `link`, `markets`, `monitor`, `now-playing`, `releases`, `repository`, `rss`, `server-stats`, and `weather`. The same shared micro-widget registry is used by the Status Bar, so every registered micro-widget is eligible in both containers.

### Configuration

```yaml
footer-micro-widgets:
  max-per-side: 5
  left:
    - type: bookmark
      position: 1
      title: GitHub
      url: https://github.com/samcro1967/glance
      icon: si:github
    - type: weather
      position: 2
      location: St. Louis, Missouri
      units: imperial
    - type: link
      position: 3
      title: Glance Docs
      url: https://github.com/samcro1967/glance/tree/main/docs
  right:
    - type: clock
      position: 1
      hour-format: 12h
      label: Local
    - type: markets
      position: 2
      markets:
        - symbol: SPY
    - type: monitor
      position: 3
      sites:
        - title: Example
          url: https://example.com
```

Items are displayed in position order. Footer micro-widgets are hidden at viewport widths of 1190px and below and are suppressed whenever the normal footer is hidden with `branding.hide-footer`.

### Bookmark

Displays a titled link with an optional Glance icon.

```yaml
- type: bookmark
  position: 1
  title: GitHub
  url: https://github.com/samcro1967/glance
  icon: si:github
  same-tab: false
```

`title` and `url` are required. `icon` is optional. `same-tab` defaults to `false`.

### Link

Displays a simple titled link without an icon.

```yaml
- type: link
  position: 3
  title: Glance Docs
  url: https://github.com/samcro1967/glance/tree/main/docs
  same-tab: true
```

`title` and `url` are required. `same-tab` defaults to `false`.

### Clock

Displays a compact date and time. When `timezone` is omitted, the browser local timezone is used.

```yaml
- type: clock
  position: 1
  hour-format: 12h
  timezone: America/Chicago
  label: Local
```

`hour-format` defaults to `24h` and accepts `12h` or `24h`. `timezone` is optional and accepts an IANA timezone such as `America/Chicago`. `label` is optional.

### Weather

Displays compact current weather using the shared Open-Meteo weather resources.

```yaml
- type: weather
  position: 2
  location: St. Louis, Missouri
  units: imperial
  show-area-name: false
  hide-location: false
  url: https://example.com/weather
  same-tab: false
```

`location` is required. `units` defaults to `metric` and accepts `metric` or `imperial`. `show-area-name` optionally includes the returned area name, while `hide-location` suppresses the location line. `url` is optional; when configured, the entire compact weather item is clickable. `same-tab` defaults to `false` and controls whether that link opens in the current tab.

Weather refreshes on the hourly boundary and equivalent Open-Meteo requests share the existing resource cache.

### Markets

Displays compact market symbols and percentage changes using the shared Yahoo Markets resources.

```yaml
- type: markets
  position: 2
  markets:
    - symbol: SPY
    - symbol: QQQ
  sort-by: absolute-change
  same-tab: false
```

At least one market symbol is required. `stocks` is accepted as a compatibility alias when `markets` is not configured. The optional `sort-by` setting supports `change` and `absolute-change`; when omitted, market results retain their returned order. Each compact market item is clickable and defaults to its Yahoo Finance quote page. Link precedence is an individual market `symbol-link`, then the widget-level `symbol-link-template`, then the built-in Yahoo Finance URL. `symbol-link-template` may contain `{SYMBOL}`. `chart-link-template` is also supported and may contain `{SYMBOL}`. `same-tab` defaults to `false` and controls whether symbol links open in the current tab.

Market data uses a one-hour cache and equivalent Yahoo Markets requests share the existing resource cache.

### Docker

Displays either one Docker container or a compact Docker summary using the same Docker API and container-state behavior as the Docker Containers widget.

Individual container:

```yaml
- type: docker
  position: 4
  container: Glance
  sock-path: /var/run/docker.sock
```

Summary:

```yaml
- type: docker
  position: 5
  summary: true
  sock-path: /var/run/docker.sock
```

Exactly one mode is required: configure `container` for an individual container or set `summary: true`. `sock-path` defaults to `/var/run/docker.sock` and also accepts a remote Docker API source. In individual mode, `container` matches the final displayed Docker container name after the existing Docker naming rules, including `glance.name` and `format-container-names`. Existing Docker `glance.url` and `glance.same-tab` labels control navigation. Optional `name`, `url`, and `same-tab` settings can override the displayed name and navigation for the micro-widget.

Summary mode displays containers in the normal running state over the total number returned after Docker filtering is applied. Docker micro-widget data uses a one-minute cache.

### Monitor

Displays compact site status using the same site configuration and status behavior as the [Monitor widget](widgets/monitor.md), including `error-url` for failed sites, accepted alternate status codes, and automatic restoration of the normal link after recovery.

```yaml
- type: monitor
  position: 3
  show-failing-only: false
  sites:
    - title: Example
      url: https://example.com
```

At least one site is required. Site entries use the Monitor widget site configuration. When `show-failing-only` is enabled and every configured site is healthy, the micro-widget displays an all-online state.

Monitor data uses a five-minute cache. Equivalent Monitor requests share cached results rather than issuing duplicate requests.

### RSS

RSS article ordering supports `sort: chronological` (default), `sort: rarity`, and `sort: tier`, with optional `rarity-base`, `rarity-exponent`, and per-feed `tier`. `preserve-order: true` overrides sorting. See [RSS widget configuration](widgets/rss.md).

Uses the normal RSS `feeds`, `limit`, ordering, HTTP, cache, and recovery configuration while presenting returned entries compactly.

Use the full RSS widget for article thumbnails, descriptions, categories or
collapsible lists. The compact renderer uses article titles and links and can
show source or publication information in the Status Bar.

### Environment

Uses the native Environment widget data. By default the compact item shows US AQI/category and UV/category. Optional `display` values are `air-quality`, `uv`, and `pollen`. Location and pollen-provider settings remain the normal Environment configuration.

### Astronomy

Uses the native Astronomy snapshot. The default compact item shows moon phase, illumination, and sunset. Optional `display` values are `moon-phase`, `illumination`, `sunrise`, `sunset`, `moonrise`, `moonset`, `next-phase`, and `next-event`. Use `display` to select compact items. The full widget's `sections` setting controls its visible sections and whether the snapshot includes bright stars.

### Astrology

Uses the native Astrology snapshot. The default compact item shows Sun and Moon zodiac positions. Optional `display` values are `sun`, `moon`, `aspect`, and `next-event`. Use `display` for the compact item and `sections` for the full widget layout.

### Server Stats

Emits one compact item per configured server. The default shows server name, CPU, RAM, and the first returned mountpoint usage. Optional `display` values are `cpu`, `memory`, `disk`, `temperature`, `uptime`, and `swap`. Server acquisition and mountpoint configuration remain unchanged.

### DNS Stats

Uses the native DNS Stats result. The default shows query count, blocked percentage, and response latency. Optional `display` values are `queries`, `blocked`, `latency`, and `domains`.

### Repository

Represents the single repository configured by the native Repository widget. The default shows repository name, stars, open pull requests, and open issues. Optional `display` values are `stars`, `forks`, `pull-requests`, and `issues`.

### Releases

Uses the native Releases result and emits one compact item per release already selected by canonical sorting and `limit`. Each item shows release name and version and links to its release notes when available. No separate micro limit or repository selection is introduced.

### Now Playing

Uses the native Now Playing sessions and emits one compact item per returned session. Each item shows playing/paused state, title, and subtitle when available, falling back to the session user. Existing service, limit, and `show-paused` settings continue to control the canonical result.

### Custom API

Uses the [compact Custom API configuration](widgets/custom-api.md#status-bar-usage) and [response envelope](widgets/status-bar.md#widgets) shared with the Status Bar. A primary `url` is required. Missing URLs produce a recoverable widget configuration error.

Provider-backed Astronomy, Astrology, Custom API, DNS Stats, Docker, Environment, Markets, Monitor, Now Playing, Releases, Repository, RSS, Server Stats, and Weather micro-widgets reuse their canonical widget initialization, provider, refresh, recovery, defaults, and live-update behavior. Bookmark, Clock, and Link remain lightweight and require no provider refresh. See [Adding a micro-widget](adding-a-micro-widget.md) for the shared registry and implementation contract.

Micro-widgets use compact item content instead of the full widget heading.
Use the link and icon options described for the individual micro-widget.
The shared widget `title-url`, `hide-header`, and `css-class` settings do not
create, hide, or style a compact item heading. A configured `title` can still
identify a source in a Status Bar error.


## Pages & Columns
![illustration of pages and columns](images/instructions/pages-and-columns.png)

Using pages and columns is how widgets are organized. Each page contains up to 3 columns and each column can have any number of widgets.

### Pages
Pages are defined through a top level `pages` property.

When `dashboards` is not configured, Glance uses its standard page behavior: the page defined first becomes the home page and all pages are automatically added to the navigation bar in the order that they were defined.

```yaml
pages:
  - name: Home
    icon: mdi:home
    columns: ...

  - name: Page 2
    icon: mdi:view-dashboard
    columns: ...

  - name: Page 3
    columns: ...
```

When [named dashboards](#named-dashboards) are configured, pages are still defined only once under `pages`, but each dashboard controls which pages appear in its navigation and in what order.

#### Properties
| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| name | string | yes | |
| icon | string | no | |
| slug | string | no | |
| width | string | no | `default` |
| desktop-navigation-width | string | no | `default` |
| center-vertically | boolean | no | false |
| hide-desktop-navigation | boolean | no | false |
| show-mobile-header | boolean | no | false |
| propagate-degraded-status | boolean | no | false |
| head-widgets | array | no | |
| bottom-widgets | array | no | |
| theme | object | no | inherited |
| columns | array | yes | |

#### `name`
The name of the page which gets shown in the navigation bar.

#### `icon`
An optional icon displayed immediately before the page name in desktop and mobile navigation. The value can be a direct image URL or an icon-library reference using the `si:`, `sh:`, `di:`, or `mdi:` prefixes documented in [Icons](#icons). Prefix the value with `auto-invert ` to automatically invert the icon for dark themes where supported.

Page icons are configured directly on individual pages and do not participate in `widget-defaults`. Omitting `icon` preserves the standard text-only navigation.

#### `slug`
The URL friendly version of the title which is used to access the page. For example if the title of the page is "RSS Feeds" you can make the page accessible via `localhost:8080/feeds` by setting the slug to `feeds`. If not defined, it will automatically be generated from the title.

Generated slugs are lowercase, replace consecutive whitespace and URL separators
(`/`, `\\`, `?`, `#`, and `%`) with a hyphen, and remove leading and trailing
hyphens. For example, `RSS / Feeds` becomes `rss-feeds` and `Week #2` becomes
`week-2`. Explicit nonempty slugs are not normalized.

Effective page slugs must be nonempty, unique, and must not conflict with reserved
Glance routes.

When upgrading from an earlier version, review automatically generated slugs for
titles containing these separators. Update affected dashboard memberships,
authorization page references, bookmarks, and external links as necessary.
Configuration references are not automatically rewritten.

#### `width`
The maximum width of the page on desktop. Possible values are `default`, `slim` and `wide`.

#### `desktop-navigation-width`
The maximum width of the desktop navigation. Useful if you have a few pages that use a different width than the rest and don't want the navigation to jump abruptly when going to and away from those pages. Possible values are `default`, `slim` and `wide`.

Here are the pixel equivalents for each value:

* default: `1600px`
* slim: `1100px`
* wide: `1920px`

> [!NOTE]
>
> When using `slim`, the maximum number of columns allowed for that page is `2`.

#### `center-vertically`
When set to `true`, vertically centers the content on the page. Has no effect if the content is taller than the height of the viewport.

#### `propagate-degraded-status`

When enabled, the page navigation tab displays a negative-color warning indicator
whenever any runtime widget on that page reports a critical or degraded refresh
state. This includes nested groups, unselected group tabs, head widgets, columns,
bottom widgets and status-bar children.

The indicator updates even while viewing another page and automatically clears
after all affected widgets recover. It works in desktop and mobile navigation,
respects dashboard access permissions and uses the existing refresh scheduler
without issuing additional provider requests.

Widgets awaiting their first refresh do not trigger an indicator. Global footer
widgets and invalid configuration placeholders are not included.

Defaults to `false`. The setting is also available under Navigation in the
visual configuration editor.

#### `hide-desktop-navigation`
Whether to show the navigation links at the top of the page on desktop.

#### `show-mobile-header`
Whether to show a header displaying the name of the page on mobile. The header purposefully has a lot of vertical whitespace in order to push the content down and make it easier to reach on tall devices.

Preview:


#### `head-widgets`

Head widgets will be shown at the top of the page, above the columns, and take up the combined width of all columns. You can specify any widget, though some will look better than others, such as the markets, RSS feed with `horizontal-cards` style, and videos widgets. Example:


```yaml
pages:
  - name: Home
    head-widgets:
      - type: markets
        hide-header: true
        markets:
          - symbol: SPY
            name: S&P 500
          - symbol: BTC-USD
            name: Bitcoin
          - symbol: NVDA
            name: NVIDIA
          - symbol: AAPL
            name: Apple
          - symbol: MSFT
            name: Microsoft

    columns:
      - size: small
        widgets:
          - type: calendar
      - size: full
        widgets:
          - type: hacker-news
      - size: small
        widgets:
          - type: weather
            location: London, United Kingdom
```

#### `bottom-widgets`

Bottom widgets will be shown at the bottom of the page, below the columns, and take up the combined width of all columns. As with `head-widgets`, you can specify any widget, though widgets designed for wider layouts will generally work best.

Example:

```yaml
pages:
  - name: Home
    columns:
      - size: small
        widgets:
          - type: calendar
      - size: full
        widgets:
          - type: hacker-news
      - size: small
        widgets:
          - type: weather
            location: London, United Kingdom

    bottom-widgets:
      - type: videos
        channels:
          - UC_x5XG1OV2P6uZZ5FSM9Ttw
```

Preview:


#### `theme`

Overrides the current base theme for this page. Omitted properties inherit from the selected base theme. See [theme resolution and inheritance](themes.md#theme-resolution-and-inheritance) for precedence and custom CSS layering.

### Named dashboards

Named dashboards allow the same configured pages to be organized into multiple independently addressable navigation sets.

Pages continue to be defined once under the top-level `pages` property. The optional top-level `dashboards` property selects which pages belong to each dashboard and controls their navigation order.

A page can belong to multiple dashboards. The page itself is not duplicated: each dashboard uses the same underlying page, widgets, cached data, and update lifecycle.

Example:

```yaml
pages:
  - name: Home
    slug: home
    columns: ...

  - name: Page 2
    slug: page2
    columns: ...

  - name: Page 3
    slug: page3
    columns: ...

  - name: Shared
    slug: shared
    columns: ...

dashboards:
  Default:
    - home
    - page2
    - page3
    - shared

  Personal:
    - home
    - page2
    - shared

  Family:
    - home
    - page3
    - shared
```

Dashboard entries reference pages by their slug. If a page does not explicitly define a `slug`, its automatically generated slug is used.

Named dashboard routes use the same title-to-slug normalization as pages.
Review external links and possible page/dashboard route collisions when upgrading
configurations with separator-containing dashboard names. Authorization dashboard
references continue to use the configured dashboard name.

Preview:


#### Default dashboard

When `dashboards` is configured, a dashboard named `Default` is required.

The `Default` dashboard controls the standard Glance routes. Its first page becomes the home page at `/`, and its pages use their normal top-level paths.

Using the example above:

```text
/          -> Home
/page2     -> Page 2
/page3     -> Page 3
/shared    -> Shared
```

Only pages assigned to `Default` appear in the default navigation.

#### Named dashboard routes

Every dashboard other than `Default` receives its own URL prefix generated from the dashboard name.

The first page assigned to the dashboard becomes its dashboard home page.

For example, the `Personal` dashboard above is available at:

```text
/personal/         -> Home
/personal/page2    -> Page 2
/personal/shared   -> Shared
```

The `Family` dashboard is available at:

```text
/family/         -> Home
/family/page3    -> Page 3
/family/shared   -> Shared
```

#### Dashboard switcher

When named dashboards are configured, the application logo in the desktop navigation acts as a dashboard switcher.

Selecting the logo opens a menu containing all available dashboards in the same order they are defined under `dashboards`. The currently active dashboard is indicated in the menu.

Selecting a dashboard navigates to that dashboard's home page:

```text
Default  -> /
Personal -> /personal/
Family   -> /family/
```

The switcher can be closed by selecting the logo again, clicking outside the menu, or pressing <kbd>Escape</kbd>. When the logo is focused using keyboard navigation, <kbd>Enter</kbd> or <kbd>Space</kbd> opens or closes the switcher.

On mobile, the available dashboards are shown with the other mobile navigation actions.

When `dashboards` is not configured, the application logo retains the standard Glance behavior and no dashboard switcher is shown.

Navigation within a named dashboard remains inside that dashboard. For example, selecting Shared while viewing the `Family` dashboard links to `/family/shared` rather than `/shared`.

A page that exists globally but is not assigned to a particular dashboard cannot be accessed through that dashboard's route.

#### Shared pages

Pages referenced by multiple dashboards are shared rather than copied.

For example, because `shared` belongs to `Default`, `Personal`, and `Family`, all three dashboard routes render the same configured Shared page:

```text
/shared
/personal/shared
/family/shared
```

This means you do not need separate page configurations for each dashboard, and widgets retain the same caching and update behavior regardless of which dashboard is used to view the page.

#### Backward compatibility

The `dashboards` property is optional.

If it is omitted, Glance behaves exactly as it does without this feature:

- the first configured page is the home page;
- all configured pages appear in navigation;
- pages use their normal top-level routes.

Existing configurations therefore continue to work without modification.

#### Validation

When `dashboards` is configured:

- a `Default` dashboard is required;
- each dashboard must contain at least one page;
- every referenced page slug must exist;
- the same page cannot be listed more than once in a dashboard;
- dashboard names must generate unique URL slugs;
- dashboard slugs cannot conflict with reserved Glance routes.

Named dashboard slugs also cannot conflict with page slugs. If a named dashboard generates the same slug as an existing page, that dashboard is ignored and a warning is logged. Glance continues running with the remaining valid dashboards and pages.

For example, if a page uses the slug `personal`, a named dashboard that also generates the slug `personal` will be ignored. The existing `/personal` page route remains available.

The order of pages in each dashboard determines both the navigation order and which page becomes that dashboard's home page.

### Columns
Columns are defined for each page using a `columns` property. There are three column sizes: `full`, `medium` and `small`.

A `small` column has a fixed width of 300px. A `full` column takes up the remaining available width. A `medium` column is used for proportional layouts: three `medium` columns divide the available width evenly, while a `medium` column paired with a `full` column uses approximately one third and two thirds of the available width, respectively.

Pages can have up to 3 columns. Traditional layouts using only `small` and `full` columns must contain either 1 or 2 `full` columns. When using `medium`, the supported layouts are three `medium` columns, or one `medium` column paired with one `full` column in either order.

When the page is displayed using the mobile layout, one column is shown at a time regardless of its configured size.

Example:

```yaml
pages:
  - name: Home
    columns:
      - size: small
        widgets: ...
      - size: full
        widgets: ...
      - size: small
        widgets: ...
```

#### Properties
| Name | Type | Required |
| ---- | ---- | -------- |
| size | string | yes |
| widgets | array | no |

The `size` property accepts `small`, `medium` or `full`.

Here are some of the possible traditional column configurations:


```yaml
columns:
  - size: small
    widgets: ...
  - size: full
    widgets: ...
  - size: small
    widgets: ...
```


```yaml
columns:
  - size: full
    widgets: ...
  - size: small
    widgets: ...
```


```yaml
columns:
  - size: full
    widgets: ...
  - size: full
    widgets: ...
```

Three equal-width columns can be configured using `medium`:

```yaml
columns:
  - size: medium
    widgets: ...
  - size: medium
    widgets: ...
  - size: medium
    widgets: ...
```

Preview:


A one-third/two-thirds layout can be configured with `medium` and `full`:

```yaml
columns:
  - size: medium
    widgets: ...
  - size: full
    widgets: ...
```

Preview:


The order can be reversed to place the wider column first:

```yaml
columns:
  - size: full
    widgets: ...
  - size: medium
    widgets: ...
```


## Widgets

Widgets are the individual components used to build Glance pages. See the [widget catalog and reference](widgets.md) for available widgets, shared widget properties, examples, and configuration details.

## Retired integrations

The native Reddit widget and runtime Playwright/Chromium CDP integration have been removed following continued Reddit access failures. Upgrading with the known retired settings still present is supported: Glance logs source-aware, value-free retirement warnings without blocking `config:validate` or the configuration editor. The original YAML is not rewritten.

- The top-level `playwright` section, `widget-defaults.types.reddit`, the legacy Reddit-only `widget-defaults.global.proxy` setting, and named Reddit provider profiles are ignored. No retired provider or proxy is initialized or offered for creation in the editor.
- Existing `type: reddit` widgets (including nested and included widgets) retain an informational error placeholder at the original layout position. They have no editable widget fields or active requests; edit the YAML to remove them. Valid siblings and unrelated editor operations remain available.
- RSS ignores the retired `use-playwright` feed property and uses ordinary HTTP retrieval. Remove feeds that required browser-backed access rather than expecting Reddit scraping to resume.
- Variable expressions in source-proven retired scalar values are left unexpanded, so credentials used only by those entries can be removed. Values shared through YAML aliases or otherwise not provably confined to retired entries still follow normal variable validation. Active configuration always requires its normal variables and secrets.
- Remove the obsolete sections, widgets and profiles when convenient. Retain ordinary RSS feeds, bookmarks and search shortcuts, and run `glance config:validate` to confirm no unrelated configuration errors exist. Retire the external Chromium service and credentials only if no other applications need them. Playwright used for repository browser tests is not removed.

---

[Glance README](../README.md) · [Widgets](widgets.md) · [Themes](themes.md) · [Preconfigured pages](preconfigured-pages.md) · [Back to top](#configuring-glance)
