#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

MODE="${1:-qa}"
shift || true

case "$MODE" in
    config-editor|config-editor-rss-filter|config-editor-origins|config-editor-gallery|config-editor-registry|config-editor-ux|config-editor-refinement|config-editor-final)
        RUNNER="testdata/visual/config-editor-browser.js"
        RUNNER_ARGS=()
        ACTIVITY="Configuration editor browser check"
        ;;
    config-inspector|config-inspector-scale)
        RUNNER="testdata/visual/config-inspector-browser.js"
        RUNNER_ARGS=()
        ACTIVITY="Configuration inspector browser check"
        ;;
    widget-loading)
        RUNNER="testdata/visual/widget-loading-browser.js"
        RUNNER_ARGS=()
        ACTIVITY="Widget loading browser check"
        ;;
    frontend)
        RUNNER="testdata/visual/frontend-check.js"
        RUNNER_ARGS=()
        ACTIVITY="Frontend regression check"
        ;;
    frontend-coverage)
        RUNNER="testdata/visual/frontend-check.js"
        RUNNER_ARGS=()
        ACTIVITY="Frontend coverage check"
        ;;
    todo-navigation|todo-navigation-server)
        RUNNER="testdata/visual/todo-navigation-browser.js"
        RUNNER_ARGS=()
        ACTIVITY="To-do navigation persistence check"
        ;;
    login-return)
        RUNNER="testdata/visual/login-return-browser.js"
        RUNNER_ARGS=()
        ACTIVITY="Login return browser check"
        ;;
    guest)
        RUNNER="testdata/visual/guest-access-screenshots.js"
        RUNNER_ARGS=()
        ACTIVITY="Guest access browser check"
        ;;
    qa)
        RUNNER="testdata/visual/screenshots.js"
        RUNNER_ARGS=()
        ACTIVITY="Visual QA capture"
        ;;
    docs)
        RUNNER="testdata/visual/screenshots.js"
        RUNNER_ARGS=(--docs)
        ACTIVITY="Documentation screenshot capture"
        ;;
    all)
        RUNNER="testdata/visual/screenshots.js"
        RUNNER_ARGS=(--all)
        ACTIVITY="Visual QA and documentation capture"
        ;;
    *)
        echo "ERROR: unknown visual runner mode: $MODE" >&2
        echo "Expected: frontend, frontend-coverage, login-return, todo-navigation, todo-navigation-server, guest, widget-loading, config-inspector, config-inspector-scale, config-editor, config-editor-origins, config-editor-gallery, config-editor-registry, config-editor-ux, config-editor-refinement, config-editor-final, qa, docs, or all" >&2
        exit 2
        ;;
esac

fixture_dir=""
coverage_dir=""
cleanup() {
    rc=$?
    trap - EXIT INT TERM

    if [ -n "$coverage_dir" ]; then
        rm -rf -- "$coverage_dir"
    fi

    echo
    echo "=== RUNNER CLEANUP ==="

    if [ "$rc" -ne 0 ]; then
        echo "$ACTIVITY failed with exit code $rc."
    else
        echo "$ACTIVITY complete."
    fi

    # This runner owns the temporary deterministic Glance instance and fixture
    # API it starts. Always clean them up before returning, on success or failure.
    make test-instance-stop >/dev/null 2>&1 || true
    if [ -n "$fixture_dir" ]; then
        rm -rf -- "$fixture_dir"
    fi

    exit "$rc"
}

trap cleanup EXIT INT TERM

cd "$ROOT"

if [ "$MODE" = "frontend-coverage" ]; then
    coverage_dir="$(mktemp -d "${TMPDIR:-/tmp}/glance-frontend-coverage.XXXXXX")"
    coverage_output="$coverage_dir/main.json"
    RUNNER_ARGS=(--coverage="$coverage_output")
fi

