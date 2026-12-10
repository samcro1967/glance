# Glance visual QA fixture

The visual QA configuration mirrors the eight widget categories in `docs/widgets.md`. The separate `Themes` dashboard exercises global inheritance, explicit dark and light page themes, partial overrides, semantic components, and nested composition.

## Contracts

- `test-instance.yml` is the complete local visual QA dashboard.
- `testdata/expanded-theme.yml` owns the expanded global theme fixture.
- `testdata/screenshot-calendar.ics` preserves the original reference calendar.
- `testdata/visual/generate-calendar.py` generates the date-relative `generated-calendar.ics` for Calendar and ICS Events during test-instance startup. The generated file is ignored by Git and removed during cleanup.
- `widget-gallery.json` classifies every registered widget exactly once.
- `visual-pages.json` lists the canonical pages captured by browser QA.
- `docs-images.json` explicitly lists documentation PNGs managed by automation.
- `check-gallery.py` fails when registry, page, or docs-image contracts drift.
- `screenshots.js` captures QA pages and documentation images with project-local Playwright and system Google Chrome.

## Commands

`make visual-check` validates structural contracts without opening a browser.

`bash testdata/visual/run.sh config-inspector` checks the native inspector with
the Makefile-managed runtime and a separate synthetic fixture. Set
`GLANCE_INSPECTOR_SCREENSHOTS` to a directory outside the repository to capture
the desktop dark and narrow light views.

`make config-editor-check` exercises the desktop and mobile editor with
synthetic credentials and a loopback HTTPS reverse proxy. The editable fixture
is copied onto the repository filesystem so the test can qualify the local
write profile. The runner uses ports 18080 and 18443 and removes the copy and
recovery records when it finishes.

`make config-editor-registry-check` runs the generated creation audit through
Chromium on the same disposable runtime. It creates, activates, and removes
each applicable widget and micro-widget and compares all fixture source bytes
after removal. For operator-managed settings it verifies that an ordinary
writer sees the disabled creation form and that the separate profile writer
can create and remove the same widget from a local fixture profile. The runner
prints each case outcome as JSON. Its assertions cover configuration activation
and source restoration. Provider response content is outside this check.

`make config-editor-docker-check GLANCE_EDITOR_CADDY_IMAGE=<local-image-id>`
repeats the browser checks with the selected Caddy image and a disposable
Glance image on a dedicated Docker network. It tests a writable directory bind
as the invoking non-root UID/GID, a read-only directory bind, and an individual
file bind. It uses the loopback HTTPS port 18443 and a temporary fixture,
certificates, and recovery directory. The tests use synthetic configuration
and leave the running Caddy and Glance containers alone.

`make visual-screenshots` captures all canonical QA pages into `testdata/visual/screenshots/`. These files are intentionally ignored by Git. Use `VISUAL_DASHBOARD=<name>` or `VISUAL_PAGE=<slug>` to refresh only one dashboard or canonical page without deleting unrelated captures, for example `make visual-screenshots VISUAL_DASHBOARD=themes` or `make visual-screenshots VISUAL_PAGE=theme-components`.

`make visual-docs` stages every managed browser documentation capture by default. Use `VISUAL_DASHBOARD=<name>` or `VISUAL_PAGE=<slug>` for a targeted refresh. The staging pre-check permits newly registered browser-managed images to be absent from `docs/images` so they can be captured and reviewed before promotion; static-managed images, manifest ownership, Markdown references, and unmanaged files remain strict.

`make visual-docs` also supports `VISUAL_IMAGE=<manifest-relative-path>` to stage exactly one browser-managed documentation image. `VISUAL_DASHBOARD`, `VISUAL_PAGE`, and `VISUAL_IMAGE` are mutually exclusive capture scopes, and the selected image must exist in `docs-images.json` with `kind: browser`. For example: `make visual-docs VISUAL_IMAGE=instructions/footer-micro-widgets.png`.

`make visual-docs-promote` promotes reviewed staged captures. Use `VISUAL_DASHBOARD=<name>` or `VISUAL_PAGE=<slug>` to promote the matching visual scope, or `VISUAL_IMAGE=<manifest-relative-path>` to promote exactly one browser-managed image, for example `make visual-docs-promote VISUAL_IMAGE=instructions/footer-micro-widgets.png`. `VISUAL_DASHBOARD`, `VISUAL_PAGE`, and `VISUAL_IMAGE` are mutually exclusive promotion scopes. A `VISUAL_IMAGE` selection must exist in `docs-images.json` and be browser-managed.

