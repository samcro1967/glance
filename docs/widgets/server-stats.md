# Server Stats

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Glance README](../../README.md)

See CPU load, memory and disk usage for the system running Glance and for
remote systems that run the Glance Agent. Use one widget to compare several
servers or add a widget per server to separate their layouts.

## Quick start

```yaml
- type: server-stats
  servers:
    - type: local
      name: Services
```

Omit `servers` to show the local system. In a container, the local collector's
view depends on which host resources are available to the container. For a
different machine, install the [Glance Agent](https://github.com/glanceapp/agent)
and add its URL. If the agent requires a token, reference it from Glance's
environment.

```yaml
- type: server-stats
  servers:
    - type: local
      name: Dashboard host
    - type: remote
      name: Backup server
      url: https://agent.example.net
      token: ${BACKUP_AGENT_TOKEN}
```

In the event that the CPU temperature goes over 80°C, a flame icon will appear next to the CPU. The progress indicators will also turn red (or the equivalent of your negative color) to hopefully grab your attention if anything is unusually high:


![Server Stats widget](../images/widgets/server-stats.png)

**Mobile preview:**

![Server Stats mobile preview](../images/widgets/mobile/server-stats.png)

## CPU load

On Linux, the CPU value represents the 1-minute system load average divided by the number of logical CPU cores, expressed as a percentage. The popover also shows the corresponding 15-minute average. Values are capped at 100% and truncated to whole numbers.

Linux load average includes runnable tasks and tasks in uninterruptible sleep, commonly waiting for disk I/O. Consequently, heavy disk activity can raise this value even when actual CPU utilization is low. This is a measure of system load rather than a direct measurement of CPU utilization.

The local Windows collector uses a separate calculation without dividing by the logical CPU count. For remote servers, Glance displays the values supplied by the agent without recalculating them.

The widget header identifies Server Stats as a work in progress. Available
measurements depend on the local platform or on what the agent returns.

## Expanded view

Use the expand control in the widget header to open detailed cards for the configured servers. The expanded view shows reachability, platform and uptime information, CPU load and temperature, RAM and optional swap usage, and each visible mountpoint with its individual storage usage.

![Server Stats expanded view](../images/widgets/server-stats-expanded.png)

## Configuration

This widget also supports the [shared widget properties](../widgets.md#shared-properties).
| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| servers | array | no |  |

### `servers`
If not provided it will display the statistics of the server Glance is running on.

### Properties for both `local` and `remote` servers
| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| type | string | yes |  |
| name | string | no |  |
| hide-swap | boolean | no | false |
| hide-compact-header | boolean | no | false |

#### `type`
Whether to display statistics for the local server or a remote server. Possible values are `local` and `remote`.

#### `name`
The name of the server which will be displayed on the widget. If not provided it will default to the server's hostname.

#### `hide-swap`
Hide the swap measurement in the ordinary widget and its expanded view.
For a footer or Status Bar micro-widget, choose whether to include `swap`
with the micro-widget's `display` list.

#### `hide-compact-header`
When `true`, hides the server name and status/uptime header in the compact view while retaining CPU, RAM, and disk statistics. The expanded view continues to show the server identity and status. This option applies independently to each server and defaults to `false`.

```yaml
- type: server-stats
  servers:
    - type: local
      name: Services
      hide-compact-header: true
```

**Compact preview with header hidden:**

![Server Stats without compact server header](../images/widgets/server-stats-header-hidden.png)

**Mobile preview with header hidden:**

![Server Stats mobile without compact server header](../images/widgets/mobile/server-stats-header-hidden.png)

### Additional properties for the `local` server
| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| cpu-temp-sensor | string | no |  |

### Mountpoint properties for both `local` and `remote` servers
| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| hide-mountpoints-by-default | boolean | no | false |
| mountpoint-order | string | no | usage |
| mountpoints | map\[string\]object | no |  |

#### `cpu-temp-sensor`
The name of the sensor to use for the CPU temperature. When not provided the widget will attempt to find the correct one, if it fails to do so the temperature will not be displayed. To view the available sensors you can use `sensors` command.

#### `hide-mountpoints-by-default`
For an existing server entry, the configuration editor can set this to `true`. Approved mountpoint profiles can then show individual mounts.

If set to `true` you'll have to manually make each mountpoint visible by adding a `hide: false` property to it like so:

```yaml
- type: server-stats
  servers:
    - type: local
      hide-mountpoints-by-default: true
      mountpoints:
        "/":
          hide: false
        "/mnt/data":
          hide: false
```

This is useful if you're running Glance inside of a container which usually mounts a lot of irrelevant filesystems.

#### `mountpoint-order`
Controls the order in which mountpoints are displayed. Possible values are:

- `usage` — highest disk usage first. This is the default and preserves the existing behavior.
- `name` — alphabetical by the displayed mountpoint name. If no custom name is configured, the mountpoint path is used.
- `path` — alphabetical by mountpoint path.

The selected order applies consistently to the disk percentage shown in the widget, the combined disk progress bar, and the mountpoint popover.

Example:

```yaml
- type: server-stats
  servers:
    - type: local
      mountpoint-order: name
      mountpoints:
        "/mnt/disk1":
          name: Disk 1
        "/mnt/disk2":
          name: Disk 2
        "/mnt/cache":
          name: Cache
```

#### `mountpoints`
A map of mountpoints to display disk usage for. The key is the path to the mountpoint and the value is an object with optional properties. For remote servers, these settings filter and rename mountpoints reported by the remote agent; they cannot add paths that the agent did not report. Example:

```yaml
mountpoints:
  "/":
    name: Root
  "/mnt/data":
    name: Data
  "/boot/efi":
    hide: true
```

### Properties for each `mountpoint`
| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| name | string | no |  |
| hide | boolean | no | false |

#### `name`
The name of the mountpoint which will be displayed on the widget. If not provided it will default to the mountpoint's path.

The configuration editor can set a non-empty name for existing mountpoints whose source it can verify. The editor identifies these entries by number.

Administrators with an explicit `auth.config-editor-profile-writers` grant can add, change, remove, show or hide configured mounts through approved aliases. Define the aliases in operator-managed YAML under `server.config-inspector.editor.mountpoint-profiles`. The browser uses aliases for these operations.

```yaml
server:
  config-inspector:
    editor:
      mountpoint-profiles:
        local-archive:
          path: /mnt/archive
        remote-archive:
          path: /mnt/archive
          agent-url: https://agent.example.net
```

An alias with no `agent-url` applies to the local collector. It authorizes use of the exact absolute path for disk usage reporting, so choose a stable mount controlled by the operator. A remote alias applies only to an existing agent with the exact configured URL and matches only paths the agent reports. Mountpoint visibility can expose usage and paths to dashboard users who can view the widget.

#### `hide`
Whether to hide this mountpoint from the widget.

### Properties for `remote` servers
| Name | Type | Required | Default |
| ---- | ---- | -------- | ------- |
| url | string | yes |  |
| token | string | no |  |
| timeout | string | no | 5s |
| allow-insecure | boolean | no | false |

#### `url`
The URL and port of the server to fetch the statistics from.

#### `token`
The authentication token to use when fetching the statistics.

#### `timeout`
The maximum time to wait for a response from the server. The value is a string and must be a number followed by one of s, m, h, d. Example: `10s` for 10 seconds, `1m` for 1 minute, etc.

#### `allow-insecure`
Whether to allow invalid/self-signed certificates when fetching statistics from a remote server.


## HTTP request timeout

Configure `timeout` on remote entries in `servers`, or inherit it from global/type defaults. The built-in default is 5s; explicit `0s` selects the central 5s baseline. The limit applies per HTTP request rather than to the complete refresh. See [HTTP request timeouts](../request-timeouts.md) for supported scopes, precedence, cache behavior, and exceptions.

---

[Widgets](../widgets.md) · [Configuration](../configuration.md) · [Back to top](#server-stats)