if [ "$MODE" = "config-editor-gallery" ]; then
    export GLANCE_EDITOR_GALLERY="${GLANCE_EDITOR_GALLERY:-testdata/visual/screenshots/editor-review}"
    export GLANCE_EDITOR_REVISION="${GLANCE_EDITOR_REVISION:-$(git rev-parse HEAD)}"
    mkdir -p -- "$(dirname -- "$GLANCE_EDITOR_GALLERY")"
    mkdir -- "$GLANCE_EDITOR_GALLERY"
    export GLANCE_EDITOR_SCREENSHOTS="$GLANCE_EDITOR_GALLERY"
    make config-editor-coverage COVERAGE_FILE="$GLANCE_EDITOR_GALLERY/properties.json"
fi

echo "=== PREPARE TEST INSTANCE ==="
make test-instance-stop >/dev/null 2>&1 || true

echo
echo "=== START TEST INSTANCE + FIXTURE API ==="
if [ "$MODE" = "guest" ] || [ "$MODE" = "login-return" ]; then
    make test-instance-start TEST_CONFIG=testdata/guest-access.yml
elif [ "$MODE" = "todo-navigation" ]; then
    make test-instance-start TEST_CONFIG=testdata/todo-navigation.yml
elif [ "$MODE" = "todo-navigation-server" ]; then
    fixture_dir="$(mktemp -d /tmp/glance-todo-navigation.XXXXXX)"
    {
        head -n 3 testdata/todo-navigation.yml
        printf "%s\n" \
            "  personal-state:" \
            "    enabled: true" \
            "    path: $fixture_dir/state.json"
        tail -n +4 testdata/todo-navigation.yml
        printf "\n%s\n" \
            "auth:" \
            "  secret-key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA==" \
            "  users:" \
            "    todo-test:" \
            "      password: fixture-password"
    } > "$fixture_dir/glance.yml"
    RUNNER_ARGS=(--server)
    make test-instance-start TEST_CONFIG="$fixture_dir/glance.yml"
elif [ "$MODE" = "widget-loading" ]; then
    make test-instance-start TEST_CONFIG=testdata/widget-loading.yml
elif [ "$MODE" = "config-inspector" ]; then
    make test-instance-start TEST_CONFIG=testdata/config-inspector.yml
