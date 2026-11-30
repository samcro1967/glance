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

run_glance() {
    docker run -d --name "$glance" --network "$prefix" --user "$(id -u):$(id -g)" \
        --env GLANCE_EDITOR_BROWSER_RECOVERY=/app/config-recovery \
        --mount "type=bind,source=$PWD/testdata/assets,target=/app/testdata/assets,readonly" \
        --mount "type=bind,source=$fixture/recovery,target=/app/config-recovery" "$@" "$image" >/dev/null
}

start_glance() {
    run_glance "$@"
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

snapshot() {
    curl --noproxy '*' -kfsS --max-time 3 -b "$fixture/cookie" https://localhost:18443/api/config-inspector/snapshot
}

qualify_external_lock() {
    curl --noproxy '*' -kfsS --max-time 5 -c "$fixture/cookie" \
        -H 'Content-Type: application/json' -d '{"username":"fixture-writer","password":"editor-fixture-password"}' \
        https://localhost:18443/api/authenticate >/dev/null
    local source="$fixture/config/nested/clock.yml"
    cp -p -- "$source" "$fixture/clock.original"
    snapshot | grep -F 'Fixture clock' >/dev/null
    (
        flock -x 9
        sed -i 's/Fixture clock/Intermediate coordination clock/' "$source"
        sleep 1
        snapshot | grep -F 'Fixture clock' >/dev/null
        sed -i 's/Intermediate coordination clock/Final coordination clock/' "$source"
        sleep 1
        snapshot | grep -F 'Fixture clock' >/dev/null
    ) 9<>"$fixture/recovery/transaction.lock"
    local accepted=false
    for _ in {1..12}; do
        if snapshot | grep -F 'Final coordination clock' >/dev/null; then
            accepted=true
            break
        fi
        sleep 1
    done
    [[ "$accepted" == true ]]
    cp -p -- "$fixture/clock.original" "$source"
    for _ in {1..12}; do
        if snapshot | grep -F 'Fixture clock' >/dev/null; then
            return
        fi
        sleep 1
    done
    return 1
}

mount="type=bind,source=$fixture/config,target=/app/config"
echo "=== Writable directory bind as non-root through Caddy ==="
start_glance --mount "$mount"
qualify_external_lock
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
docker rm -f "$glance" >/dev/null

echo "=== Interrupted transaction with a replaced recovery bind ==="
mkdir -m 0700 "$fixture/integrity-config"
mv -- "$fixture/recovery" "$fixture/recovery-browser"
mkdir -m 0700 "$fixture/recovery"
printf '%s\n' 'server:' '  host: 0.0.0.0' '  port: 8080' '  config-inspector:' \
    '    enabled: true' '    editor:' '      enabled: true' '      origin: https://localhost:18443' \
    '      recovery-directory: /app/config-recovery' '      coordination: cooperative' \
    'auth:' '  secret-key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA==' '  users: {writer: {password: editor-fixture-password}}' \
    '  config-inspector-writers: {local-users: [writer]}' \
    'pages:' '  - name: Home' '    center-vertically: false # preserve' '    columns:' \
    '      - size: full' '        widgets:' '          $include: clock.yml' > "$fixture/integrity-config/glance.yml"
printf '%s\r\n' '- type: clock' '  hide-header: false # preserve' > "$fixture/integrity-config/clock.yml"
chmod 0600 "$fixture/integrity-config/"*.yml
sha256sum "$fixture/integrity-config/"*.yml > "$fixture/integrity-before.sha256"
CGO_ENABLED=0 go test -c -o "$fixture/recovery-test" ./internal/glance
integrity_mount="type=bind,source=$fixture/integrity-config,target=/app/config"
docker run --rm --user "$(id -u):$(id -g)" --env GLANCE_TEST_DOCKER_RECOVERY_FIXTURE=true \
    --mount "$integrity_mount" --mount "type=bind,source=$fixture/recovery,target=/app/config-recovery" \
    --mount "type=bind,source=$fixture/recovery-test,target=/qa/recovery-test,readonly" \
    --entrypoint /qa/recovery-test "$image" -test.run '^TestConfigEditorDockerRecoveryFixture$'
grep -F 'center-vertically: true' "$fixture/integrity-config/glance.yml" >/dev/null
mv -- "$fixture/recovery" "$fixture/recovery-interrupted"
mkdir -m 0700 "$fixture/recovery"
run_glance --mount "$integrity_mount"
verified=false
for _ in {1..20}; do
    status="$(curl --noproxy '*' -ksS --max-time 2 -o "$fixture/recovery-response" -w '%{http_code}' https://localhost:18443/ || true)"
    if [[ "$status" == 503 ]] && grep -F 'could not verify configuration editor recovery' "$fixture/recovery-response" >/dev/null; then
        verified=true
        break
    fi
    sleep 1
done
[[ "$verified" == true ]]
docker rm -f "$glance" >/dev/null
mv -- "$fixture/recovery" "$fixture/recovery-replacement"
mv -- "$fixture/recovery-interrupted" "$fixture/recovery"
start_glance --mount "$integrity_mount"
sha256sum -c "$fixture/integrity-before.sha256"
if compgen -G "$fixture/integrity-config/.glance-edit-witness-*" >/dev/null; then
    echo 'Verified recovery did not retire the transaction witness.' >&2
    exit 1
fi
docker rm -f "$glance" >/dev/null
