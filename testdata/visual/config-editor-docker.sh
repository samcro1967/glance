#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
if [ -z "${GLANCE_EDITOR_CADDY_IMAGE:-}" ]; then
    echo "Set GLANCE_EDITOR_CADDY_IMAGE to the local Caddy image ID to qualify." >&2
    exit 2
fi
if [ "$(id -u)" -eq 0 ]; then
    echo "Run this qualification as the non-root user who owns the test files." >&2
    exit 2
fi
docker image inspect "$GLANCE_EDITOR_CADDY_IMAGE" >/dev/null

fixture="$(mktemp -d "$PWD/.glance-editor-docker.XXXXXX")"
suffix="${fixture##*.}"
prefix="glance-editor-${suffix,,}"
glance="$prefix-glance"
proxy="$prefix-caddy"
image="$prefix:local"
cleanup() {
    docker rm -f "$glance" "$proxy" >/dev/null 2>&1 || true
    docker network rm "$prefix" >/dev/null 2>&1 || true
    docker image rm "$image" >/dev/null 2>&1 || true
    rm -rf -- "$fixture"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# shellcheck source=testdata/visual/config-editor-fixture.sh
source testdata/visual/config-editor-fixture.sh
prepare_config_editor_fixture "$fixture"
docker build -t "$image" .
docker network create "$prefix" >/dev/null
printf '%s\n' '{' '    auto_https off' '    admin off' '}' 'https://localhost:18443 {' \
    '    tls /qa/cert.pem /qa/key.pem' "    reverse_proxy $glance:8080" '}' \
    'http://:18089 {' \
    '    handle /visual-test-extension-fallback {' \
    '        root * /qa' \
    '        rewrite * /extension-fallback.json' \
    '        file_server' \
    '    }' \
    '}' > "$fixture/Caddyfile"
printf '%s\n' '{"blocks":[{"type":"metrics","items":[{"label":"REQUESTS","value":"12,402"}]}]}' > "$fixture/extension-fallback.json"
docker run -d --name "$proxy" --network "$prefix" -p 127.0.0.1:18443:18443 \
    --mount "type=bind,source=$fixture/Caddyfile,target=/qa/Caddyfile,readonly" \
    --mount "type=bind,source=$fixture/extension-fallback.json,target=/qa/extension-fallback.json,readonly" \
    --mount "type=bind,source=$fixture/cert.pem,target=/qa/cert.pem,readonly" \
    --mount "type=bind,source=$fixture/key.pem,target=/qa/key.pem,readonly" --entrypoint caddy \
    "$GLANCE_EDITOR_CADDY_IMAGE" run --config /qa/Caddyfile --adapter caddyfile >/dev/null
peer="$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$proxy")"
if [[ ! "$peer" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "Could not determine the isolated Caddy peer address." >&2
    exit 1
fi
sed -i -e 's/host: 127.0.0.1/host: 0.0.0.0/' -e 's/port: 18080/port: 8080/' \
    -e "s/trusted-proxies: \[127.0.0.1\]/trusted-proxies: [$peer]/" \
    -e 's|file-profile-root: .*|file-profile-root: /app/config/approved-files|' \
    -e "s|http://127.0.0.1:18089/visual-test-extension-fallback|http://$proxy:18089/visual-test-extension-fallback|" \
    "$fixture/config/glance.yml"

start_glance() {
    docker run -d --name "$glance" --network "$prefix" --user "$(id -u):$(id -g)" \
        --env GLANCE_EDITOR_BROWSER_RECOVERY=/app/config-recovery \
        --mount "type=bind,source=$PWD/testdata/assets,target=/app/testdata/assets,readonly" \
        --mount "type=bind,source=$fixture/recovery,target=/app/config-recovery" "$@" "$image" >/dev/null
    for _ in {1..20}; do
        if curl --noproxy '*' -kfsS https://localhost:18443/api/healthz >/dev/null 2>&1; then
            return
        fi
        sleep 1
    done
    docker logs --tail 40 "$glance" >&2
    docker logs --tail 40 "$proxy" >&2
    echo "The isolated editor test instance did not become ready." >&2
    return 1
}

mount="type=bind,source=$fixture/config,target=/app/config"
echo "=== Writable directory bind as non-root through Caddy ==="
start_glance --mount "$mount"
node testdata/visual/config-editor-browser.js "$fixture" --external-proxy
docker rm -f "$glance" >/dev/null

echo "=== Read-only directory bind ==="
start_glance --mount "$mount,readonly"
node testdata/visual/config-editor-browser.js "$fixture" --external-proxy --read-only
docker rm -f "$glance" >/dev/null

echo "=== Individual-file bind ==="
cp "$fixture/config/glance.yml" "$fixture/file-mount.yml"
start_glance --mount "$mount" \
    --mount "type=bind,source=$fixture/file-mount.yml,target=/app/config/glance.yml"
node testdata/visual/config-editor-browser.js "$fixture" --external-proxy --read-only