elif [[ "$MODE" == config-editor* ]]; then
    fixture_dir="$(mktemp -d "$ROOT/.glance-editor-browser.XXXXXX")"
    # shellcheck source=testdata/visual/config-editor-fixture.sh
    source testdata/visual/config-editor-fixture.sh
    prepare_config_editor_fixture "$fixture_dir"
    RUNNER_ARGS=("$fixture_dir")
    if [ "$MODE" = "config-editor-gallery" ] || [ "$MODE" = "config-editor-registry" ]; then
        export GLANCE_EDITOR_PROVIDER_FIXTURE_ARR=visual-fixture-arr-token
        export GLANCE_EDITOR_PROVIDER_FIXTURE_MEDIA=visual-fixture-media-token
        export GLANCE_EDITOR_PROVIDER_FIXTURE_SEERR=visual-fixture-seerr-token
    fi
    if [ "$MODE" = "config-editor-rss-filter" ]; then
        sed -i "/^  - name: Second fixture$/,/^    columns:$/ s|^      - type: status-bar$|      - type: rss\n        title: RSS filter acceptance\n        include: [Docker, C++]\n        exclude: [sponsored, AT\&T]\n        feeds:\n          - url: https://example.com/rss\n            include: [security, .NET]\n            exclude: [beta]\n      - type: status-bar|" "$fixture_dir/config/glance.yml"
        RUNNER_ARGS+=(--rss-filter)
    elif [ "$MODE" = "config-editor-origins" ]; then
        sed -i -e 's/trusted-proxies: .*/trusted-proxies: [127.0.0.2]/' \
            -e 's|      origin: .*|      allow-insecure: true\n      origins: [https://localhost:18443, http://editor-http.test:18080]|' \
            "$fixture_dir/config/glance.yml"
        RUNNER_ARGS+=(--origins)
    elif [ "$MODE" = "config-editor-gallery" ]; then
        GLANCE_EDITOR_CREATION_AUDIT_PATH="$(realpath -- "$GLANCE_EDITOR_GALLERY")/creation.json" \
            GLANCE_EDITOR_REGISTRY_FIXTURE="$fixture_dir/config/gallery-registry.yml" \
            GLANCE_EDITOR_PROVIDER_FIXTURE_DIR="$fixture_dir" \
            make test-focused TEST_PACKAGE=./internal/glance TEST_RUN='^TestConfigEditor(RegistryCreation|ProviderProfileRegistry)Audit$'
        cp -- "$GLANCE_EDITOR_GALLERY/creation.json" "$fixture_dir/creation.json"
        node testdata/visual/config-editor-registry.js "$fixture_dir" --gallery
        sed -i '/^dashboards:$/i\  $include: gallery-registry.yml' "$fixture_dir/config/glance.yml"
        {
            printf '  Registry:\n'
            sed -n 's/^- name: //p' "$fixture_dir/config/gallery-registry.yml" |
                tr 'A-Z ' 'a-z-' | sed 's/^/    - /'
        } >> "$fixture_dir/config/glance.yml"
    elif [ "$MODE" = "config-editor-registry" ]; then
        GLANCE_EDITOR_CREATION_AUDIT_PATH="$fixture_dir/creation.json" \
            GLANCE_EDITOR_PROVIDER_FIXTURE_DIR="$fixture_dir" \
            make test-focused TEST_PACKAGE=./internal/glance TEST_RUN='^TestConfigEditor(RegistryCreation|ProviderProfileRegistry)Audit$'
        node testdata/visual/config-editor-registry.js "$fixture_dir"
        RUNNER_ARGS+=(--registry)
    elif [ "$MODE" = "config-editor-ux" ] || [ "$MODE" = "config-editor-refinement" ] || [ "$MODE" = "config-editor-final" ]; then
        cp -- testdata/config-editor-hearth.yml "$fixture_dir/config/hearth.yml"
        printf '%s\n' '- type: clock' '  title: Shared clock fixture' > "$fixture_dir/config/hearth-shared.yml"
        chmod 0600 "$fixture_dir/config/hearth.yml" "$fixture_dir/config/hearth-shared.yml"
        sed -i '/^dashboards:$/i\  $include: hearth.yml' "$fixture_dir/config/glance.yml"
        sed -i '/^  Default:$/a\    - hearth-review' "$fixture_dir/config/glance.yml"
        if [ "$MODE" = "config-editor-refinement" ]; then
            node testdata/visual/config-editor-refinement.js "$fixture_dir"
            RUNNER_ARGS+=(--refinement)
        elif [ "$MODE" = "config-editor-final" ]; then
            node testdata/visual/config-editor-final.js "$fixture_dir"
            RUNNER_ARGS+=(--final)
        else
            RUNNER_ARGS+=(--ux)
        fi
    fi
    export GLANCE_EDITOR_BROWSER_RECOVERY="$fixture_dir/recovery"
    make test-instance-start TEST_CONFIG="$fixture_dir/config/glance.yml"
elif [ "$MODE" = "config-inspector-scale" ]; then
    fixture_dir="$(mktemp -d /tmp/glance-inspector-scale.XXXXXX)"
    GLANCE_INSPECTOR_SCALE_FIXTURE="$fixture_dir" make test-focused \
        TEST_PACKAGE=./internal/glance TEST_RUN='^TestConfigInspectorScale$'
    make test-instance-start TEST_CONFIG="$fixture_dir/glance.yml"
    RUNNER_ARGS=(--scale)
else
    make test-instance-start
fi

echo
if [ "$MODE" = "frontend" ] || [ "$MODE" = "frontend-coverage" ]; then
    echo "=== RUN FRONTEND CHECKS ==="
else
    echo "=== CAPTURE VISUALS ==="
fi
node "$RUNNER" "${RUNNER_ARGS[@]}" "$@"
if [ "$MODE" = "frontend-coverage" ]; then
    node testdata/visual/frontend-coverage.js "$coverage_output"
fi