Full promotion retains the exact complete-staging-set contract. `make visual-check` remains the strict final contract and requires every managed documentation image to exist in `docs/images`. Diagrams, instructional screenshots, GIFs, and other static-managed media are preserved rather than browser-captured.

`make visual-all` runs the structural check and both screenshot modes.

The runner defaults to `http://127.0.0.1:18080` and `/usr/bin/google-chrome`. Override them with `GLANCE_VISUAL_URL` and `GLANCE_VISUAL_CHROME` when necessary.

Service-dependent widgets intentionally use a closed localhost endpoint where a public deterministic provider is unavailable. This keeps the fixture public/test-safe and provides explicit error/degraded-state coverage. Docker Containers depends on the runtime Docker socket.

## Widget style variants: desktop and mobile documentation

Keep canonical QA widget screenshots separate from documentation images. The
canonical QA mobile screenshot uses the full 430x900 viewport; do not change
that default to crop documentation variants.

For a distinct style variant, add a deterministic widget fixture with a stable
selector in `test-instance.yml`, declare the style in `widget-variants.json`,
and register both images in `docs-images.json`:

```json
"widgets/example-horizontal.png": {
  "kind": "browser", "capture": "element",
  "route": "/appropriate-page", "selector": ".visual-fixture-example-horizontal"
},
"widgets/mobile/example-horizontal.png": {
  "kind": "browser", "capture": "element",
  "route": "/appropriate-page", "selector": ".visual-fixture-example-horizontal",
  "viewport": { "width": 430, "height": 900 },
  "mobileCapture": "element"
}
```

`mobileCapture: "element"` is opt-in and crops to the widget after selecting its
mobile column and scrolling it into view. Without this option, mobile element
recipes preserve the full viewport, including navigation. The contract permits
only declared mobile style variants in `widgets/mobile/` and requires their
Markdown references. Use the canonical image `widgets/mobile/example.png` for
the standard mobile view.

Stage and review each image before promoting it:

```text
make visual-docs VISUAL_IMAGE=widgets/example-horizontal.png
make visual-docs VISUAL_IMAGE=widgets/mobile/example-horizontal.png
make visual-docs-promote VISUAL_IMAGE=widgets/example-horizontal.png
make visual-docs-promote VISUAL_IMAGE=widgets/mobile/example-horizontal.png
make visual-check
```

Staging is under `testdata/visual/docs-staging/`; promotion copies only the
selected reviewed image to the matching path under `docs/images/`. Reference
both desktop and mobile variants in `docs/widgets/example.md`. Run focused
visual capture first, then the project's normal `make check` and `make validate`
gates before integration. The canonical QA screenshots in
`testdata/visual/screenshots/` are separate and need not duplicate every
style variant.

## Decoration runtime profiles

Decorations are global, so their captures use public alternate configurations
under `testdata/decorations/`, each including the unchanged canonical fixture.
Browser documentation recipes may specify `testConfig` pointing to one of
these committed files. The capture runner switches profiles through
`make test-instance-start TEST_CONFIG=...` when required; the outer managed
runner stops the final runtime on success or failure. Ordinary recipes restore
`test-instance.yml` when needed. This works for scoped and aggregate captures.

The production renderer and real configuration are used; no decoration HTML
is injected for screenshots. Captures require all footer artwork to load.
Use viewport page captures (`fullPage: false`) to show fixed edge lights:

    make visual-docs VISUAL_IMAGE=pages/decorations-halloween.png
    make visual-docs-promote VISUAL_IMAGE=pages/decorations-halloween.png

Inspect staged images before promotion. Every built-in design has a profile
and managed documentation image. Do not add decorations to widget registries.

For interactive review:

    make test-instance-start TEST_CONFIG=testdata/decorations/halloween.yml

Open `http://127.0.0.1:18080/screenshots/docs-overview`. Stop it with
`make test-instance-stop` when finished. `make frontend-check` also exercises
the automatic profile on desktop and mobile, controlling the browser clock to
cross midnight and enter a schedule gap. It uses the normal production date
selection with no test-only runtime configuration switches.

Use `TEST_CONFIG=testdata/decorations/halloween-animated.yml` for interactive
Halloween animation review. The ordinary `halloween.yml` profile deliberately
sets `animation: false` to keep documentation captures stable. Reduced-motion
preferences suppress twinkling in either profile.

Stage all decoration images, without touching other documentation captures:

    make visual-docs VISUAL_DECORATIONS=true

After visually reviewing the staged set, promote it with:

    make visual-docs-promote VISUAL_DECORATIONS=true

`VISUAL_DECORATIONS=true` is mutually exclusive with image, page and dashboard
scope. Promotion requires every decoration image to be staged.

## Widget loading lifecycle

Run `make widget-loading-check` to exercise the delayed local fixture on desktop
and mobile. The check covers cold initial loading, static content, grouped
widgets, footer summaries, status bars, a completed provider failure, reduced
motion, and completion before SSE subscription. It uses the canonical Makefile
test runtime and stops that runtime and its fixture server on exit. No production
configuration or external provider is used.

The widget loading check also holds the calculator module pending while asserting
that the page is visible, group tabs and the converter work, and live results arrive.
One case rejects that module to verify failure isolation.

## Configuration editor review gallery

`make config-editor-check` is the fast editor browser gate. It runs the
deterministic fixture on desktop and mobile and checks the existing writable
and read-only workflows. Keep those assertions in that target. Use
`make config-editor-gallery` for a larger review run. It uses the same
runner, applies the same workflow assertions and adds a registry-derived
fixture, viewport captures, and machine-readable evidence. Run these targets
sequentially because they own the same local fixture port.

The gallery target requires Go, Node, Playwright, and the Chromium binary used
by the existing browser suite. Set `GLANCE_VISUAL_CHROME` if necessary. Set
`GLANCE_EDITOR_GALLERY` to choose a new output directory. By default output
lands in the ignored `testdata/visual/screenshots/editor-review` directory.
The runner refuses to overwrite a previous gallery. Open its `index.html`
locally. The gallery can be split by the named section directories, with a
copy of the manifest to identify files in each section. Keep generated
reports, source exports, and screenshots out of commits.

- `properties.json` classifies the declared YAML schema. A supported property
  may still lack a writable source in a particular snapshot.
- `creation.json` compares every registered type and destination in the backend
  audit. A candidate is validated and restored in a temporary source tree.
  Required protected inputs are reported explicitly. Provider availability
  is outside this offline configuration contract.
- `manifest.json` records the source revision, fixture, viewport, theme,
  selection, screenshot files, expected captures, missing states, and
  intentional exclusions. Registry representatives use the same typed fields
  as the candidate audit. A fixture that accepted a widget but cannot render
  its editor fails the registry coverage check.
- The gallery verifies required captures and checks screenshot file paths,
  uniqueness, PNG image headers, and viewport dimensions. Long settings
  have sequential viewport images, including independently scrolling panels.
- Review the desktop dark captures across the navigation and registration
  catalogs, the narrow and tablet layouts, and the mobile light preset.
  The per-capture DOM checks flag horizontal overflow, small controls and
  unresolved ARIA references as evidence for review. They are narrower than
  Lighthouse and do not certify WCAG conformance. Use the default synthetic
  target with `make lighthouse LIGHTHOUSE_REPORT=/tmp/glance-lighthouse-review.json`
  to retain the full audit and report affected element selectors. The path must
  be unused. Remove the report after reviewing it.

For focused backend investigation, use `make config-editor-coverage
COVERAGE_FILE=/tmp/glance-properties.json` and the existing focused test
target with `TestConfigInspectorFixtureSemantics`,
`TestConfigEditorRegistryCreationAudit`, or a relevant config edit test.
The gallery covers configured widget defaults and the creation forms for
eligible unconfigured types. Page theme scenarios check the rendered dashboard
after Apply and exact restoration after removal.

New registered widget types enter the inventory and fixture generator
automatically. Extend the representative required-input builder only
when a canonical validator accepts a different documented alternative.
Add named gallery states to the scenario inventory when adding a workflow
capture. Add independent runtime or YAML assertions for new editing semantics.

Use `make test-prod-start` and `make test-prod-editor-acceptance` to exercise
production-derived structure on the host with its isolated configuration
copy. Use the configured HTTPS test endpoint and keep credentials in the
existing local environment. If a review outside the host needs a realistic
profile, build a sanitized copy of the YAML and include tree with synthetic
credentials, endpoints, templates, and local assets. Preserve directory
layout, include relationships and ordering. Review every file before
exporting the sanitized copy. Use a dedicated test configuration and
runtime. The deterministic gallery does not read production-derived inputs.
