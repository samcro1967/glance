SHELL := /bin/bash

export GIT_PAGER := cat
export PAGER := cat
export GH_PAGER := cat
export GIT_EDITOR := true
export GIT_MERGE_AUTOEDIT := no

.PHONY: parked export export-dirty help deps build goreleaser-check frontend-audit frontend-unit frontend-check validate validate-all test-instance-fixture-start test-instance-fixture-stop test-instance-start test-instance-restart test-instance-status test-instance-stop test-prod-start test-prod-restart test-prod-status test-prod-stop test-container-restart test test-race test-count test-race-count fuzz fuzz-all fmt-check diff-check staged-check docs-check check coverage vuln image-vuln status staged-diff upstream-status upstream-dev-status branch abandon park push pr-create promote-create sync-dev-create pr-view pr-runs pr-watch pr-merge post-merge image-post-merge image-runs image-watch release-runs release-retry release-watch ci-watch ci-view verify-dev verify-main release-status release-notes-preview release-check release deploy-status deploy-dev deploy pr-finish promote-finish sync-finish release-finish ship ship-nonruntime deploy-finish workflow-status visual-check visual-screenshots visual-docs visual-docs-promote visual-all visual-final lint lighthouse performance-check performance

export RELEASE_NOTES_TAG ?=
export RELEASE_NOTES_FILE ?=

COUNT ?= 10
FUZZTIME ?= 30s
COVERAGE_FILE ?= coverage.out
BASE_REF ?= origin/dev

TEST_PORT := 18080
TEST_BINARY ?= .glance-test

TEST_ENV_FILE ?= .env.test

ifneq (,$(wildcard $(TEST_ENV_FILE)))
include $(TEST_ENV_FILE)
export
endif

TEST_CONFIG ?= test-instance.yml
TEST_PID_FILE ?= .glance-test.pid
TEST_LOG ?= .glance-test.log
TEST_URL ?= http://127.0.0.1:$(TEST_PORT)
TEST_CONTAINER ?= glance-test
TEST_CONTAINER_IMAGE ?= $(DEPLOY_DEV_IMAGE)
TEST_CONTAINER_PORT ?= 18080
TEST_CONTAINER_URL ?= http://127.0.0.1:$(TEST_CONTAINER_PORT)
TEST_RUNTIME_CONTAINER ?= $(DEPLOY_CONTAINER)
TEST_PROD_IMAGE ?= glance-prod-test:local
TEST_PROD_CONTAINER ?= glance-prod-test
TEST_FRONTEND_DIAGNOSTICS ?= true
TEST_PROD_HTTPS ?= false
TEST_PROD_PROXIED ?= true
TEST_PROD_EXTRA_ENV ?= GLANCE_OIDC_CLIENT_ID GLANCE_OIDC_CLIENT_SECRET
TEST_PROD_CONFIG_APPEND_FILE ?= $(wildcard test-prod.yml)
TEST_PROD_CONFIG_DIR ?= .glance-prod-test-config
PPROF_DIR ?= .pprof
PROFILE ?= heap
PPROF_SECONDS ?= 30
PAGE ?= tech
DASHBOARD ?= admin
PERFORMANCE_USERNAME ?= performance-test
PERFORMANCE_PASSWORD ?= performance-test

CI_RUN_RETRIES ?= 12
CI_RUN_RETRY_DELAY ?= 5
CODEQL_WAIT_TIMEOUT ?= 3600
LANGUAGE ?=
export CODEQL_THREADS ?= 2
export CODEQL_RAM ?= 3072
export CODEQL_TIMEOUT ?= 3600
export CODEQL_KEEP_DATABASES ?= 0

REPO ?= samcro1967/glance
PR_WORKFLOW ?= 345456314
IMAGE_WORKFLOW ?= 344869583
RELEASE_WORKFLOW ?= 344853462
BRANCH ?= $(shell git branch --show-current 2>/dev/null)
NEW_BRANCH ?=
EXPORT_FILE ?=

DEV_BRANCH ?= dev
STABLE_BRANCH ?= main
PR_BASE ?= $(DEV_BRANCH)

FORK_RELEASE_ID ?= samcro1967
FORK_RELEASE_WIDTH ?= 3
GORELEASER_VERSION ?= v2.18.1
GOLANGCI_LINT_VERSION ?= v2.14.0
GOLANGCI_LINT_MODE ?= docker
LIGHTHOUSE_VERSION ?= 13.4.1
GRYPE ?= grype
GRYPE_FALLBACK ?= $(HOME)/Documents/Docker/grype/grype

DEPLOY_IMAGE ?= ghcr.io/samcro1967/glance:latest
DEPLOY_DEV_IMAGE ?= ghcr.io/samcro1967/glance:dev
DEPLOY_CONTAINER ?= glance
DEPLOY_SERVICE ?= glance
DEPLOY_DIR ?= ../docker-compose
DEPLOY_PROJECT_NAME ?= docker
DEPLOY_COMPOSE_FILE ?= docker-compose.yml
DEPLOY_URL ?= http://127.0.0.1:8092/api/healthz
DEPLOY_RETRIES ?= 6
DEPLOY_RETRY_DELAY ?= 2


# Timing emits fixed labels and status only; never prints command arguments.
define stage_timing
stage_time() { \
	local label="$$1" started="$$SECONDS" rc=0; shift; \
	printf '[$(1)] start stage=%s\n' "$$label" >&2; \
	"$$@" || rc=$$?; \
	printf '[$(1)] end stage=%s elapsed=%ss exit=%s\n' "$$label" "$$((SECONDS-started))" "$$rc" >&2; \
	return "$$rc"; \
}
endef

define shipping_timing
$(call stage_timing,ship-timing); \
ship_finish() { \
	local rc="$$1" label="$$2" cleanup_rc=0; shift 2; \
	rm -f -- "$$@" || cleanup_rc=$$?; \
	if [ "$$rc" -eq 0 ]; then rc="$$cleanup_rc"; fi; \
	printf '[ship-timing] total workflow=%s elapsed=%ss exit=%s\n' "$$label" "$$((SECONDS-ship_started))" "$$rc" >&2; \
	exit "$$rc"; \
}
endef

# Timing is Make-only; never export timing helpers into the test environment.
define validation_stage
$(if $(filter 1,$(VALIDATION_TIMING)),$(call stage_timing,validate-timing); stage_time "$(1)",)
endef
unexport VALIDATION_TIMING stage_timing shipping_timing validation_stage go_coverage

define deploy_http_ready
echo "=== HTTP CHECK ==="; \
http_ok=0; \
for i in $$(seq 1 "$(DEPLOY_RETRIES)"); do \
	if code="$$(curl -sS --max-time 10 -o /dev/null -w '%{http_code}' "$(DEPLOY_URL)" 2>/dev/null)" && [ "$$code" = "200" ]; then \
		echo "Glance HTTP: $$code"; \
		http_ok=1; \
		break; \
	fi; \
	echo "Glance HTTP: $${code:-not ready}; retrying..."; \
	sleep "$(DEPLOY_RETRY_DELAY)"; \
done
endef

help:
	@echo "GLANCE FORK WORKFLOW"
	@echo
	@echo "HIGH-LEVEL WORKFLOWS -- START HERE:"
	@echo "  make branch NEW_BRANCH=feature/name"
	@echo "                                Start feature work from local dev; parked commits are included"
	@echo "  make abandon                  Discard an uncommitted feature branch and return to clean local dev"
	@echo "                                Refuses branches containing feature-only commits"
	@echo "  make park                     Return committed feature work to local dev without pushing"
	@echo "  make parked                   Show commits parked locally on dev and their change summary"
	@echo "  make ship TITLE='Description' RELEASE_NOTES_FILE=file [BODY_FILE=file]"
	@echo "                                Ship all parked local dev commits through PR -> main -> release"
	@echo "                                -> production -> main/dev sync -> final verification"
	@echo "                                Stops development/test runtimes before and after shipping"
	@echo "                                BODY_FILE is consumed and removed only after full success"
	@echo "  make ship-nonruntime TITLE='Description' [BODY_FILE=file]"
	@echo "                                Complete guarded non-runtime workflow; no release or deployment"
	@echo "  make workflow-status          Show repository, release, CI, image, and deployment state"
	@echo "  make export [EXPORT_FILE=path] Export clean committed HEAD as a source ZIP"
	@echo "  make export-dirty [EXPORT_FILE=path] Export current working tree as a source ZIP"
	@echo
	@echo "NORMAL ORDER:"
	@echo "  1. make branch NEW_BRANCH=feature/name"
	@echo "  2. edit, validate, stage, and commit"
	@echo "     make abandon               Before committing, discard failed/abandoned feature work"
	@echo "  3. make park                  Accumulate committed work locally on dev without pushing"
	@echo "  4. repeat 1-3 as needed"
	@echo "  5. make ship TITLE=...        From dev, ship all parked runtime/code changes through production"
	@echo "     make ship-nonruntime TITLE=...   Non-runtime alternative when its scope guard permits it"
	@echo
	@echo "RECOVERY / RESUME STAGES -- USE WHEN A HIGH-LEVEL WORKFLOW STOPS:"
	@echo "  Run make workflow-status first, then resume at the failed/incomplete stage."
	@echo "  make pr-finish [PR=55]        feature -> dev: auto-resolve PR, CI, merge, cleanup, conditional dev image"
	@echo "  make promote-finish [PR=56]   dev -> main: auto-resolve PR, CI, merge, update/verify main"
	@echo "  make release-finish           main: create or recover, then verify formal release; no deploy"
	@echo "  make deploy-finish            released main: deploy -> sync main back to dev -> verify"
	@echo "  make sync-finish [PR=57]      main -> dev: auto-resolve PR, CI, merge, update dev, conditional dev image"
	@echo "  make workflow-status          Inspect state before choosing a recovery stage"
	@echo
	@echo "LIFECYCLE:"
	@echo "  feature -> dev PR -> PR CI -> merge -> dev image"
	@echo "  dev -> main PR -> PR CI -> merge -> formal release -> release image"
	@echo "  production deploy -> production verification"
	@echo "  main -> dev sync PR -> PR CI -> merge -> dev image -> final verification"
	@echo
	@echo "SAFEGUARDS:"
	@echo "  Composite stages fail immediately when any required command fails."
	@echo "  [ship-timing] reports stage start/end, elapsed seconds and exit status; ship prints a total."
	@echo "  ship-nonruntime refuses changes that can affect the runtime artifact."
	@echo "  PR finish targets verify feature/dev/main direction before merging."
	@echo "  PR CI watches match the exact PR head SHA, not merely the branch name."
	@echo "  Dev image verification is skipped only for a proven workflow-excluded merge diff."
	@echo "  Required dev image watches match the exact current dev SHA."
	@echo "  Feature push refuses dev/main and requires a clean worktree."
	@echo "  Branch creation permits parked local dev commits only when origin/dev is an ancestor."
	@echo "  Feature post-merge reconciles parked dev history only after verifying it reached origin/dev."
	@echo "  Release requires clean/current main containing origin/dev and upstream/main."
	@echo "  Release refuses an existing release tag and runs full make validate."
	@echo "  Deploy requires current main to have a formal release tag."
	@echo "  Deploy pulls latest and verifies its embedded version matches that tag."
	@echo "  Deploy verifies running container version, image ID, and HTTP readiness."
	@echo "  dev/main are preserved; merged feature branches are cleaned."
	@echo "  ship is the explicit end-to-end production workflow."
	@echo "  Lower-level PR/release stages never deploy production on their own."
	@echo "  Supplied ship BODY_FILE is retained on failure and removed only after full success."
	@echo
	@echo "DEVELOPMENT / TEST ENVIRONMENTS:"
	@echo "  DETERMINISTIC CURRENT-SOURCE TEST:"
	@echo "    make test-instance-start      Build current source as a local binary"
	@echo "                                  Config: test-instance.yml (tracked/public/deterministic)"
	@echo "                                  Use for normal development, frontend regression,"
	@echo "                                  visual QA, widgets, layouts, themes, and screenshots"
	@echo "    make test-instance-restart    Cleanly replace the deterministic current-source runtime"
	@echo "    make test-instance-status     Show deterministic test instance + fixture status"
	@echo "    make test-instance-stop       Stop it and remove generated runtime artifacts"
	@echo
	@echo "  PRODUCTION-RUNTIME CURRENT-SOURCE TEST:"
	@echo "    make test-prod-start          Build current source into an isolated local container"
	@echo "                                  Runtime reference: production container $(DEPLOY_CONTAINER)"
	@echo "                                  Config: private production copy + optional test-prod.yml"
	@echo "                                  test-prod.yml is ignored/private and MUST NOT be committed"
	@echo "                                  Production container/config are NEVER modified or replaced"
	@echo "                                  Use for production-representative browser behavior,"
	@echo "                                  OIDC, analytics, resource proxy, production assets/env,"
	@echo "                                  networks, read-only assets, live reload, diagnostics, and profiling"
	@echo "                                  OIDC test credentials are loaded from .env.test;"
	@echo "                                  Resource-proxy test origins are loaded from .env.test"
	@echo "                                  Frontend diagnostics and proxy awareness default to enabled"
	@echo "                                  TEST_PROD_EXTRA_ENV='VAR1 VAR2' forwards additional env"
	@echo "    make test-prod-config-refresh Refresh includes and atomically publish the prepared test config"
	@echo "                                  Use after changing the local overlay while running"
	@echo "    make test-prod-restart        Cleanly replace the production-runtime current-source test"
	@echo "    make test-prod-status         Show isolated production-runtime container status"
	@echo "    make test-prod-stop           Remove isolated container, image, and generated config"
	@echo "    make test-prod-editor-acceptance   Exercise the running isolated test editor through its HTTPS route"
	@echo
	@echo "  PUBLISHED DEV-IMAGE TEST:"
	@echo "    make test-container-start     Pull and run the published $(DEPLOY_DEV_IMAGE) artifact"
	@echo "                                  NOT current local source; use to validate published dev"
	@echo "    make test-container-restart   Cleanly replace the published dev-image test runtime"
	@echo "    make test-container-status    Show published-image test container status"
	@echo "    make test-container-stop      Remove published-image test container"
	@echo
	@echo "  TESTING RULES:"
	@echo "    test-instance = deterministic current source"
	@echo "    test-prod     = current source + production runtime/integrations"
	@echo "    test-container= published dev artifact"
	@echo "    Explicit *-start and *-restart targets first clean all mutually exclusive test runtimes"
	@echo "    Explicit starts remain running for interactive work until stopped or restarted"
	@echo "    Orchestrated browser/visual/performance workflows stop temporary runtimes on success or failure"
	@echo "    Use these Makefile runtimes instead of manually recreating them with Go/Docker"
	@echo "    test-prod.yml is local/ignored and must never be committed"
	@echo "    make test-all-stop            Stop/clean every Makefile-managed test runtime"
	@echo
	@echo "  ENGINEERING DIAGNOSTICS:"
	@echo "    make benchmark                Run Go benchmarks with allocation statistics"
	@echo "    make performance-check        Validate required performance observability surfaces"
	@echo "    make performance              Run repeatable local performance evidence"
	@echo "    make frontend-diagnostic COMMAND=performance-snapshot"
	@echo "                                  Trigger browser diagnostics in diagnostics-enabled test-prod"
	@echo "                                  Commands: performance-snapshot long-task-capture runtime-state"
	@echo "    make pprof-capture PROFILE=heap [PPROF_SECONDS=30]"
	@echo "                                  Capture a profile from diagnostics-enabled test-prod"
	@echo "    make pprof-summary PROFILE=heap"
	@echo "                                  Show top entries from the newest captured profile"
	@echo
	@echo "VISUAL QA / DOCUMENTATION:"
	@echo "  make visual-check             Validate visual QA and documentation contracts"
	@echo "  make lighthouse              Run informational Lighthouse analysis"
	@echo "  make visual-screenshots [VISUAL_WIDGET=name] [VISUAL_DASHBOARD=name] [VISUAL_PAGE=name] [VIEWPORT=desktop|mobile]"
	@echo "                                Capture canonical QA pages and widgets in the selected scope"
	@echo "                                Widget/page/dashboard scopes are mutually exclusive; mobile widget captures use full viewport"
	@echo "  make visual-docs [VISUAL_DECORATIONS=true] [VISUAL_IMAGE=file] [VISUAL_DASHBOARD=name] [VISUAL_PAGE=name]"
	@echo "                                Stage selected documentation screenshots for review"
	@echo "                                NEVER modifies docs/images"
	@echo "  make visual-docs-promote [VISUAL_DECORATIONS=true] [VISUAL_IMAGE=file] [VISUAL_DASHBOARD=name] [VISUAL_PAGE=name]"
	@echo "                                Promote selected approved staged images into docs/images"
	@echo "  make visual-all               Capture QA + stage documentation screenshots"
	@echo "                                NEVER promotes documentation images"
	@echo
	@echo "TESTING / VALIDATION:"
	@echo "  make test                     Go tests"
	@echo "  make test-focused TEST_RUN=pattern [TEST_PACKAGE=package]"
	@echo "                                Run focused Go tests; TEST_PACKAGE defaults to ./..."
	@echo "  make test-race                Go tests with race detector"
	@echo "  make race-evidence-status     Verify existing local race evidence without running tests"
	@echo "  make test-count COUNT=10      Repeated Go tests"
	@echo "  make test-race-count COUNT=10 Repeated race tests"
	@echo "  make fuzz FUZZ=FuzzName [FUZZTIME=30s] [FUZZ_PACKAGE=package]"
	@echo "                                Run one Go fuzz target; package defaults to ./internal/glance"
	@echo "  make fuzz-all [FUZZTIME=30s] Run all maintained Go fuzz targets sequentially"
	@echo "  make coverage                 Run ordinary Go tests with coverage and report results"
	@echo "  make vuln                     Scan Go source/dependencies and standard library with govulncheck"
	@echo "  make image-vuln [IMAGE=image] Grype fixable container findings; production default; informational only"
	@echo "  make fmt-check                Verify changed Go files are formatted"
	@echo "  make diff-check               Working-tree whitespace validation"
	@echo "  make staged-check             Staged whitespace validation"
	@echo "  make docs-check               Validate documentation contracts"
	@echo "  make frontend-audit           Audit frontend architecture contracts"
	@echo "  make frontend-unit            Run targeted frontend JavaScript unit tests"
	@echo "  make frontend-check           Run frontend regression checks"
	@echo "  make todo-navigation-check    Verify To-do persistence during navigation"
	@echo "  make login-return-check       Verify login destination preservation in Chromium"
	@echo "  make widget-loading-check     Check cold widget loading and late SSE delivery"
	@echo "  make config-editor-check      Verify configuration editing in desktop and mobile browsers"
	@echo "  make config-editor-origins-check  Verify approved HTTP and HTTPS editor origins"
	@echo "  make config-editor-registry-check  Exercise the generated widget creation registry in Chromium"
	@echo "  make config-editor-gallery    Capture and verify a deterministic editor review gallery"
	@echo "  make config-editor-ux-check   Qualify nested layout, draft history and contextual editing"
	@echo "  make config-editor-coverage   Generate the configuration editor property inventory as JSON"
	@echo "  make config-editor-docker-check  Qualify isolated Docker binds with GLANCE_EDITOR_CADDY_IMAGE"
	@echo "  make frontend-coverage        Run frontend regression with JavaScript execution coverage"
	@echo "  make check                    Tests + race + build + format + whitespace + docs + lint + frontend audit"
	@echo "  check-pr-common is CI-internal; local check/validate always run the race suite."
	@echo "  make lint                     Run correctness-oriented Go static analysis"
	@echo "  make validate                 Full release gate including four-language local CodeQL"
	@echo "  Formal release validation may reuse recent exact-tree local race evidence; all other checks still run."
	@echo "  make codeql-install           Install the pinned official CodeQL bundle"
	@echo "  make codeql-status            Show the bundle, query packs, prerequisites and analysis settings"
	@echo "  make codeql [LANGUAGE=go]     Analyze all languages or one of go, javascript-typescript, python, actions"
	@echo "  make codeql-check             Run local CodeQL tooling tests without the scanner"
	@echo "  make codeql-clean             Remove this worktree's local analysis artifacts"
	@echo "  make validate-all             Full validation with per-stage timings, Go/frontend coverage, benchmarks, Lighthouse, and observability checks"
	@echo "  make goreleaser-check         Validate formal-release configuration"
	@echo
	@echo "REPOSITORY:"
	@echo "  make status                   Branch, HEAD, worktree"
	@echo "  make staged-diff              Staged summary and diff"
	@echo "  make upstream-status          dev/main vs origin/upstream"
	@echo "  make upstream-dev-status      Upstream dev patches requiring review"
	@echo "  make verify-dev               Refresh origin and inspect dev"
	@echo "  make verify-main              Refresh origin/upstream and inspect main"
	@echo "  make branch NEW_BRANCH=name   Create feature branch; clean dev may include parked commits"
	@echo "  make abandon                  Discard uncommitted feature work and return to clean local dev"
	@echo "  make park                     Park committed feature work on local dev; NEVER pushes"
	@echo "  make push                     Push clean feature branch; refuses dev/main"
	@echo "  make patch PATCH=file         Validate and apply a patch to the working tree"
	@echo "                                Runs git apply --check and deletes the patch afterward"
	@echo
	@echo "  REPOSITORY WORKFLOW BOUNDARY:"
	@echo "    Make owns guarded branch/workflow transitions, validation, test runtimes, PRs, releases, and deployment."
	@echo "    Ordinary working-tree Git operations intentionally remain direct Git commands."
	@echo "    No generic make add, make commit, make diff, or make restore targets exist."
	@echo "    Use git diff for ordinary diff review, git add for staging, and git commit for commits."
	@echo "    Use make staged-diff for the maintained staged-change review."
	@echo
	@echo "PULL REQUESTS:"
	@echo "  make pr-create TITLE=... BODY_FILE=file"
	@echo "                                Create feature -> dev PR"
	@echo "  make promote-create TITLE=... BODY_FILE=file"
	@echo "                                Create dev -> main promotion PR"
	@echo "  make sync-dev-create TITLE=... BODY_FILE=file"
	@echo "                                Create main -> dev synchronization PR"
	@echo "  make pr-view PR=55            Show PR identity/direction/state"
	@echo "  make pr-runs [BRANCH=name]    Recent PR validation runs"
	@echo "  make pr-watch [PR=55]         Auto-resolve current PR and watch exact head SHA"
	@echo "  make pr-merge PR=55           Merge; delete feature branches only"
	@echo "  make post-merge PR=55         Update base locally and clean feature branch"
	@echo
	@echo "GITHUB ACTIONS:"
	@echo "  make image-runs               Recent dev image builds"
	@echo "  make image-watch              Watch dev image for exact current dev SHA"
	@echo "  make release-runs             Recent formal release workflows"
	@echo "  make release-retry            Retry failed release for current tagged main SHA"
	@echo "  make release-watch            Watch release for current tagged main SHA"
	@echo "  make ci-watch RUN=12345       Watch run; nonzero exit on workflow failure"
	@echo "  make ci-view RUN=12345        Show workflow result"
	@echo
	@echo "RELEASES:"
	@echo "  make release-status           Current upstream/fork release relationship"
	@echo "  make release-notes-next       List changes since the previous formal fork release"
	@echo "  make release-notes-preview [RELEASE_NOTES_TAG=tag | RELEASE_NOTES_FILE=file]"
	@echo "                                Preview published or draft announcement content"
	@echo "  make release-check RELEASE_NOTES_FILE=file   Full guarded formal-release validation"
	@echo "  make release RELEASE_NOTES_FILE=file         Validate, tag, push next formal release"
	@echo "  make release-finish [RELEASE_NOTES_FILE=file] Create or recover and verify; no deploy"
	@echo "  make release-engineering-check Test note transport, image-trigger policy, stage timing, race evidence and guarded release workflows"
	@echo "  make release-announcement-check Test announcement behavior in Chromium"
	@echo "  make project-announcement-check Test Wiki announcement behavior in Chromium"
	@echo "  make announcement-new TITLE=... Create public Wiki draft"
	@echo "  make announcement-publish SLUG=... [AUDIENCE=all] Publish completed draft"
	@echo "  make announcement-list List published notices"
	@echo "  make announcement-withdraw SLUG=... Withdraw notice"
	@echo "  make project-announcement-tooling-check Test Wiki publishing tools"
	@echo
	@echo "PRODUCTION -- EXPLICIT BOUNDARY:"
	@echo "  make deploy-status            Source/Compose/images/running production"
	@echo "  make deploy-dev               Explicit validated dev-image deployment"
	@echo "  make deploy                   Explicit formal production deployment"

deps:
	go mod download

goreleaser-check:
	@docker run --rm \
		-v "$$(pwd):/go/src/github.com/samcro1967/glance" \
		-w /go/src/github.com/samcro1967/glance \
		goreleaser/goreleaser:$(GORELEASER_VERSION) check

define go_coverage
set -euo pipefail; \
profile="$(COVERAGE_FILE)"; \
if [ -e "$$profile" ] || [ -L "$$profile" ]; then \
	echo "Refusing to overwrite existing Go coverage profile: $$profile" >&2; exit 1; \
fi; \
set -o noclobber; : > "$$profile"; set +o noclobber; \
trap 'rm -f -- "$$profile"' EXIT; \
$(call validation_stage,go-test-coverage) go test ./... -coverprofile="$$profile"; \
$(call validation_stage,go-coverage-report) go tool cover -func="$$profile"
endef

test:
	@$(if $(filter 1,$(GO_COVERAGE)),$(go_coverage),echo "go test ./..."; go test ./...)

.PHONY: test-yaml-parser
test-yaml-parser:
	$(if $(filter 1,$(VALIDATION_TIMING)),@)$(call validation_stage,yaml-parser) go test -count=1 gopkg.in/yaml.v3

# The inventory test also runs through test and test-race for every validation.
.PHONY: config-editor-coverage
config-editor-coverage:
	@GLANCE_EDITOR_COVERAGE_PATH="$(abspath $(or $(COVERAGE_FILE),config-editor-coverage.json))" $(MAKE) --no-print-directory test-focused TEST_PACKAGE=./internal/glance TEST_RUN='^TestConfigEditorCoverageInventory$$'

test-race:
	$(if $(filter 1,$(VALIDATION_TIMING)),@)$(call validation_stage,go-race) python3 scripts/local_race_validation.py run

.PHONY: race-evidence-status
race-evidence-status:
	python3 scripts/local_race_validation.py verify

benchmark:
	$(if $(filter 1,$(VALIDATION_TIMING)),@)$(call validation_stage,go-benchmarks) go test ./... -run=^\$$ -bench=. -benchmem

test-count:
	go test ./... -count=$(COUNT)

.PHONY: test-focused
test-focused:
	@if [ -z "$(TEST_RUN)" ]; then \
		echo "TEST_RUN is required. Example: make test-focused TEST_RUN=TestWidgetName TEST_PACKAGE=./internal/glance"; \
		exit 2; \
	fi
	go test $(if $(TEST_PACKAGE),$(TEST_PACKAGE),./...) -run '$(TEST_RUN)' -count=1

test-race-count:
	go test -race ./... -count=$(COUNT)

fuzz:
	@if [ -z "$(FUZZ)" ]; then \
		echo "FUZZ is required. Example: make fuzz FUZZ=FuzzVerifySessionTokenV4"; \
		exit 2; \
	fi
	go test $(if $(FUZZ_PACKAGE),$(FUZZ_PACKAGE),./internal/glance) -run='^$$' -fuzz='^$(FUZZ)$$' -fuzztime='$(FUZZTIME)'

fuzz-all:
	$(MAKE) fuzz FUZZ=FuzzVerifySessionTokenV4 FUZZTIME='$(FUZZTIME)'
	$(MAKE) fuzz FUZZ=FuzzDecodeOIDCPrincipal FUZZTIME='$(FUZZTIME)'
	$(MAKE) fuzz FUZZ=FuzzNormalizeResourceProxyOrigin FUZZTIME='$(FUZZTIME)'
	$(MAKE) fuzz FUZZ=FuzzResourceProxyPolicyAllowsURL FUZZTIME='$(FUZZTIME)'
	$(MAKE) fuzz FUZZ=FuzzResolveRSSURL FUZZTIME='$(FUZZTIME)'
	$(MAKE) fuzz FUZZ=FuzzFindYAMLCommentStart FUZZTIME='$(FUZZTIME)'

build:
	$(if $(filter 1,$(VALIDATION_TIMING)),@)$(call validation_stage,go-build) go build ./...

fmt-check:
	@files="$$(git diff --name-only --diff-filter=ACMR $(BASE_REF)...HEAD -- '*.go'; \
		git diff --name-only --diff-filter=ACMR -- '*.go'; \
		git ls-files --others --exclude-standard -- '*.go')"; \
	files="$$(printf '%s\n' "$$files" | sort -u | sed '/^$$/d')"; \
	if [ -n "$$files" ]; then \
		unformatted="$$(printf '%s\n' "$$files" | while IFS= read -r file; do if [ -f "$$file" ]; then gofmt -l "$$file" || exit 1; fi; done)"; \
		if [ -n "$$unformatted" ]; then \
			echo "The following changed Go files require gofmt:"; \
			printf '%s\n' "$$unformatted"; \
			exit 1; \
		fi; \
	fi

diff-check:
	git diff --check

staged-check:
	git diff --cached --check

docs-check: .glance-test-prod-config-tool
	$(if $(filter 1,$(VALIDATION_TIMING)),@)$(call validation_stage,documentation) python3 scripts/check_docs.py
	$(if $(filter 1,$(VALIDATION_TIMING)),@)$(call validation_stage,documentation-tool-tests) python3 -m unittest discover -s scripts -p test_check_docs.py -v
	$(if $(filter 1,$(VALIDATION_TIMING)),@)$(call validation_stage,production-config-tool-tests) python3 -m unittest discover -s scripts -p test_prepare_test_prod_config.py -v
	@$(call validation_stage,configuration-reference) $(MAKE) --no-print-directory test-focused TEST_PACKAGE=./internal/glance TEST_RUN='^TestConfigReference'

# Only the PR workflow may select the common checks after verifying race evidence.
.PHONY: check-pr-common
check: test-yaml-parser test test-race check-pr-common

check-pr-common: test-yaml-parser test build fmt-check diff-check staged-check docs-check lint frontend-audit frontend-unit release-engineering-check project-announcement-tooling-check pr-security-check codeql-check

lint:
	@if [ "$(GOLANGCI_LINT_MODE)" = "native" ]; then \
		command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint executable not found"; exit 1; }; \
		golangci-lint version | grep -Eq "version $$(printf %s $(GOLANGCI_LINT_VERSION) | sed s/^v//)([[:space:]]|$$)" || { echo "golangci-lint version does not match $(GOLANGCI_LINT_VERSION)"; exit 1; }; \
		$(call validation_stage,go-lint) golangci-lint run ./...; \
	elif [ "$(GOLANGCI_LINT_MODE)" = "docker" ]; then \
		$(call validation_stage,go-lint) docker run --rm -v "$(CURDIR):/app" -w /app golangci/golangci-lint:$(GOLANGCI_LINT_VERSION) golangci-lint run ./...; \
	else \
		echo "Unsupported GOLANGCI_LINT_MODE: $(GOLANGCI_LINT_MODE)"; exit 2; \
	fi

.PHONY: validate-common validate-release
validate: check validate-common

validate-common: check-pr-common frontend-check visual-check vuln
	@$(call validation_stage,codeql-full) python3 scripts/local_codeql.py analyze --full
	@$(call validation_stage,config-editor-browser) $(MAKE) --no-print-directory config-editor-check
	@$(call validation_stage,config-editor-ux) $(MAKE) --no-print-directory config-editor-ux-check
	@$(call validation_stage,release-announcement-browser) $(MAKE) --no-print-directory release-announcement-check
	@$(call validation_stage,project-announcement-browser) $(MAKE) --no-print-directory project-announcement-check

# Only the guarded release-check target uses this decision; ordinary validation
# always performs race testing and can record fresh local evidence.
validate-release:
	@set -euo pipefail; \
	if timeout 90s python3 scripts/local_race_validation.py verify; then \
		$(MAKE) validate-common; \
	else \
		$(MAKE) validate; \
	fi

.PHONY: release-engineering-check release-announcement-check project-announcement-check
.PHONY: announcement-new announcement-publish announcement-list announcement-withdraw project-announcement-tooling-check
announcement-new announcement-publish announcement-list announcement-withdraw: override export TITLE := $(value TITLE)
announcement-new announcement-publish announcement-list announcement-withdraw: override export SLUG := $(value SLUG)
announcement-new announcement-publish announcement-list announcement-withdraw: override export AUDIENCE := $(if $(filter undefined,$(origin AUDIENCE)),all,$(value AUDIENCE))
announcement-new announcement-publish announcement-list announcement-withdraw:
	@python3 scripts/project_announcements.py $(@:announcement-%=%)

project-announcement-tooling-check:
	@$(call validation_stage,project-announcement-tooling) python3 -m unittest discover -s scripts -p test_project_announcements.py -v

.PHONY: codeql-install codeql-status codeql codeql-check codeql-clean
codeql-install codeql-status codeql-clean:
	@python3 scripts/local_codeql.py $(@:codeql-%=%)

codeql: override export GLANCE_CODEQL_LANGUAGE := $(if $(filter environment,$(origin LANGUAGE)),,$(value LANGUAGE))
codeql:
	@python3 scripts/local_codeql.py analyze

codeql-check:
	@$(call validation_stage,codeql-tooling-tests) python3 -m unittest discover -s scripts -p test_local_codeql.py -v

.PHONY: pr-security-check
pr-security-check:
	@$(call validation_stage,pr-security-tests) python3 -m unittest discover -s scripts -p test_pr_security.py -v

release-engineering-check:
	@$(call validation_stage,release-workflow-tests) python3 -m unittest discover -s scripts -p test_release_notes.py -v
	@$(call validation_stage,dev-image-policy-tests) python3 -m unittest discover -s scripts -p test_dev_image_policy.py -v
	@$(call validation_stage,pr-race-reuse-tests) python3 -m unittest discover -s scripts -p test_pr_race_reuse.py -v
	@$(call validation_stage,local-race-evidence-tests) python3 -m unittest discover -s scripts -p test_local_race_validation.py -v
	@$(call validation_stage,frontend-validation-tests) python3 -m unittest discover -s scripts -p test_frontend_validation.py -v
	@$(call validation_stage,go-validation-tests) python3 -m unittest discover -s scripts -p test_go_validation.py -v

release-announcement-check:
	@GLANCE_RELEASE_ANNOUNCEMENT_BROWSER=1 $(MAKE) --no-print-directory test-focused TEST_PACKAGE=./internal/glance TEST_RUN='^TestReleaseAnnouncementBrowser$$'

project-announcement-check:
	@GLANCE_PROJECT_ANNOUNCEMENT_BROWSER=1 $(MAKE) --no-print-directory test-focused TEST_PACKAGE=./internal/glance TEST_RUN='^TestProjectAnnouncementBrowser$$'

# Make-only switch; do not change Go race-test environment identity.
unexport FRONTEND_COVERAGE GO_COVERAGE
validate-all: override FRONTEND_COVERAGE := 1
validate-all: override GO_COVERAGE := 1
validate-all: override VALIDATION_TIMING := 1
validate-all: validate benchmark lighthouse performance-check

performance-check:
	$(if $(filter 1,$(VALIDATION_TIMING)),@)$(call validation_stage,performance-observability) python3 scripts/check_performance_observability.py

performance: performance-check benchmark lighthouse performance-runtime
	@echo
	@echo "Automated performance analysis complete."
	@echo "Runtime/provider/browser measurements are informational and are not pass/fail thresholds."



lighthouse:
	@set -euo pipefail; \
	url="$(LIGHTHOUSE_URL)"; \
	report="$(LIGHTHOUSE_REPORT)"; \
	managed=0; \
	temporary=0; \
	if [ -z "$$report" ]; then \
		report="$$(mktemp /tmp/glance-lighthouse.XXXXXX.json)"; \
		temporary=1; \
	elif [ -e "$$report" ]; then \
		echo "Refusing to overwrite Lighthouse report: $$report"; \
		exit 2; \
	fi; \
	cleanup() { \
		if [ "$$managed" -eq 1 ]; then $(MAKE) --no-print-directory test-instance-stop >/dev/null 2>&1 || true; fi; \
		if [ "$$temporary" -eq 1 ]; then rm -f "$$report"; fi; \
	}; \
	trap cleanup EXIT; \
	if [ -z "$$url" ]; then \
		$(MAKE) --no-print-directory test-instance-stop >/dev/null; \
		managed=1; \
		$(call validation_stage,lighthouse-runtime-start) $(MAKE) --no-print-directory test-instance-start; \
		url="$(TEST_URL)"; \
	fi; \
	echo "=== LIGHTHOUSE TARGET ==="; \
	echo "$$url"; \
	$(call validation_stage,lighthouse-scan) env CHROME_PATH="$${GLANCE_VISUAL_CHROME:-/usr/bin/google-chrome}" npx --yes lighthouse@$(LIGHTHOUSE_VERSION) "$$url" --chrome-flags="--headless --no-sandbox" --output=json --output-path="$$report" --quiet; \
	$(call validation_stage,lighthouse-report) node scripts/report_lighthouse.js "$$report"; \
	if [ "$$temporary" -eq 0 ]; then echo "Lighthouse JSON: $$report"; fi

coverage:
	@$(go_coverage)

vuln:
	$(if $(filter 1,$(VALIDATION_TIMING)),@)$(call validation_stage,go-vulnerability-scan) govulncheck ./...

image-vuln:
	@image="$(or $(IMAGE),$(DEPLOY_IMAGE))"; grype="$(GRYPE)"; if [ -z "$$image" ]; then echo "IMAGE is required. Example: make image-vuln IMAGE=$(DEPLOY_DEV_IMAGE)"; exit 2; fi; if ! command -v "$$grype" >/dev/null 2>&1; then if [ -x "$(GRYPE_FALLBACK)" ]; then grype="$(GRYPE_FALLBACK)"; else echo "WARNING: CONTAINER VULNERABILITY SCAN UNAVAILABLE"; echo "Image: $$image"; echo "Grype executable was not found. Pipeline will continue without container vulnerability visibility."; exit 0; fi; fi; echo "=== CONTAINER VULNERABILITY SCAN ==="; echo "Image: $$image"; case "$$image" in *@sha256:*) echo "Immutable image digest supplied; skipping tag refresh." ;; */*:*) echo "=== REFRESH PUBLISHED IMAGE ==="; if ! docker pull "$$image"; then echo "WARNING: CONTAINER IMAGE REFRESH FAILED"; echo "Image: $$image"; echo "Refusing to scan a potentially stale local image."; echo "Pipeline will continue without container vulnerability visibility."; exit 0; fi ;; *) echo "Local image reference; skipping registry refresh." ;; esac; "$$grype" version || true; echo; if ! "$$grype" "$$image" --only-fixed; then echo; echo "WARNING: CONTAINER VULNERABILITY SCAN FAILED"; echo "Image: $$image"; echo "Security visibility is unavailable for this artifact. Pipeline will continue."; fi; echo; echo "Container vulnerability findings are informational. Pipeline will continue."

export:
	@set -euo pipefail; \
	if [ -n "$$(git status --porcelain)" ]; then echo "Export requires a clean working tree."; git status --short; exit 1; fi; \
	sha=$$(git rev-parse --short HEAD); \
	name=glance-source-$$sha; \
	file="$(EXPORT_FILE)"; \
	if [ -z "$$file" ]; then file="$$name.zip"; fi; \
	if [ -e "$$file" ]; then echo "Refusing to overwrite existing archive: $$file"; exit 1; fi; \
	git archive --format=zip --prefix="$$name/" --output="$$file" HEAD; \
	echo "Exported HEAD $$sha to $$file"

export-dirty:
	@set -euo pipefail; \
	sha=$$(git rev-parse --short HEAD); \
	stamp=$$(date +%Y%m%d-%H%M%S); \
	name=glance-source-$$sha-dirty-$$stamp; \
	file="$(EXPORT_FILE)"; \
	if [ -z "$$file" ]; then file="$$name.zip"; fi; \
	python3 scripts/export-dirty.py "$$file" "$$name"

status:
	@echo "=== BRANCH ==="
	@git branch --show-current
	@echo
	@echo "=== LATEST COMMIT ==="
	@git log -1 --oneline --decorate
	@echo
	@echo "=== STATUS ==="
	@git status --short

staged-diff:
	@echo "=== STAGED STAT ==="
	@git diff --cached --stat
	@echo
	@echo "=== STAGED DIFF ==="
	@git diff --cached

.PHONY: patch
patch:
	@if [ -z "$(PATCH)" ]; then \
		echo "PATCH is required. Example: make patch PATCH=/tmp/glance.patch"; \
		exit 2; \
	fi
	@test -f "$(PATCH)" || { echo "Patch file not found: $(PATCH)"; exit 2; }
	@trap 'rm -f -- "$(PATCH)"' EXIT; \
		echo "=== VALIDATE PATCH ==="; \
		git apply --check "$(PATCH)" && \
		echo && \
		echo "=== APPLY PATCH ===" && \
		git apply "$(PATCH)" && \
		echo && \
		echo "Patch applied successfully."

upstream-status:
	@echo "=== REFRESH ORIGIN ==="
	@git fetch origin --prune
	@echo
	@echo "=== REFRESH UPSTREAM ==="
	@git fetch upstream --prune
	@echo
	@echo "=== DEV VS ORIGIN ==="
	@git rev-list --left-right --count origin/$(DEV_BRANCH)...$(DEV_BRANCH)
	@echo
	@echo "=== MAIN VS ORIGIN ==="
	@git rev-list --left-right --count origin/$(STABLE_BRANCH)...$(STABLE_BRANCH)
	@echo
	@echo "=== DEV VS MAIN ==="
	@git rev-list --left-right --count $(STABLE_BRANCH)...$(DEV_BRANCH)
	@echo
	@echo "=== MAIN VS UPSTREAM ==="
	@git rev-list --left-right --count upstream/main...$(STABLE_BRANCH)

upstream-dev-status:
	@echo "=== REFRESH UPSTREAM ==="
	@git fetch upstream --prune
	@echo
	@echo "=== FORK DEV VS UPSTREAM DEV ==="
	@git rev-list --left-right --count upstream/$(DEV_BRANCH)...$(DEV_BRANCH)
	@echo
	@echo "=== UPSTREAM DEV PATCH STATUS ==="
	@set -euo pipefail; \
	total=$$(git rev-list --count $(DEV_BRANCH)..upstream/$(DEV_BRANCH)); \
	incorporated=$$(git cherry $(DEV_BRANCH) upstream/$(DEV_BRANCH) | grep -c "^- " || true); \
	actionable=$$(git cherry $(DEV_BRANCH) upstream/$(DEV_BRANCH) | grep -c "^+ " || true); \
	echo "Upstream-only commits:     $$total"; \
	echo "Already incorporated:     $$incorporated"; \
	echo "Require review:           $$actionable"; \
	echo; \
	if [ "$$actionable" -eq 0 ]; then \
		echo "STATUS: No new upstream dev patches require review."; \
	else \
		echo "=== PATCHES REQUIRING REVIEW ==="; \
		git cherry -v $(DEV_BRANCH) upstream/$(DEV_BRANCH) | grep "^+ " || true; \
	fi
	@echo
	@echo "Inspection only; upstream/$(DEV_BRANCH) is not automatically merged into fork $(DEV_BRANCH)."

branch:
	@set -euo pipefail; \
	if [ -z "$(NEW_BRANCH)" ]; then \
		echo "NEW_BRANCH is required. Example: make branch NEW_BRANCH=feature/example"; \
		exit 2; \
	fi; \
	current="$$(git branch --show-current)"; \
	if [ "$$current" != "$(DEV_BRANCH)" ]; then \
		echo "Branch creation requires $(DEV_BRANCH); current branch is $$current."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Branch creation requires a clean working tree."; \
		git status --short; \
		exit 1; \
	fi; \
	if git show-ref --verify --quiet "refs/heads/$(NEW_BRANCH)"; then \
		echo "Local branch $(NEW_BRANCH) already exists."; \
		exit 1; \
	fi; \
	echo "Refreshing origin..."; \
	git fetch origin --prune; \
	local_revision="$$(git rev-parse $(DEV_BRANCH))"; \
	origin_revision="$$(git rev-parse origin/$(DEV_BRANCH))"; \
	if [ "$$local_revision" = "$$origin_revision" ]; then \
		echo "Local $(DEV_BRANCH) matches origin/$(DEV_BRANCH)."; \
	elif git merge-base --is-ancestor "$$origin_revision" "$$local_revision"; then \
		parked="$$(git rev-list --count "$$origin_revision..$$local_revision")"; \
		echo "Local $(DEV_BRANCH) contains $$parked parked commit(s) not yet in origin/$(DEV_BRANCH)."; \
		echo "The new feature branch will include those parked commits."; \
	else \
		echo "Refusing branch creation: local $(DEV_BRANCH) is behind or has diverged from origin/$(DEV_BRANCH)."; \
		echo "Local:  $$local_revision"; \
		echo "Origin: $$origin_revision"; \
		exit 1; \
	fi; \
	echo "Creating branch $(NEW_BRANCH) from $$local_revision..."; \
	git switch -c "$(NEW_BRANCH)"

abandon:
	@set -euo pipefail; \
	feature="$$(git branch --show-current)"; \
	if [ -z "$$feature" ]; then \
		echo "Unable to determine current branch."; \
		exit 1; \
	fi; \
	if [ "$$feature" = "$(DEV_BRANCH)" ] || [ "$$feature" = "$(STABLE_BRANCH)" ]; then \
		echo "Abandon requires a feature branch; current branch is $$feature."; \
		exit 1; \
	fi; \
	feature_commits="$$(git rev-list --count $(DEV_BRANCH)..HEAD)"; \
	if [ "$$feature_commits" -ne 0 ]; then \
		echo "Refusing abandon: $$feature contains $$feature_commits feature-only commit(s)."; \
		echo "This target only discards uncommitted feature work."; \
		echo "Review or preserve committed work before removing the branch."; \
		exit 1; \
	fi; \
	echo "Discarding tracked and untracked work on $$feature..."; \
	git reset --hard HEAD; \
	git clean -fd; \
	echo "Returning to $(DEV_BRANCH)..."; \
	git switch $(DEV_BRANCH); \
	git branch -D "$$feature"; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Abandon completed, but $(DEV_BRANCH) is not clean:"; \
		git status --short; \
		exit 1; \
	fi; \
	echo "Feature $$feature discarded; $(DEV_BRANCH) is clean."

parked:
	@set -euo pipefail; \
	local_ref="$(DEV_BRANCH)"; \
	remote_ref="origin/$(DEV_BRANCH)"; \
	git rev-parse --verify "$$local_ref^{commit}" >/dev/null; \
	git rev-parse --verify "$$remote_ref^{commit}" >/dev/null; \
	echo "=== LOCAL PARKED COMMITS ($$local_ref vs $$remote_ref) ==="; \
	if ! git merge-base --is-ancestor "$$remote_ref" "$$local_ref"; then \
		echo "Cannot report parked commits: local $$local_ref is behind or has diverged from $$remote_ref."; \
		echo "Reconcile branch history before relying on this comparison."; \
		exit 1; \
	fi; \
	count="$$(git rev-list --count "$$remote_ref..$$local_ref")"; \
	echo "$$count unpublished commit(s)"; \
	if [ "$$count" -eq 0 ]; then \
		echo "Nothing parked locally."; \
	else \
		echo; \
		git --no-pager log --oneline "$$remote_ref..$$local_ref"; \
		echo; \
		echo "=== PARKED CHANGE SUMMARY ==="; \
		git --no-pager diff --stat "$$remote_ref..$$local_ref"; \
	fi

park:
	@set -euo pipefail; \
	feature="$$(git branch --show-current)"; \
	if [ -z "$$feature" ]; then \
		echo "Unable to determine current branch."; \
		exit 1; \
	fi; \
	if [ "$$feature" = "$(DEV_BRANCH)" ] || [ "$$feature" = "$(STABLE_BRANCH)" ]; then \
		echo "Parking requires a feature branch; current branch is $$feature."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Parking requires a clean working tree with the feature already committed."; \
		git status --short; \
		exit 1; \
	fi; \
	echo "Refreshing origin..."; \
	git fetch origin --prune; \
	dev_revision="$$(git rev-parse $(DEV_BRANCH))"; \
	origin_revision="$$(git rev-parse origin/$(DEV_BRANCH))"; \
	feature_revision="$$(git rev-parse HEAD)"; \
	if ! git merge-base --is-ancestor "$$origin_revision" "$$dev_revision"; then \
		echo "Refusing park: local $(DEV_BRANCH) is behind or has diverged from origin/$(DEV_BRANCH)."; \
		echo "Dev:    $$dev_revision"; \
		echo "Origin: $$origin_revision"; \
		exit 1; \
	fi; \
	if ! git merge-base --is-ancestor "$$dev_revision" "$$feature_revision"; then \
		echo "Refusing park: feature does not contain the complete local $(DEV_BRANCH) history."; \
		echo "Dev:     $$dev_revision"; \
		echo "Feature: $$feature_revision"; \
		exit 1; \
	fi; \
	if [ "$$dev_revision" = "$$feature_revision" ]; then \
		echo "Refusing park: feature contains no committed work beyond local $(DEV_BRANCH)."; \
		exit 1; \
	fi; \
	commits="$$(git rev-list --count "$$dev_revision..$$feature_revision")"; \
	echo "Parking $$commits feature commit(s) from $$feature onto local $(DEV_BRANCH)..."; \
	git switch "$(DEV_BRANCH)"; \
	git merge --ff-only "$$feature"; \
	git branch -d "$$feature"; \
	parked="$$(git rev-list --count "$$origin_revision..$(DEV_BRANCH)")"; \
	echo "Local $(DEV_BRANCH) now contains $$parked parked commit(s) not yet in origin/$(DEV_BRANCH)."; \
	echo "No remote branches were changed."

push:
	@set -euo pipefail; \
	$(shipping_timing); \
	branch="$$(git branch --show-current)"; \
	if [ -z "$$branch" ]; then \
		echo "Unable to determine current branch."; \
		exit 1; \
	fi; \
	if [ "$$branch" = "$(DEV_BRANCH)" ] || [ "$$branch" = "$(STABLE_BRANCH)" ]; then \
		echo "Refusing to push protected branch $$branch with this target."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Push requires a clean working tree."; \
		git status --short; \
		exit 1; \
	fi; \
	revision="$$(git rev-parse HEAD)"; \
	stage_time "push-local-codeql" python3 scripts/local_codeql.py analyze --revision "$$revision"; \
	if [ "$$(git branch --show-current)" != "$$branch" ] || [ "$$(git rev-parse HEAD)" != "$$revision" ] || [ -n "$$(git status --porcelain)" ]; then \
		echo "Push candidate changed during local CodeQL analysis."; \
		exit 1; \
	fi; \
	echo "Pushing $$branch at $$revision to origin..."; \
	git push origin "$$revision:refs/heads/$$branch"; \
	git branch --set-upstream-to="origin/$$branch" "$$branch"

pr-create:
	@set -euo pipefail; \
	$(shipping_timing); \
	if [ -z "$(TITLE)" ]; then \
		echo "TITLE is required. Example: make pr-create TITLE='Add feature' BODY_FILE=/tmp/pr-body.md"; \
		exit 2; \
	fi; \
	if [ -z "$(BODY_FILE)" ]; then \
		echo "BODY_FILE is required. Example: make pr-create TITLE='Add feature' BODY_FILE=/tmp/pr-body.md"; \
		exit 2; \
	fi; \
	if [ ! -f "$(BODY_FILE)" ]; then \
		echo "BODY_FILE does not exist: $(BODY_FILE)"; \
		exit 1; \
	fi; \
	branch="$$(git branch --show-current)"; \
	if [ -z "$$branch" ]; then \
		echo "Unable to determine current branch."; \
		exit 1; \
	fi; \
	if [ "$$branch" = "$(DEV_BRANCH)" ]; then \
		echo "Refusing normal PR creation from $(DEV_BRANCH). Use make promote-create for $(DEV_BRANCH) to $(STABLE_BRANCH)."; \
		exit 1; \
	fi; \
	if [ "$$branch" = "$(STABLE_BRANCH)" ]; then \
		echo "Refusing to create a pull request from $(STABLE_BRANCH)."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "PR creation requires a clean working tree."; \
		git status --short; \
		exit 1; \
	fi; \
	if ! git rev-parse --verify --quiet "@{upstream}" >/dev/null; then \
		echo "Current branch has no upstream. Run make push first."; \
		exit 1; \
	fi; \
	upstream="$$(git rev-parse --abbrev-ref '@{upstream}')"; \
	if [ "$$upstream" != "origin/$$branch" ]; then \
		echo "Current branch does not track origin/$$branch."; \
		echo "Tracking: $$upstream"; \
		exit 1; \
	fi; \
	local_revision="$$(git rev-parse HEAD)"; \
	remote_revision="$$(git ls-remote --exit-code origin "refs/heads/$$branch" | cut -f1)"; \
	if [ "$$local_revision" != "$$remote_revision" ]; then \
		echo "Current branch does not match its remote."; \
		echo "Local:  $$local_revision"; \
		echo "Remote: $$remote_revision"; \
		echo "Run make push first."; \
		exit 1; \
	fi; \
	stage_time "pr-create-local-codeql" python3 scripts/local_codeql.py analyze --revision "$$local_revision"; \
	if [ "$$(git branch --show-current)" != "$$branch" ] || [ "$$(git rev-parse HEAD)" != "$$local_revision" ] || [ -n "$$(git status --porcelain)" ] || \
		[ "$$(git ls-remote --exit-code origin "refs/heads/$$branch" | cut -f1)" != "$$local_revision" ]; then \
		echo "PR candidate changed during local CodeQL analysis."; \
		exit 1; \
	fi; \
	echo "Creating PR from $$branch to $(PR_BASE)..."; \
	gh pr create \
		--repo "$(REPO)" \
		--base "$(PR_BASE)" \
		--head "$$branch" \
		--title "$(TITLE)" \
		--body-file "$(BODY_FILE)"

promote-create:
	@set -euo pipefail; \
	if [ -z "$(TITLE)" ]; then \
		echo "TITLE is required. Example: make promote-create TITLE='Promote dev to main' BODY_FILE=/tmp/pr-body.md"; \
		exit 2; \
	fi; \
	if [ -z "$(BODY_FILE)" ]; then \
		echo "BODY_FILE is required. Example: make promote-create TITLE='Promote dev to main' BODY_FILE=/tmp/pr-body.md"; \
		exit 2; \
	fi; \
	if [ ! -f "$(BODY_FILE)" ]; then \
		echo "BODY_FILE does not exist: $(BODY_FILE)"; \
		exit 1; \
	fi; \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(DEV_BRANCH)" ]; then \
		echo "Promotion requires branch $(DEV_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Promotion requires a clean working tree."; \
		git status --short; \
		exit 1; \
	fi; \
	echo "Refreshing origin..."; \
	git fetch origin --prune; \
	local_revision="$$(git rev-parse $(DEV_BRANCH))"; \
	remote_revision="$$(git rev-parse origin/$(DEV_BRANCH))"; \
	if [ "$$local_revision" != "$$remote_revision" ]; then \
		echo "Local $(DEV_BRANCH) does not match origin/$(DEV_BRANCH)."; \
		echo "Local:  $$local_revision"; \
		echo "Origin: $$remote_revision"; \
		exit 1; \
	fi; \
	if [ "$$(git rev-list --count origin/$(STABLE_BRANCH)..origin/$(DEV_BRANCH))" -eq 0 ]; then \
		echo "$(DEV_BRANCH) contains no commits to promote to $(STABLE_BRANCH)."; \
		exit 1; \
	fi; \
	echo "Creating promotion PR from $(DEV_BRANCH) to $(STABLE_BRANCH)..."; \
	gh pr create \
		--repo "$(REPO)" \
		--base "$(STABLE_BRANCH)" \
		--head "$(DEV_BRANCH)" \
		--title "$(TITLE)" \
		--body-file "$(BODY_FILE)"

sync-dev-create:
	@set -euo pipefail; \
	if [ -z "$(TITLE)" ]; then \
		echo "TITLE is required. Example: make sync-dev-create TITLE='Synchronize dev with released main' BODY_FILE=/tmp/pr-body.md"; \
		exit 2; \
	fi; \
	if [ -z "$(BODY_FILE)" ]; then \
		echo "BODY_FILE is required. Example: make sync-dev-create TITLE='Synchronize dev with released main' BODY_FILE=/tmp/pr-body.md"; \
		exit 2; \
	fi; \
	if [ ! -f "$(BODY_FILE)" ]; then \
		echo "BODY_FILE does not exist: $(BODY_FILE)"; \
		exit 1; \
	fi; \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(DEV_BRANCH)" ]; then \
		echo "Dev synchronization requires branch $(DEV_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Dev synchronization requires a clean working tree."; \
		git status --short; \
		exit 1; \
	fi; \
	echo "Refreshing origin..."; \
	git fetch origin --prune; \
	local_dev="$$(git rev-parse $(DEV_BRANCH))"; \
	origin_dev="$$(git rev-parse origin/$(DEV_BRANCH))"; \
	local_main="$$(git rev-parse $(STABLE_BRANCH))"; \
	origin_main="$$(git rev-parse origin/$(STABLE_BRANCH))"; \
	if [ "$$local_dev" != "$$origin_dev" ]; then \
		echo "Local $(DEV_BRANCH) does not match origin/$(DEV_BRANCH)."; \
		echo "Local:  $$local_dev"; \
		echo "Origin: $$origin_dev"; \
		exit 1; \
	fi; \
	if [ "$$local_main" != "$$origin_main" ]; then \
		echo "Local $(STABLE_BRANCH) does not match origin/$(STABLE_BRANCH)."; \
		echo "Local:  $$local_main"; \
		echo "Origin: $$origin_main"; \
		exit 1; \
	fi; \
	dev_ahead="$$(git rev-list --count origin/$(STABLE_BRANCH)..origin/$(DEV_BRANCH))"; \
	main_ahead="$$(git rev-list --count origin/$(DEV_BRANCH)..origin/$(STABLE_BRANCH))"; \
	if [ "$$dev_ahead" -ne 0 ]; then \
		echo "Refusing dev synchronization: $(DEV_BRANCH) contains commits not present in $(STABLE_BRANCH)."; \
		echo "Dev-only commits: $$dev_ahead"; \
		echo "Promote or otherwise reconcile $(DEV_BRANCH) before synchronizing from $(STABLE_BRANCH)."; \
		exit 1; \
	fi; \
	if [ "$$main_ahead" -eq 0 ]; then \
		echo "$(STABLE_BRANCH) contains no commits to synchronize to $(DEV_BRANCH)."; \
		exit 1; \
	fi; \
	echo "Dev revision:  $$origin_dev"; \
	echo "Main revision: $$origin_main"; \
	echo "Main ahead:    $$main_ahead"; \
	echo "Creating synchronization PR from $(STABLE_BRANCH) to $(DEV_BRANCH)..."; \
	gh pr create \
		--repo "$(REPO)" \
		--base "$(DEV_BRANCH)" \
		--head "$(STABLE_BRANCH)" \
		--title "$(TITLE)" \
		--body-file "$(BODY_FILE)"

pr-view:
	@if [ -z "$(PR)" ]; then \
		echo "PR is required. Example: make pr-view PR=55"; \
		exit 2; \
	fi
	@gh pr view "$(PR)" \
		--repo "$(REPO)" \
		--json number,title,url,state,headRefName,baseRefName,headRefOid,mergeCommit,mergedAt

pr-runs:
	@if [ -z "$(BRANCH)" ]; then \
		echo "BRANCH could not be determined. Example: make pr-runs BRANCH=dev"; \
		exit 2; \
	fi
	@gh run list \
		--repo "$(REPO)" \
		--workflow "$(PR_WORKFLOW)" \
		--branch "$(BRANCH)" \
		--limit 5 \
		--json databaseId,headSha,status,conclusion,createdAt,displayTitle

pr-watch:
	@set -euo pipefail; \
	$(shipping_timing); \
	pr="$(PR)"; \
	if [ -z "$$pr" ]; then \
		head="$$(git branch --show-current)"; \
		if [ "$$head" = "$(DEV_BRANCH)" ]; then base="$(STABLE_BRANCH)"; \
		elif [ "$$head" = "$(STABLE_BRANCH)" ]; then base="$(DEV_BRANCH)"; \
		else base="$(DEV_BRANCH)"; fi; \
		pr="$$(python3 scripts/resolve_pr.py --repo "$(REPO)" --head "$$head" --base "$$base")"; \
		echo "Resolved PR #$$pr for $$head -> $$base."; \
	fi; \
	pr_state="$$(gh pr view "$$pr" --repo "$(REPO)" --json state --jq '.state')"; \
	head_branch="$$(gh pr view "$$pr" --repo "$(REPO)" --json headRefName --jq '.headRefName')"; \
	revision="$$(gh pr view "$$pr" --repo "$(REPO)" --json headRefOid --jq '.headRefOid')"; \
	if [ "$$pr_state" != "OPEN" ]; then \
		echo "PR #$$pr is not open; current state is $$pr_state."; \
		exit 1; \
	fi; \
	echo "=== FIND PR VALIDATION RUN ==="; \
	echo "PR=$$pr"; \
	echo "Branch=$$head_branch"; \
	echo "Revision=$$revision"; \
	run_id=""; \
	for i in $$(seq 1 "$(CI_RUN_RETRIES)"); do \
		current_revision="$$(gh pr view "$$pr" --repo "$(REPO)" --json headRefOid --jq '.headRefOid')"; \
		if [ "$$current_revision" != "$$revision" ]; then \
			echo "PR head changed: $$revision -> $$current_revision"; \
			revision="$$current_revision"; \
		fi; \
		run_id="$$(gh run list \
			--repo "$(REPO)" \
			--workflow "$(PR_WORKFLOW)" \
			--branch "$$head_branch" \
			--event pull_request \
			--limit 20 \
			--json databaseId,headSha \
			--jq '.[] | select(.headSha == "'"$$revision"'") | .databaseId' \
			| head -1)"; \
		if [ -n "$$run_id" ]; then \
			break; \
		fi; \
		echo "Matching validation run not available yet; retrying ($$i/$(CI_RUN_RETRIES))..."; \
		sleep "$(CI_RUN_RETRY_DELAY)"; \
	done; \
	if [ -z "$$run_id" ]; then \
		echo "No pull-request validation run found for PR #$$pr at $$revision."; \
		exit 1; \
	fi; \
	echo "Run=$$run_id"; \
	echo; \
	echo "=== WATCH PR VALIDATION ==="; \
	stage_time "pr-validation-watch" gh run watch "$$run_id" \
		--repo "$(REPO)" \
		--exit-status; \
	echo; \
	echo "=== PR VALIDATION RESULT ==="; \
	gh run view "$$run_id" \
		--repo "$(REPO)" \
		--json status,conclusion,headSha,url; \
	echo "=== VERIFY CODEQL ANALYSIS ==="; \
	stage_time "pr-codeql-wait" python3 scripts/pr_security.py --repo "$(REPO)" --pr "$$pr" --head "$$revision" --timeout "$(CODEQL_WAIT_TIMEOUT)"


pr-merge:
	@set -euo pipefail; \
	$(shipping_timing); \
	if [ -z "$(PR)" ]; then \
		echo "PR is required. Example: make pr-merge PR=55"; \
		exit 2; \
	fi; \
	revision="$$(gh pr view "$(PR)" --repo "$(REPO)" --json headRefOid --jq '.headRefOid')"; \
	stage_time "pr-codeql-recheck" python3 scripts/pr_security.py --repo "$(REPO)" --pr "$(PR)" --head "$$revision" --timeout 0; \
	head_branch="$$(gh pr view "$(PR)" --repo "$(REPO)" --json headRefName --jq '.headRefName')"; \
	if [ "$$head_branch" = "$(DEV_BRANCH)" ] || [ "$$head_branch" = "$(STABLE_BRANCH)" ]; then \
		echo "Preserving long-lived branch $$head_branch."; \
		gh pr merge "$(PR)" \
			--repo "$(REPO)" \
			--match-head-commit "$$revision" \
			--merge; \
	else \
		gh pr merge "$(PR)" \
			--repo "$(REPO)" \
			--match-head-commit "$$revision" \
			--merge \
			--delete-branch; \
	fi

post-merge:
	@set -euo pipefail; \
	if [ -z "$(PR)" ]; then \
		echo "PR is required. Example: make post-merge PR=55"; \
		exit 2; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Post-merge cleanup requires a clean working tree."; \
		git status --short; \
		exit 1; \
	fi; \
	echo "=== PR #$(PR) ==="; \
	pr_state="$$(gh pr view "$(PR)" --repo "$(REPO)" --json state --jq '.state')"; \
	head_branch="$$(gh pr view "$(PR)" --repo "$(REPO)" --json headRefName --jq '.headRefName')"; \
	base_branch="$$(gh pr view "$(PR)" --repo "$(REPO)" --json baseRefName --jq '.baseRefName')"; \
	if [ "$$pr_state" != "MERGED" ]; then \
		echo "PR #$(PR) is not merged; current state is $$pr_state."; \
		exit 1; \
	fi; \
	if [ "$$base_branch" != "$(DEV_BRANCH)" ] && [ "$$base_branch" != "$(STABLE_BRANCH)" ]; then \
		echo "Unexpected PR base branch: $$base_branch."; \
		exit 1; \
	fi; \
	echo "State=$$pr_state"; \
	echo "Head=$$head_branch"; \
	echo "Base=$$base_branch"; \
	echo; \
	echo "=== UPDATE LOCAL $$base_branch ==="; \
	git fetch origin --prune; \
	if git show-ref --verify --quiet "refs/heads/$$base_branch"; then \
		git switch "$$base_branch"; \
	else \
		git switch -c "$$base_branch" --track "origin/$$base_branch"; \
	fi; \
	local_revision="$$(git rev-parse "$$base_branch")"; \
	origin_revision="$$(git rev-parse "origin/$$base_branch")"; \
	if [ "$$local_revision" = "$$origin_revision" ]; then \
		echo "Local $$base_branch already matches origin/$$base_branch."; \
	elif git merge-base --is-ancestor "$$local_revision" "$$origin_revision"; then \
		echo "Fast-forwarding local $$base_branch to origin/$$base_branch..."; \
		git merge --ff-only "origin/$$base_branch"; \
	elif [ "$$base_branch" = "$(DEV_BRANCH)" ] && [ "$$head_branch" != "$(DEV_BRANCH)" ] && [ "$$head_branch" != "$(STABLE_BRANCH)" ]; then \
		if ! git show-ref --verify --quiet "refs/heads/$$head_branch"; then \
			echo "Refusing dev reconciliation: local feature branch $$head_branch is unavailable for ancestry verification."; \
			exit 1; \
		fi; \
		feature_revision="$$(git rev-parse "$$head_branch")"; \
		if ! git merge-base --is-ancestor "$$feature_revision" "$$origin_revision"; then \
			echo "Refusing dev reconciliation: merged feature revision is not contained in origin/$(DEV_BRANCH)."; \
			echo "Feature: $$feature_revision"; \
			echo "Origin:  $$origin_revision"; \
			exit 1; \
		fi; \
		if ! git merge-base --is-ancestor "$$local_revision" "$$feature_revision"; then \
			echo "Refusing dev reconciliation: local $(DEV_BRANCH) contains history not carried by the merged feature branch."; \
			echo "Local:   $$local_revision"; \
			echo "Feature: $$feature_revision"; \
			exit 1; \
		fi; \
		echo "Merged feature contains the parked local $(DEV_BRANCH) history."; \
		echo "Reconciling local $(DEV_BRANCH) to the verified merged origin/$(DEV_BRANCH)..."; \
		git reset --hard "$$origin_revision"; \
	else \
		echo "Refusing post-merge update: local $$base_branch cannot be safely fast-forwarded to origin/$$base_branch."; \
		echo "Local:  $$local_revision"; \
		echo "Origin: $$origin_revision"; \
		exit 1; \
	fi; \
	echo; \
	echo "=== LOCAL BRANCH CLEANUP ==="; \
	if [ "$$head_branch" = "$(DEV_BRANCH)" ] || [ "$$head_branch" = "$(STABLE_BRANCH)" ]; then \
		echo "Preserving long-lived branch $$head_branch."; \
	elif git show-ref --verify --quiet "refs/heads/$$head_branch"; then \
		git branch -d "$$head_branch"; \
	else \
		echo "Local branch $$head_branch does not exist; nothing to delete."; \
	fi; \
	echo; \
	if [ "$$base_branch" = "$(DEV_BRANCH)" ]; then \
		$(MAKE) verify-dev; \
	else \
		$(MAKE) verify-main; \
	fi


pr-finish:
	@set -euo pipefail; \
	$(shipping_timing); \
	head="$$(git branch --show-current)"; \
	if [ "$$head" = "$(DEV_BRANCH)" ] || [ "$$head" = "$(STABLE_BRANCH)" ]; then \
		echo "Refusing pr-finish: current branch must be a feature branch; found $$head."; \
		exit 1; \
	fi; \
	pr="$(PR)"; \
	if [ -z "$$pr" ]; then \
		pr="$$(python3 scripts/resolve_pr.py --repo "$(REPO)" --head "$$head" --base "$(DEV_BRANCH)")"; \
		echo "Resolved feature PR #$$pr."; \
	fi; \
	base="$$(gh pr view "$$pr" --repo "$(REPO)" --json baseRefName --jq '.baseRefName')"; \
	pr_head="$$(gh pr view "$$pr" --repo "$(REPO)" --json headRefName --jq '.headRefName')"; \
	if [ "$$base" != "$(DEV_BRANCH)" ] || [ "$$pr_head" = "$(DEV_BRANCH)" ] || [ "$$pr_head" = "$(STABLE_BRANCH)" ]; then \
		echo "Refusing pr-finish: expected feature -> $(DEV_BRANCH); found $$pr_head -> $$base."; \
		exit 1; \
	fi; \
	if [ "$$pr_head" != "$$head" ]; then \
		echo "Refusing pr-finish: current branch $$head does not match PR head $$pr_head."; \
		exit 1; \
	fi; \
	echo "=== FEATURE PR #$$pr ==="; \
	stage_time "feature-pr-validation" $(MAKE) pr-watch PR="$$pr"; \
	stage_time "feature-pr-merge" $(MAKE) pr-merge PR="$$pr"; \
	stage_time "feature-post-merge" $(MAKE) post-merge PR="$$pr"; \
	stage_time "feature-image-verification" $(MAKE) image-post-merge PR="$$pr" IMAGE_SCAN=1; \
	$(MAKE) status

promote-finish:
	@set -euo pipefail; \
	$(shipping_timing); \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(DEV_BRANCH)" ]; then \
		echo "Promotion finish requires branch $(DEV_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi; \
	git fetch origin --prune; \
	local_revision="$$(git rev-parse $(DEV_BRANCH))"; \
	origin_revision="$$(git rev-parse origin/$(DEV_BRANCH))"; \
	if [ "$$local_revision" != "$$origin_revision" ]; then \
		echo "Refusing promote-finish: local $(DEV_BRANCH) does not match origin/$(DEV_BRANCH)."; \
		echo "Local:  $$local_revision"; \
		echo "Origin: $$origin_revision"; \
		exit 1; \
	fi; \
	pr="$(PR)"; \
	if [ -z "$$pr" ]; then \
		pr="$$(python3 scripts/resolve_pr.py --repo "$(REPO)" --head "$(DEV_BRANCH)" --base "$(STABLE_BRANCH)")"; \
		echo "Resolved promotion PR #$$pr."; \
	fi; \
	head="$$(gh pr view "$$pr" --repo "$(REPO)" --json headRefName --jq '.headRefName')"; \
	base="$$(gh pr view "$$pr" --repo "$(REPO)" --json baseRefName --jq '.baseRefName')"; \
	if [ "$$head" != "$(DEV_BRANCH)" ] || [ "$$base" != "$(STABLE_BRANCH)" ]; then \
		echo "Refusing promote-finish: expected $(DEV_BRANCH) -> $(STABLE_BRANCH); found $$head -> $$base."; \
		exit 1; \
	fi; \
	echo "=== PROMOTION PR #$$pr ==="; \
	stage_time "promotion-pr-validation" $(MAKE) pr-watch PR="$$pr"; \
	stage_time "promotion-pr-merge" $(MAKE) pr-merge PR="$$pr"; \
	stage_time "promotion-post-merge" $(MAKE) post-merge PR="$$pr"; \
	$(MAKE) verify-main

sync-finish:
	@set -euo pipefail; \
	$(shipping_timing); \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(DEV_BRANCH)" ]; then \
		echo "Synchronization finish requires branch $(DEV_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi; \
	git fetch origin --prune; \
	local_revision="$$(git rev-parse $(DEV_BRANCH))"; \
	origin_revision="$$(git rev-parse origin/$(DEV_BRANCH))"; \
	if [ "$$local_revision" != "$$origin_revision" ]; then \
		echo "Refusing sync-finish: local $(DEV_BRANCH) does not match origin/$(DEV_BRANCH)."; \
		echo "Local:  $$local_revision"; \
		echo "Origin: $$origin_revision"; \
		exit 1; \
	fi; \
	pr="$(PR)"; \
	if [ -z "$$pr" ]; then \
		pr="$$(python3 scripts/resolve_pr.py --repo "$(REPO)" --head "$(STABLE_BRANCH)" --base "$(DEV_BRANCH)")"; \
		echo "Resolved synchronization PR #$$pr."; \
	fi; \
	head="$$(gh pr view "$$pr" --repo "$(REPO)" --json headRefName --jq '.headRefName')"; \
	base="$$(gh pr view "$$pr" --repo "$(REPO)" --json baseRefName --jq '.baseRefName')"; \
	if [ "$$head" != "$(STABLE_BRANCH)" ] || [ "$$base" != "$(DEV_BRANCH)" ]; then \
		echo "Refusing sync-finish: expected $(STABLE_BRANCH) -> $(DEV_BRANCH); found $$head -> $$base."; \
		exit 1; \
	fi; \
	echo "=== SYNC PR #$$pr ==="; \
	stage_time "synchronization-pr-validation" $(MAKE) pr-watch PR="$$pr"; \
	stage_time "synchronization-pr-merge" $(MAKE) pr-merge PR="$$pr"; \
	stage_time "synchronization-post-merge" $(MAKE) post-merge PR="$$pr"; \
	stage_time "synchronization-image-verification" $(MAKE) image-post-merge PR="$$pr"; \
	$(MAKE) status

# Shared post-merge image decision for feature and synchronization PRs.
image-post-merge:
	@set -euo pipefail; \
	$(shipping_timing); \
	if [ -z "$(PR)" ] || [ "$$(git branch --show-current)" != "$(DEV_BRANCH)" ]; then \
		echo "Image policy requires a merged PR and the $(DEV_BRANCH) checkout."; \
		exit 1; \
	fi; \
	revision="$$(gh pr view "$(PR)" --repo "$(REPO)" --json mergeCommit --jq '.mergeCommit.oid')"; \
	decision="$$(python3 scripts/dev_image_policy.py "$$revision" "$(DEV_BRANCH)" "$(IMAGE_WORKFLOW)")"; \
	case "$$decision" in \
		skip) echo "Skipping development image verification: merged changes are excluded by the image workflow." ;; \
		watch) \
			stage_time "development-image-watch" $(MAKE) image-watch; \
			if [ "$(IMAGE_SCAN)" = "1" ]; then stage_time "development-image-scan" $(MAKE) image-vuln IMAGE="$(DEPLOY_DEV_IMAGE)"; fi ;; \
		*) echo "Unexpected image policy decision: $$decision"; exit 1 ;; \
	esac

image-runs:
	@gh run list \
		--repo "$(REPO)" \
		--workflow "$(IMAGE_WORKFLOW)" \
		--branch "$(DEV_BRANCH)" \
		--limit 5 \
		--json databaseId,headSha,status,conclusion,createdAt,displayTitle

image-watch:
	@set -euo pipefail; \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(DEV_BRANCH)" ]; then \
		echo "Image watch requires branch $(DEV_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi; \
	revision="$$(git rev-parse HEAD)"; \
	echo "=== FIND DEVELOPMENT IMAGE RUN ==="; \
	echo "Branch=$$branch"; \
	echo "Revision=$$revision"; \
	run_id=""; \
	for i in $$(seq 1 "$(CI_RUN_RETRIES)"); do \
		run_id="$$(gh run list \
			--repo "$(REPO)" \
			--workflow "$(IMAGE_WORKFLOW)" \
			--branch "$(DEV_BRANCH)" \
			--limit 20 \
			--json databaseId,headSha \
			--jq '.[] | select(.headSha == "'"$$revision"'") | .databaseId' \
			| head -1)"; \
		if [ -n "$$run_id" ]; then \
			break; \
		fi; \
		echo "Matching image run not available yet; retrying ($$i/$(CI_RUN_RETRIES))..."; \
		sleep "$(CI_RUN_RETRY_DELAY)"; \
	done; \
	if [ -z "$$run_id" ]; then \
		echo "No development image run found for $$revision."; \
		exit 1; \
	fi; \
	echo "Run=$$run_id"; \
	echo; \
	echo "=== WATCH DEVELOPMENT IMAGE ==="; \
	gh run watch "$$run_id" \
		--repo "$(REPO)" \
		--exit-status; \
	echo; \
	echo "=== DEVELOPMENT IMAGE RESULT ==="; \
	gh run view "$$run_id" \
		--repo "$(REPO)" \
		--json status,conclusion,headSha,url

release-runs:
	@gh run list \
		--repo "$(REPO)" \
		--workflow "$(RELEASE_WORKFLOW)" \
		--limit 5 \
		--json databaseId,headSha,headBranch,status,conclusion,createdAt,displayTitle

release-retry:
	@set -euo pipefail; \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(STABLE_BRANCH)" ]; then \
		echo "Release retry requires branch $(STABLE_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Release retry requires a clean working tree."; \
		git status --short; \
		exit 1; \
	fi; \
	echo "Refreshing release references..."; \
	git fetch origin --prune --tags; \
	revision="$$(git rev-parse HEAD)"; \
	origin_revision="$$(git rev-parse origin/$(STABLE_BRANCH))"; \
	if [ "$$revision" != "$$origin_revision" ]; then \
		echo "Local $(STABLE_BRANCH) does not match origin/$(STABLE_BRANCH)."; \
		echo "Local:  $$revision"; \
		echo "Origin: $$origin_revision"; \
		exit 1; \
	fi; \
	release_tag="$$(git tag --points-at HEAD --list 'v*-$(FORK_RELEASE_ID).r*' --sort=-version:refname | head -1)"; \
	if [ -z "$$release_tag" ]; then \
		echo "No formal fork release tag points at current $(STABLE_BRANCH) revision $$revision."; \
		exit 1; \
	fi; \
	python3 scripts/release_notes.py check-tag "$$release_tag" "$$revision" "$(FORK_RELEASE_ID)"; \
	echo "=== FIND FORMAL RELEASE RUN ==="; \
	echo "Release=$$release_tag"; \
	echo "Revision=$$revision"; \
	run_id=""; \
	for i in $$(seq 1 "$(CI_RUN_RETRIES)"); do \
		run_id="$$(gh run list --repo "$(REPO)" --workflow "$(RELEASE_WORKFLOW)" --limit 20 --json databaseId,headSha,headBranch --jq '.[] | select(.headSha == "'"$$revision"'" and .headBranch == "'"$$release_tag"'") | .databaseId' | head -1)"; \
		if [ -n "$$run_id" ]; then break; fi; \
		echo "Matching release run not available yet; retrying ($$i/$(CI_RUN_RETRIES))..."; \
		sleep "$(CI_RUN_RETRY_DELAY)"; \
	done; \
	if [ -z "$$run_id" ]; then \
		echo "No release run found for $$release_tag at $$revision."; \
		exit 1; \
	fi; \
	echo "Run=$$run_id"; \
	status="$$(gh run view "$$run_id" --repo "$(REPO)" --json status --jq .status)"; \
	conclusion="$$(gh run view "$$run_id" --repo "$(REPO)" --json conclusion --jq '.conclusion // ""')"; \
	echo "Status=$$status"; \
	echo "Conclusion=$${conclusion:-none}"; \
	if [ "$$status" != "completed" ]; then \
		echo "Release workflow is already active; leaving it unchanged."; \
	elif [ "$$conclusion" = "success" ]; then \
		echo "Release workflow already completed successfully; no retry required."; \
	else \
		echo "Retrying unsuccessful release workflow run $$run_id..."; \
		gh run rerun "$$run_id" --repo "$(REPO)"; \
	fi

release-watch:
	@set -euo pipefail; \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(STABLE_BRANCH)" ]; then \
		echo "Release watch requires branch $(STABLE_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi; \
	revision="$$(git rev-parse HEAD)"; \
	release_tag="$$(git tag --points-at HEAD --list 'v*-$(FORK_RELEASE_ID).r*' --sort=-version:refname | head -1)"; \
	if [ -z "$$release_tag" ]; then \
		echo "No formal fork release tag points at current $(STABLE_BRANCH) revision $$revision."; \
		exit 1; \
	fi; \
	echo "=== FIND FORMAL RELEASE RUN ==="; \
	echo "Release=$$release_tag"; \
	echo "Revision=$$revision"; \
	run_id=""; \
	for i in $$(seq 1 "$(CI_RUN_RETRIES)"); do \
		run_id="$$(gh run list \
			--repo "$(REPO)" \
			--workflow "$(RELEASE_WORKFLOW)" \
			--limit 20 \
			--json databaseId,headSha,headBranch \
			--jq '.[] | select(.headSha == "'"$$revision"'" and .headBranch == "'"$$release_tag"'") | .databaseId' \
			| head -1)"; \
		if [ -n "$$run_id" ]; then \
			break; \
		fi; \
		echo "Matching release run not available yet; retrying ($$i/$(CI_RUN_RETRIES))..."; \
		sleep "$(CI_RUN_RETRY_DELAY)"; \
	done; \
	if [ -z "$$run_id" ]; then \
		echo "No release run found for $$release_tag at $$revision."; \
		exit 1; \
	fi; \
	echo "Run=$$run_id"; \
	echo; \
	echo "=== WATCH FORMAL RELEASE ==="; \
	gh run watch "$$run_id" \
		--repo "$(REPO)" \
		--exit-status; \
	echo; \
	echo "=== FORMAL RELEASE RESULT ==="; \
	gh run view "$$run_id" \
		--repo "$(REPO)" \
		--json status,conclusion,headSha,headBranch,url

ci-watch:
	@if [ -z "$(RUN)" ]; then \
		echo "RUN is required. Example: make ci-watch RUN=12345"; \
		exit 2; \
	fi
	@gh run watch "$(RUN)" \
		--repo "$(REPO)" \
		--exit-status

ci-view:
	@if [ -z "$(RUN)" ]; then \
		echo "RUN is required. Example: make ci-view RUN=12345"; \
		exit 2; \
	fi
	@gh run view "$(RUN)" \
		--repo "$(REPO)" \
		--json status,conclusion,headSha,url

verify-dev:
	@echo "=== REFRESH ORIGIN ==="
	@git fetch origin --prune
	@echo
	@echo "=== CURRENT BRANCH ==="
	@git branch --show-current
	@echo
	@echo "=== DEV ==="
	@git log -1 --oneline --decorate $(DEV_BRANCH)
	@echo
	@echo "=== STATUS ==="
	@git status --short
	@echo
	@echo "=== DEV VS ORIGIN ==="
	@git rev-list --left-right --count origin/$(DEV_BRANCH)...$(DEV_BRANCH)
	@echo
	@echo "=== DEV VS MAIN ==="
	@git rev-list --left-right --count $(STABLE_BRANCH)...$(DEV_BRANCH)

verify-main:
	@echo "=== REFRESH ORIGIN ==="
	@git fetch origin --prune
	@echo
	@echo "=== REFRESH UPSTREAM ==="
	@git fetch upstream --prune
	@echo
	@echo "=== CURRENT BRANCH ==="
	@git branch --show-current
	@echo
	@echo "=== MAIN ==="
	@git log -1 --oneline --decorate $(STABLE_BRANCH)
	@echo
	@echo "=== STATUS ==="
	@git status --short
	@echo
	@echo "=== MAIN VS ORIGIN ==="
	@git rev-list --left-right --count origin/$(STABLE_BRANCH)...$(STABLE_BRANCH)
	@echo
	@echo "=== DEV VS MAIN ==="
	@git rev-list --left-right --count $(STABLE_BRANCH)...$(DEV_BRANCH)
	@echo
	@echo "=== MAIN VS UPSTREAM ==="
	@git rev-list --left-right --count upstream/main...$(STABLE_BRANCH)

release-notes-preview:
	@set -euo pipefail; \
	if [ -n "$$RELEASE_NOTES_FILE" ]; then \
		if [ -n "$$RELEASE_NOTES_TAG" ]; then \
			echo "Choose RELEASE_NOTES_FILE or RELEASE_NOTES_TAG." >&2; exit 1; \
		fi; \
		notes="$$(python3 scripts/release_notes.py stage "$$RELEASE_NOTES_FILE")"; \
		trap 'rm -f -- "$$notes"' EXIT; \
		go run . release-notes:preview "$$notes"; \
		exit 0; \
	fi; \
	endpoint="repos/samcro1967/glance/releases/latest"; \
	if [ -n "$$RELEASE_NOTES_TAG" ]; then \
		if ! [[ "$$RELEASE_NOTES_TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-samcro1967\.r[0-9]+$$ ]]; then \
			echo "Invalid formal fork release tag." >&2; exit 1; \
		fi; \
		endpoint="repos/samcro1967/glance/releases/tags/$$RELEASE_NOTES_TAG"; \
	fi; \
	gh api "$$endpoint" | go run . release-notes:preview

.PHONY: release-notes-next
release-notes-next:
	@git fetch origin --prune --tags
	@git fetch upstream --prune --tags
	@python3 scripts/release_notes.py next "$(STABLE_BRANCH)" "$(DEV_BRANCH)" "$(FORK_RELEASE_ID)" "$(REPO)"

release-status:
	@set -euo pipefail; \
	echo "=== REFRESH RELEASE REFERENCES ==="; \
	git fetch origin --prune --tags; \
	git fetch upstream --prune --tags; \
	echo; \
	upstream_release="$$(git tag --merged upstream/main --list 'v*' --sort=-version:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$$' | head -1)"; \
	if [ -z "$$upstream_release" ]; then \
		echo "Unable to determine latest formal upstream release."; \
		exit 1; \
	fi; \
	upstream_baseline="$$(git rev-parse upstream/main)"; \
	fork_revision="$$(git rev-parse HEAD)"; \
	latest_fork="$$(git tag --list "$${upstream_release}-$(FORK_RELEASE_ID).r*" --sort=-version:refname | head -1)"; \
	if [ -n "$$latest_fork" ]; then \
		latest_number="$${latest_fork##*.r}"; \
		if ! [[ "$$latest_number" =~ ^[0-9]+$$ ]]; then \
			echo "Unable to parse fork revision from $$latest_fork."; \
			exit 1; \
		fi; \
		next_number="$$((10#$$latest_number + 1))"; \
	else \
		next_number=1; \
	fi; \
	printf -v padded "%0*d" "$(FORK_RELEASE_WIDTH)" "$$next_number"; \
	next_release="$${upstream_release}-$(FORK_RELEASE_ID).r$${padded}"; \
	echo "Upstream release:  $$upstream_release"; \
	echo "Upstream baseline: $$upstream_baseline"; \
	echo "Fork revision:     $$fork_revision"; \
	echo "Latest fork tag:   $${latest_fork:-none}"; \
	echo "Next fork release: $$next_release"

release-check:
	@set -euo pipefail; \
	$(shipping_timing); \
	if [ -z "$$RELEASE_NOTES_FILE" ]; then \
		echo "RELEASE_NOTES_FILE is required for a new formal release." >&2; exit 1; \
	fi; \
	$(MAKE) --no-print-directory release-notes-preview >/dev/null; \
	echo "=== RELEASE VALIDATION ==="; \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(STABLE_BRANCH)" ]; then \
		echo "Release requires branch $(STABLE_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Release requires a clean working tree."; \
		git status --short; \
		exit 1; \
	fi; \
	echo "Refreshing release references..."; \
	git fetch origin --prune --tags; \
	git fetch upstream --prune --tags; \
	local_revision="$$(git rev-parse HEAD)"; \
	existing_release="$$(git tag --points-at HEAD --list 'v*-$(FORK_RELEASE_ID).r*' --sort=-version:refname | head -1)"; \
	if [ -n "$$existing_release" ]; then \
		echo "Current $(STABLE_BRANCH) revision $$local_revision is already formally released as $$existing_release."; \
		echo "Refusing to create another formal release tag for the same revision."; \
		exit 1; \
	fi; \
	origin_revision="$$(git rev-parse origin/$(STABLE_BRANCH))"; \
	if [ "$$local_revision" != "$$origin_revision" ]; then \
		echo "Local $(STABLE_BRANCH) does not match origin/$(STABLE_BRANCH)."; \
		echo "Local:  $$local_revision"; \
		echo "Origin: $$origin_revision"; \
		exit 1; \
	fi; \
	if ! git merge-base --is-ancestor origin/$(DEV_BRANCH) $(STABLE_BRANCH); then \
		echo "$(STABLE_BRANCH) does not contain the current origin/$(DEV_BRANCH)."; \
		echo "Dev:  $$(git rev-parse origin/$(DEV_BRANCH))"; \
		echo "Main: $$local_revision"; \
		echo "Promote $(DEV_BRANCH) to $(STABLE_BRANCH) before releasing."; \
		exit 1; \
	fi; \
	if ! git merge-base --is-ancestor upstream/main $(STABLE_BRANCH); then \
		echo "Current upstream/main is not fully incorporated into $(STABLE_BRANCH)."; \
		echo "Upstream: $$(git rev-parse upstream/main)"; \
		echo "Main:     $$local_revision"; \
		exit 1; \
	fi; \
	upstream_release="$$(git tag --merged upstream/main --list 'v*' --sort=-version:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$$' | head -1)"; \
	if [ -z "$$upstream_release" ]; then \
		echo "Unable to determine latest formal upstream release."; \
		exit 1; \
	fi; \
	latest_fork="$$(git tag --list "$${upstream_release}-$(FORK_RELEASE_ID).r*" --sort=-version:refname | head -1)"; \
	if [ -n "$$latest_fork" ]; then \
		latest_number="$${latest_fork##*.r}"; \
		if ! [[ "$$latest_number" =~ ^[0-9]+$$ ]]; then \
			echo "Unable to parse fork revision from $$latest_fork."; \
			exit 1; \
		fi; \
		next_number="$$((10#$$latest_number + 1))"; \
	else \
		next_number=1; \
	fi; \
	printf -v padded "%0*d" "$(FORK_RELEASE_WIDTH)" "$$next_number"; \
	next_release="$${upstream_release}-$(FORK_RELEASE_ID).r$${padded}"; \
	if git show-ref --verify --quiet "refs/tags/$$next_release"; then \
		echo "Release tag already exists locally: $$next_release"; \
		exit 1; \
	fi; \
	if git ls-remote --exit-code --tags origin "refs/tags/$$next_release" >/dev/null 2>&1; then \
		echo "Release tag already exists on origin: $$next_release"; \
		exit 1; \
	fi; \
	echo "Upstream release:  $$upstream_release"; \
	echo "Upstream baseline: $$(git rev-parse upstream/main)"; \
	echo "Fork revision:     $$local_revision"; \
	echo "Next fork release: $$next_release"; \
	echo; \
	echo "Running standard validation..."; \
	stage_time "local-release-validation" $(MAKE) validate-release BASE_REF=origin/$(STABLE_BRANCH); \
	echo; \
	echo "Validating GoReleaser configuration..."; \
	stage_time "goreleaser-config-check" $(MAKE) goreleaser-check; \
	echo; \
	echo "Release validation passed."

release:
	@set -euo pipefail; \
	notes="$$(python3 scripts/release_notes.py stage "$$RELEASE_NOTES_FILE")"; \
	trap 'rm -f -- "$$notes"' EXIT; \
	checked_revision="$$(git rev-parse HEAD)"; \
	$(MAKE) release-check RELEASE_NOTES_FILE="$$notes"; \
	if [ "$$(git rev-parse HEAD)" != "$$checked_revision" ]; then \
		echo "Release revision changed during validation." >&2; exit 1; \
	fi; \
	upstream_release="$$(git tag --merged upstream/main --list 'v*' --sort=-version:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$$' | head -1)"; \
	latest_fork="$$(git tag --list "$${upstream_release}-$(FORK_RELEASE_ID).r*" --sort=-version:refname | head -1)"; \
	if [ -n "$$latest_fork" ]; then \
		latest_number="$${latest_fork##*.r}"; \
		next_number="$$((10#$$latest_number + 1))"; \
	else \
		next_number=1; \
	fi; \
	printf -v padded "%0*d" "$(FORK_RELEASE_WIDTH)" "$$next_number"; \
	release_tag="$${upstream_release}-$(FORK_RELEASE_ID).r$${padded}"; \
	upstream_baseline="$$(git rev-parse upstream/main)"; \
	fork_revision="$$(git rev-parse HEAD)"; \
	echo "=== CREATE RELEASE TAG ==="; \
	echo "Release:           $$release_tag"; \
	echo "Upstream release:  $$upstream_release"; \
	echo "Upstream baseline: $$upstream_baseline"; \
	echo "Fork revision:     $$fork_revision"; \
	python3 scripts/release_notes.py tag "$$release_tag" "$$fork_revision" "$(FORK_RELEASE_ID)" \
		"$$upstream_release" "$$upstream_baseline" "$$notes"; \
	echo; \
	echo "=== PUSH RELEASE TAG ==="; \
	if ! git push origin "$$release_tag"; then \
		echo "Release tag push failed."; \
		echo "Local tag $$release_tag has been retained."; \
		echo "Inspect local and remote tag state before retrying."; \
		exit 1; \
	fi; \
	echo; \
	echo "=== RELEASE STARTED ==="; \
	echo "Tag=$$release_tag"; \
	echo "The tag push will invoke the GitHub Actions GoReleaser workflow."


ship:
	@set -euo pipefail; \
	$(shipping_timing); \
	notes=""; generated_feature_body=""; promotion_body=""; ship_started="$$SECONDS"; trap 'ship_finish "$$?" "ship" "$${notes:-}" "$${generated_feature_body:-}" "$${promotion_body:-}"' EXIT; \
	if [ -z "$(TITLE)" ]; then \
		echo "TITLE is required. Example: make ship TITLE='Add feature'"; \
		exit 2; \
	fi; \
	if [ -n "$(BODY_FILE)" ] && [ ! -f "$(BODY_FILE)" ]; then \
		echo "BODY_FILE does not exist: $(BODY_FILE)"; \
		exit 1; \
	fi; \
	if [ -n "$(BODY_FILE)" ] && [ "$(BODY_FILE)" -ef "$$RELEASE_NOTES_FILE" ]; then \
		echo "BODY_FILE and RELEASE_NOTES_FILE must identify separate files." >&2; exit 1; \
	fi; \
	notes="$$(python3 scripts/release_notes.py stage "$$RELEASE_NOTES_FILE")"; \
	$(MAKE) --no-print-directory release-notes-preview RELEASE_NOTES_FILE="$$notes" >/dev/null; \
	current="$$(git branch --show-current)"; \
	if [ "$$current" != "$(DEV_BRANCH)" ]; then \
		echo "ship must start on $(DEV_BRANCH); current branch is $${current:-unknown}."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "ship requires a clean working tree with all release work parked on $(DEV_BRANCH)."; \
		git status --short; \
		exit 1; \
	fi; \
	git fetch origin --prune; \
	dev_revision="$$(git rev-parse $(DEV_BRANCH))"; \
	origin_revision="$$(git rev-parse origin/$(DEV_BRANCH))"; \
	if ! git merge-base --is-ancestor "$$origin_revision" "$$dev_revision"; then \
		echo "Refusing ship: local $(DEV_BRANCH) is behind or has diverged from origin/$(DEV_BRANCH)."; \
		echo "Dev:    $$dev_revision"; \
		echo "Origin: $$origin_revision"; \
		exit 1; \
	fi; \
	parked="$$(git rev-list --count "$$origin_revision..$$dev_revision")"; \
	if [ "$$parked" -eq 0 ]; then \
		echo "Refusing ship: $(DEV_BRANCH) contains no parked commits beyond origin/$(DEV_BRANCH)."; \
		exit 1; \
	fi; \
	feature="ship/$$(git rev-parse --short=12 "$$dev_revision")"; \
	if git show-ref --verify --quiet "refs/heads/$$feature"; then \
		if [ "$$(git rev-parse "$$feature")" != "$$dev_revision" ]; then \
			echo "Refusing ship: existing local $$feature does not match the release candidate."; \
			exit 1; \
		fi; \
		git switch "$$feature"; \
	else \
		git switch -c "$$feature" "$$dev_revision"; \
	fi; \
	echo "=== END-TO-END RELEASE + DEPLOYMENT PIPELINE ==="; \
	echo "Parked commits=$$parked"; \
	echo "Ship branch=$$feature"; \
	echo "Title=$(TITLE)"; \
	echo; \
	echo "=== PRE-SHIP DEVELOPMENT RUNTIME CLEANUP ==="; \
	stage_time "pre-ship-runtime-cleanup" $(MAKE) --no-print-directory test-all-stop; \
	echo; \
	echo "=== PUSH SHIP BRANCH ==="; \
	stage_time "push-ship-branch" $(MAKE) push; \
	generated_feature_body="$$(mktemp)"; \
	promotion_body="$$(mktemp)"; \
	if [ -n "$(BODY_FILE)" ]; then \
		feature_body="$(BODY_FILE)"; \
		echo "Feature PR body: $(BODY_FILE)"; \
	else \
		feature_body="$$generated_feature_body"; \
		printf '%s\n\n%s\n' \
			'## Summary' \
			'$(TITLE)' > "$$feature_body"; \
		echo "Feature PR body: generated summary"; \
	fi; \
	echo; \
	echo "=== SHIP BRANCH -> $(DEV_BRANCH) ==="; \
	feature_pr="$$(gh pr list --repo "$(REPO)" --head "$$feature" --base "$(DEV_BRANCH)" --state open --json number --jq '.[0].number // empty')"; \
	if [ -z "$$feature_pr" ]; then \
		stage_time "feature-pr-create" $(MAKE) pr-create TITLE="$(TITLE)" BODY_FILE="$$feature_body"; \
		feature_pr="$$(python3 scripts/resolve_pr.py --repo "$(REPO)" --head "$$feature" --base "$(DEV_BRANCH)")"; \
	else \
		echo "Reusing existing feature PR #$$feature_pr."; \
	fi; \
	stage_time "feature-finish" $(MAKE) pr-finish PR="$$feature_pr"; \
	echo; \
	echo "=== $(DEV_BRANCH) -> $(STABLE_BRANCH) ==="; \
	printf '%s\n\n%s\n' \
		'## Summary' \
		'Promote validated development changes to the stable branch for formal release.' > "$$promotion_body"; \
	promotion_pr="$$(gh pr list --repo "$(REPO)" --head "$(DEV_BRANCH)" --base "$(STABLE_BRANCH)" --state open --json number --jq '.[0].number // empty')"; \
	if [ -z "$$promotion_pr" ]; then \
		stage_time "promotion-pr-create" $(MAKE) promote-create TITLE="Promote dev to main" BODY_FILE="$$promotion_body"; \
		promotion_pr="$$(python3 scripts/resolve_pr.py --repo "$(REPO)" --head "$(DEV_BRANCH)" --base "$(STABLE_BRANCH)")"; \
	else \
		echo "Reusing existing promotion PR #$$promotion_pr."; \
	fi; \
	stage_time "promotion-finish" $(MAKE) promote-finish PR="$$promotion_pr"; \
	echo; \
	echo "=== FORMAL RELEASE ==="; \
	stage_time "formal-release-finish" $(MAKE) release-finish RELEASE_NOTES_FILE="$$notes"; \
	echo; \
	echo "=== PRODUCTION DEPLOYMENT + DEVELOPMENT SYNCHRONIZATION ==="; \
	stage_time "deployment-and-synchronization" $(MAKE) deploy-finish; \
	echo; \
	echo "=== POST-SHIP DEVELOPMENT RUNTIME CLEANUP ==="; \
	stage_time "post-ship-runtime-cleanup" $(MAKE) --no-print-directory test-all-stop; \
	if [ -n "$(BODY_FILE)" ]; then \
		rm -f -- "$(BODY_FILE)"; \
		echo "Removed consumed feature PR body: $(BODY_FILE)"; \
	fi; \
	echo; \
	echo "=== SHIP COMPLETE ==="; \
	echo "Release, production deployment, development synchronization, and final verification completed."; \
	echo "All Makefile-managed development/test runtimes are stopped."


ship-nonruntime:
	@set -euo pipefail; \
	$(shipping_timing); \
	changed_paths=""; generated_feature_body=""; promotion_body=""; sync_body=""; ship_started="$$SECONDS"; trap 'ship_finish "$$?" "ship-nonruntime" "$${changed_paths:-}" "$${generated_feature_body:-}" "$${promotion_body:-}" "$${sync_body:-}"' EXIT; \
	if [ -z "$(TITLE)" ]; then \
		echo "TITLE is required. Example: make ship-nonruntime TITLE='Update documentation'"; \
		exit 2; \
	fi; \
	if [ -n "$(BODY_FILE)" ] && [ ! -f "$(BODY_FILE)" ]; then \
		echo "BODY_FILE does not exist: $(BODY_FILE)"; \
		exit 1; \
	fi; \
	current="$$(git branch --show-current)"; \
	if [ "$$current" != "$(DEV_BRANCH)" ]; then \
		echo "ship-nonruntime must start on $(DEV_BRANCH); current branch is $${current:-unknown}."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "ship-nonruntime requires a clean working tree with all release work parked on $(DEV_BRANCH)."; \
		git status --short; \
		exit 1; \
	fi; \
	echo "=== VALIDATE NON-RUNTIME SCOPE ==="; \
	git fetch origin --prune; \
	dev_revision="$$(git rev-parse $(DEV_BRANCH))"; \
	origin_revision="$$(git rev-parse origin/$(DEV_BRANCH))"; \
	if ! git merge-base --is-ancestor "$$origin_revision" "$$dev_revision"; then \
		echo "Refusing ship-nonruntime: local $(DEV_BRANCH) is behind or has diverged from origin/$(DEV_BRANCH)."; \
		exit 1; \
	fi; \
	parked="$$(git rev-list --count "$$origin_revision..$$dev_revision")"; \
	if [ "$$parked" -eq 0 ]; then \
		echo "Refusing ship-nonruntime: $(DEV_BRANCH) contains no parked commits beyond origin/$(DEV_BRANCH)."; \
		exit 1; \
	fi; \
	changed_paths="$$(mktemp)"; \
	generated_feature_body="$$(mktemp)"; \
	promotion_body="$$(mktemp)"; \
	sync_body="$$(mktemp)"; \
	git diff --name-only "$$origin_revision...$$dev_revision" > "$$changed_paths"; \
	if [ ! -s "$$changed_paths" ]; then \
		echo "Refusing ship-nonruntime: $(DEV_BRANCH) contains no parked changes relative to origin/$(DEV_BRANCH)."; \
		exit 1; \
	fi; \
	if ! python3 scripts/check_nonruntime_changes.py < "$$changed_paths"; then \
		echo "Refusing ship-nonruntime: feature contains runtime-impacting or unapproved changes."; \
		exit 1; \
	fi; \
	echo "Approved changed paths:"; \
	sed 's/^/  /' "$$changed_paths"; \
	echo "Non-runtime scope validated."; \
	feature="ship/$$(git rev-parse --short=12 "$$dev_revision")"; \
	if git show-ref --verify --quiet "refs/heads/$$feature"; then \
		if [ "$$(git rev-parse "$$feature")" != "$$dev_revision" ]; then \
			echo "Refusing ship-nonruntime: existing local $$feature does not match the release candidate."; \
			exit 1; \
		fi; \
		git switch "$$feature"; \
	else \
		git switch -c "$$feature" "$$dev_revision"; \
	fi; \
	echo; \
	echo "=== END-TO-END NON-RUNTIME PIPELINE ==="; \
	echo "Parked commits=$$parked"; \
	echo "Ship branch=$$feature"; \
	echo "Title=$(TITLE)"; \
	echo; \
	echo "=== PUSH SHIP BRANCH ==="; \
	stage_time "push-ship-branch" $(MAKE) push; \
	if [ -n "$(BODY_FILE)" ]; then \
		feature_body="$(BODY_FILE)"; \
		echo "Feature PR body: $(BODY_FILE)"; \
	else \
		feature_body="$$generated_feature_body"; \
		printf '%s\n\n%s\n' '## Summary' '$(TITLE)' > "$$feature_body"; \
		echo "Feature PR body: generated summary"; \
	fi; \
	echo; \
	echo "=== SHIP BRANCH -> $(DEV_BRANCH) ==="; \
	feature_pr="$$(gh pr list --repo "$(REPO)" --head "$$feature" --base "$(DEV_BRANCH)" --state open --json number --jq '.[0].number // empty')"; \
	if [ -z "$$feature_pr" ]; then \
		stage_time "feature-pr-create" $(MAKE) pr-create TITLE="$(TITLE)" BODY_FILE="$$feature_body"; \
		feature_pr="$$(python3 scripts/resolve_pr.py --repo "$(REPO)" --head "$$feature" --base "$(DEV_BRANCH)")"; \
	else \
		echo "Reusing existing feature PR #$$feature_pr."; \
	fi; \
	stage_time "feature-finish" $(MAKE) pr-finish PR="$$feature_pr"; \
	echo; \
	echo "=== $(DEV_BRANCH) -> $(STABLE_BRANCH) ==="; \
	printf '%s\n\n%s\n' '## Summary' 'Promote validated non-runtime changes to the stable branch.' > "$$promotion_body"; \
	promotion_pr="$$(gh pr list --repo "$(REPO)" --head "$(DEV_BRANCH)" --base "$(STABLE_BRANCH)" --state open --json number --jq '.[0].number // empty')"; \
	if [ -z "$$promotion_pr" ]; then \
		stage_time "promotion-pr-create" $(MAKE) promote-create TITLE="Promote non-runtime changes to main" BODY_FILE="$$promotion_body"; \
		promotion_pr="$$(python3 scripts/resolve_pr.py --repo "$(REPO)" --head "$(DEV_BRANCH)" --base "$(STABLE_BRANCH)")"; \
	else \
		echo "Reusing existing promotion PR #$$promotion_pr."; \
	fi; \
	stage_time "promotion-finish" $(MAKE) promote-finish PR="$$promotion_pr"; \
	echo; \
	echo "=== PREPARE $(STABLE_BRANCH) -> $(DEV_BRANCH) SYNCHRONIZATION ==="; \
	git switch "$(DEV_BRANCH)"; \
	git pull --ff-only origin "$(DEV_BRANCH)"; \
	printf '%s\n\n%s\n' '## Summary' 'Synchronize stable documentation history back into development.' > "$$sync_body"; \
	sync_pr="$$(gh pr list --repo "$(REPO)" --head "$(STABLE_BRANCH)" --base "$(DEV_BRANCH)" --state open --json number --jq '.[0].number // empty')"; \
	if [ -z "$$sync_pr" ]; then \
		stage_time "synchronization-pr-create" $(MAKE) sync-dev-create TITLE="Sync documentation main back to dev" BODY_FILE="$$sync_body"; \
		sync_pr="$$(python3 scripts/resolve_pr.py --repo "$(REPO)" --head "$(STABLE_BRANCH)" --base "$(DEV_BRANCH)")"; \
	else \
		echo "Reusing existing synchronization PR #$$sync_pr."; \
	fi; \
	stage_time "synchronization-finish" $(MAKE) sync-finish PR="$$sync_pr"; \
	echo; \
	echo "=== FINAL NON-RUNTIME WORKFLOW VERIFICATION ==="; \
	git fetch origin --prune; \
	current="$$(git branch --show-current)"; \
	if [ "$$current" != "$(DEV_BRANCH)" ]; then \
		echo "Final verification failed: expected current branch $(DEV_BRANCH), found $$current."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Final verification failed: working tree is not clean."; \
		git status --short; \
		exit 1; \
	fi; \
	if [ "$$(git rev-parse $(DEV_BRANCH))" != "$$(git rev-parse origin/$(DEV_BRANCH))" ]; then \
		echo "Final verification failed: local $(DEV_BRANCH) does not match origin/$(DEV_BRANCH)."; \
		exit 1; \
	fi; \
	if [ "$$(git rev-parse $(STABLE_BRANCH))" != "$$(git rev-parse origin/$(STABLE_BRANCH))" ]; then \
		echo "Final verification failed: local $(STABLE_BRANCH) does not match origin/$(STABLE_BRANCH)."; \
		exit 1; \
	fi; \
	if ! git merge-base --is-ancestor "$(STABLE_BRANCH)" "$(DEV_BRANCH)"; then \
		echo "Final verification failed: $(STABLE_BRANCH) is not contained in $(DEV_BRANCH)."; \
		exit 1; \
	fi; \
	echo "Worktree:              clean"; \
	echo "Current branch:        $(DEV_BRANCH)"; \
	echo "Dev matches origin:    yes"; \
	echo "Main matches origin:   yes"; \
	echo "Main contained in dev: yes"; \
	echo "Formal release:        not created"; \
	echo "Production deployment: not performed"; \
	echo; \
	echo "=== SHIP NON-RUNTIME COMPLETE ==="

release-finish:
	@set -euo pipefail; \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(STABLE_BRANCH)" ]; then \
		echo "release-finish requires $(STABLE_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi
	@echo "=== FORMAL RELEASE PIPELINE ==="
	@$(shipping_timing); release_tag="$$(git tag --points-at HEAD --list 'v*-$(FORK_RELEASE_ID).r*' --sort=-version:refname | head -1)"; \
	if [ -z "$$release_tag" ]; then \
		stage_time "release-validation-and-tag" $(MAKE) release; \
	else \
		echo "Current $(STABLE_BRANCH) revision is already tagged as $$release_tag; recovering existing formal release."; \
		stage_time "release-recovery" $(MAKE) release-retry; \
	fi
	@$(shipping_timing); stage_time "formal-release-watch" $(MAKE) release-watch
	@set -euo pipefail; \
	release_tag="$$(git tag --points-at HEAD --list 'v*-$(FORK_RELEASE_ID).r*' --sort=-version:refname | head -1)"; \
	python3 scripts/release_notes.py verify "$$release_tag" "$$(git rev-parse HEAD)" "$(FORK_RELEASE_ID)" "$(REPO)" \
		--require-workflow "$(RELEASE_WORKFLOW)"
	@$(shipping_timing); release_tag="$$(git tag --points-at HEAD --list 'v*-$(FORK_RELEASE_ID).r*' --sort=-version:refname | head -1)"; stage_time "formal-image-scan" $(MAKE) image-vuln IMAGE="ghcr.io/$(REPO):$$release_tag"
	@$(MAKE) release-status
	@$(MAKE) deploy-status
	@echo
	@echo "Release pipeline complete. Production was NOT deployed."

workflow-status:
	@echo "=== REPOSITORY ==="
	@$(MAKE) status
	@echo
	@echo "=== BRANCH RELATIONSHIPS ==="
	@$(MAKE) upstream-status
	@echo
	@echo "=== RELEASE ==="
	@$(MAKE) release-status
	@echo
	@echo "=== RECENT PR VALIDATION ==="
	@gh run list \
		--repo "$(REPO)" \
		--workflow "$(PR_WORKFLOW)" \
		--limit 3 \
		--json databaseId,headBranch,headSha,status,conclusion,displayTitle
	@echo
	@echo "=== RECENT DEV IMAGES ==="
	@$(MAKE) image-runs
	@echo
	@echo "=== RECENT RELEASES ==="
	@$(MAKE) release-runs
	@echo
	@echo "=== DEPLOYMENT ==="
	@$(MAKE) deploy-status

deploy-status:
	@set -euo pipefail; \
	echo "=== SOURCE CHECKOUT ==="; \
	branch="$$(git branch --show-current)"; \
	local_revision="$$(git rev-parse HEAD)"; \
	release_tag="$$(git tag --points-at HEAD --list 'v*-$(FORK_RELEASE_ID).r*' --sort=-version:refname | head -1)"; \
	echo "Branch=$$branch"; \
	echo "Revision=$$local_revision"; \
	echo "Release=$${release_tag:-none}"; \
	echo; \
	echo "=== COMPOSE CONFIGURATION ==="; \
	compose_images="$$(cd "$(DEPLOY_DIR)" && COMPOSE_PROJECT_NAME="$(DEPLOY_PROJECT_NAME)" docker compose config --images "$(DEPLOY_SERVICE)" 2>/dev/null || true)"; \
	if [ -n "$$compose_images" ]; then \
		printf '%s\n' "$$compose_images"; \
		if printf '%s\n' "$$compose_images" | grep -Fxq "$(DEPLOY_IMAGE)"; then \
			echo "Formal image configured: yes"; \
		else \
			echo "Formal image configured: no"; \
		fi; \
	else \
		echo "Unable to read Compose image configuration."; \
	fi; \
	echo; \
	echo "=== FORMAL DEPLOY IMAGE ==="; \
	if docker image inspect "$(DEPLOY_IMAGE)" >/dev/null 2>&1; then \
		image_id="$$(docker image inspect "$(DEPLOY_IMAGE)" --format '{{.Id}}')"; \
		image_created="$$(docker image inspect "$(DEPLOY_IMAGE)" --format '{{.Created}}')"; \
		image_version="$$(docker run --rm --entrypoint /app/glance "$(DEPLOY_IMAGE)" --version 2>/dev/null || true)"; \
		echo "Version=$${image_version:-unknown}"; \
		echo "Image=$$image_id"; \
		echo "Created=$$image_created"; \
	else \
		echo "Image $(DEPLOY_IMAGE) is not available locally."; \
	fi; \
	echo; \
	echo "=== DEVELOPMENT DEPLOY IMAGE ==="; \
	if docker image inspect "$(DEPLOY_DEV_IMAGE)" >/dev/null 2>&1; then \
		dev_image_id="$$(docker image inspect "$(DEPLOY_DEV_IMAGE)" --format '{{.Id}}')"; \
		dev_image_created="$$(docker image inspect "$(DEPLOY_DEV_IMAGE)" --format '{{.Created}}')"; \
		dev_image_version="$$(docker run --rm --entrypoint /app/glance "$(DEPLOY_DEV_IMAGE)" --version 2>/dev/null || true)"; \
		echo "Version=$${dev_image_version:-unknown}"; \
		echo "Image=$$dev_image_id"; \
		echo "Created=$$dev_image_created"; \
	else \
		echo "Image $(DEPLOY_DEV_IMAGE) is not available locally."; \
	fi; \
	echo; \
	echo "=== PRODUCTION ==="; \
	if docker inspect "$(DEPLOY_CONTAINER)" >/dev/null 2>&1; then \
		container_image="$$(docker inspect "$(DEPLOY_CONTAINER)" --format '{{.Image}}')"; \
		container_started="$$(docker inspect "$(DEPLOY_CONTAINER)" --format '{{.State.StartedAt}}')"; \
		container_version="$$(docker exec "$(DEPLOY_CONTAINER)" /app/glance --version 2>/dev/null || true)"; \
		echo "Version=$${container_version:-unknown}"; \
		echo "Image=$$container_image"; \
		echo "Started=$$container_started"; \
	else \
		echo "Container $(DEPLOY_CONTAINER) does not exist."; \
	fi

deploy-dev:
	@set -euo pipefail; \
	echo "=== PRE-DEPLOY DEV VALIDATION ==="; \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(DEV_BRANCH)" ]; then \
		echo "Development deployment requires branch $(DEV_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Development deployment requires a clean working tree."; \
		git status --short; \
		exit 1; \
	fi; \
	echo "Refreshing origin..."; \
	git fetch origin --prune; \
	local_revision="$$(git rev-parse HEAD)"; \
	origin_revision="$$(git rev-parse origin/$(DEV_BRANCH))"; \
	if [ "$$local_revision" != "$$origin_revision" ]; then \
		echo "Local $(DEV_BRANCH) does not match origin/$(DEV_BRANCH)."; \
		echo "Local:  $$local_revision"; \
		echo "Origin: $$origin_revision"; \
		exit 1; \
	fi; \
	echo "Verifying successful development image build..."; \
	run_id="$$(gh run list \
		--repo "$(REPO)" \
		--workflow "$(IMAGE_WORKFLOW)" \
		--branch "$(DEV_BRANCH)" \
		--limit 20 \
		--json databaseId,headSha,status,conclusion \
		--jq '.[] | select(.headSha == "'"$$local_revision"'" and .status == "completed" and .conclusion == "success") | .databaseId' \
		| head -1)"; \
	if [ -z "$$run_id" ]; then \
		echo "Refusing development deployment: no successful dev image build found for $$local_revision."; \
		echo "Run make image-watch after the dev image workflow starts."; \
		exit 1; \
	fi; \
	echo "Dev revision: $$local_revision"; \
	echo "Image run:    $$run_id"; \
	echo; \
	echo "=== VERIFY BASE COMPOSE CONFIGURATION ==="; \
	compose_images="$$(cd "$(DEPLOY_DIR)" && COMPOSE_PROJECT_NAME="$(DEPLOY_PROJECT_NAME)" docker compose config --images "$(DEPLOY_SERVICE)")"; \
	if ! printf '%s\n' "$$compose_images" | grep -Fxq "$(DEPLOY_IMAGE)"; then \
		echo "Refusing development deployment: base Compose configuration does not reference $(DEPLOY_IMAGE)."; \
		echo "Keep the permanent Compose configuration on the formal latest image."; \
		printf '%s\n' "$$compose_images"; \
		exit 1; \
	fi; \
	echo "Base Compose remains configured for $(DEPLOY_IMAGE)."; \
	echo; \
	echo "=== PULL DEVELOPMENT IMAGE ==="; \
	docker pull "$(DEPLOY_DEV_IMAGE)"; \
	image_id="$$(docker image inspect "$(DEPLOY_DEV_IMAGE)" --format '{{.Id}}')"; \
	image_version="$$(docker run --rm --entrypoint /app/glance "$(DEPLOY_DEV_IMAGE)" --version)"; \
	echo "Image version: $$image_version"; \
	echo "Image ID:      $$image_id"; \
	if [ "$$image_version" != "dev" ]; then \
		echo "Refusing development deployment: $(DEPLOY_DEV_IMAGE) does not identify as dev."; \
		exit 1; \
	fi; \
	echo; \
	echo "=== DEPLOY DEVELOPMENT IMAGE ==="; \
	override_file="$$(mktemp)"; \
	trap 'rm -f "$$override_file"' EXIT; \
	printf 'services:\n  %s:\n    image: %s\n' "$(DEPLOY_SERVICE)" "$(DEPLOY_DEV_IMAGE)" > "$$override_file"; \
	cd "$(DEPLOY_DIR)"; \
	COMPOSE_PROJECT_NAME="$(DEPLOY_PROJECT_NAME)" docker compose -f "$(DEPLOY_COMPOSE_FILE)" -f "$$override_file" up -d --force-recreate --no-deps "$(DEPLOY_SERVICE)"; \
	echo; \
	echo "=== VERIFY DEVELOPMENT CONTAINER ==="; \
	container_version=""; \
	for i in $$(seq 1 "$(DEPLOY_RETRIES)"); do \
		container_version="$$(docker exec "$(DEPLOY_CONTAINER)" /app/glance --version 2>/dev/null || true)"; \
		if [ -n "$$container_version" ]; then \
			break; \
		fi; \
		echo "Glance container not exec-ready; retrying ($$i/$(DEPLOY_RETRIES))..."; \
		sleep "$(DEPLOY_RETRY_DELAY)"; \
	done; \
	if [ -z "$$container_version" ]; then \
		echo "Development deployment verification failed: container did not become exec-ready."; \
		docker logs "$(DEPLOY_CONTAINER)" --since 2m 2>&1 | tail -50 || true; \
		exit 1; \
	fi; \
	container_image="$$(docker inspect "$(DEPLOY_CONTAINER)" --format '{{.Image}}')"; \
	echo "Container version: $$container_version"; \
	echo "Container image:   $$container_image"; \
	if [ "$$container_version" != "dev" ]; then \
		echo "Development deployment verification failed: container does not identify as dev."; \
		exit 1; \
	fi; \
	if [ "$$container_image" != "$$image_id" ]; then \
		echo "Development deployment verification failed: container image does not match pulled dev image."; \
		echo "Pulled:    $$image_id"; \
		echo "Container: $$container_image"; \
		exit 1; \
	fi; \
	echo; \
	$(deploy_http_ready); \
	if [ "$$http_ok" -ne 1 ]; then \
		echo "Development deployment verification failed: Glance did not become HTTP-ready."; \
		docker logs "$(DEPLOY_CONTAINER)" --since 2m 2>&1 | tail -50 || true; \
		exit 1; \
	fi; \
	short_revision="$${local_revision:0:7}"; \
	if ! docker logs "$(DEPLOY_CONTAINER)" --since 2m 2>&1 | grep -Fq "revision=$$short_revision"; then \
		echo "Development deployment verification failed: startup log does not report revision $$short_revision."; \
		docker logs "$(DEPLOY_CONTAINER)" --since 2m 2>&1 | tail -50 || true; \
		exit 1; \
	fi; \
	echo; \
	echo "=== RECENT LOGS ==="; \
	docker logs "$(DEPLOY_CONTAINER)" --since 2m 2>&1 | tail -50 || true; \
	echo; \
	echo "=== DEVELOPMENT DEPLOYMENT COMPLETE ==="; \
	echo "Revision=$$local_revision"; \
	echo "Image=$$container_image"; \
	echo "BaseComposeImage=$(DEPLOY_IMAGE)"

deploy:
	@set -euo pipefail; \
	echo "=== PRE-DEPLOY VALIDATION ==="; \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(STABLE_BRANCH)" ]; then \
		echo "Deployment requires branch $(STABLE_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Deployment requires a clean working tree."; \
		git status --short; \
		exit 1; \
	fi; \
	echo "Refreshing origin..."; \
	git fetch origin --prune --tags; \
	local_revision="$$(git rev-parse HEAD)"; \
	origin_revision="$$(git rev-parse origin/$(STABLE_BRANCH))"; \
	if [ "$$local_revision" != "$$origin_revision" ]; then \
		echo "Local $(STABLE_BRANCH) does not match origin/$(STABLE_BRANCH)."; \
		echo "Local:  $$local_revision"; \
		echo "Origin: $$origin_revision"; \
		exit 1; \
	fi; \
	release_tag="$$(git tag --points-at HEAD --list 'v*-$(FORK_RELEASE_ID).r*' --sort=-version:refname | head -1)"; \
	if [ -z "$$release_tag" ]; then \
		echo "Refusing deployment: current $(STABLE_BRANCH) revision has no formal fork release tag."; \
		echo "Revision: $$local_revision"; \
		exit 1; \
	fi; \
	release_revision="$$(git rev-list -n 1 "$$release_tag")"; \
	if [ "$$release_revision" != "$$local_revision" ]; then \
		echo "Refusing deployment: release tag does not resolve to local $(STABLE_BRANCH)."; \
		echo "Release: $$release_tag"; \
		echo "Tag:     $$release_revision"; \
		echo "Source:  $$local_revision"; \
		exit 1; \
	fi; \
	python3 scripts/release_notes.py verify "$$release_tag" "$$local_revision" "$(FORK_RELEASE_ID)" "$(REPO)" \
		--require-workflow "$(RELEASE_WORKFLOW)"; \
	echo "Source revision: $$local_revision"; \
	echo "Release:         $$release_tag"; \
	echo; \
	echo "=== VERIFY BASE COMPOSE CONFIGURATION ==="; \
	compose_images="$$(cd "$(DEPLOY_DIR)" && COMPOSE_PROJECT_NAME="$(DEPLOY_PROJECT_NAME)" docker compose config --images "$(DEPLOY_SERVICE)")"; \
	if ! printf '%s\n' "$$compose_images" | grep -Fxq "$(DEPLOY_IMAGE)"; then \
		echo "Refusing deployment: base Compose configuration does not reference $(DEPLOY_IMAGE)."; \
		echo "Formal production deployment requires the permanent Compose configuration to use latest."; \
		printf '%s\n' "$$compose_images"; \
		exit 1; \
	fi; \
	echo "Base Compose is configured for $(DEPLOY_IMAGE)."; \
	echo; \
	echo "=== PULL IMAGE ==="; \
	docker pull "$(DEPLOY_IMAGE)"; \
	image_id="$$(docker image inspect "$(DEPLOY_IMAGE)" --format '{{.Id}}')"; \
	image_version="$$(docker run --rm --entrypoint /app/glance "$(DEPLOY_IMAGE)" --version)"; \
	echo "Image version: $$image_version"; \
	echo "Image ID:      $$image_id"; \
	if [ "$$image_version" != "$$release_tag" ]; then \
		echo "Refusing deployment: $(DEPLOY_IMAGE) does not match the formal release at local $(STABLE_BRANCH)."; \
		echo "Release: $$release_tag"; \
		echo "Image:   $$image_version"; \
		exit 1; \
	fi; \
	echo; \
	echo "=== DEPLOY ==="; \
	cd "$(DEPLOY_DIR)"; \
	COMPOSE_PROJECT_NAME="$(DEPLOY_PROJECT_NAME)" docker compose up -d --force-recreate --no-deps "$(DEPLOY_SERVICE)"; \
	echo; \
	echo "=== VERIFY CONTAINER ==="; \
	container_version=""; \
	for i in $$(seq 1 "$(DEPLOY_RETRIES)"); do \
		container_version="$$(docker exec "$(DEPLOY_CONTAINER)" /app/glance --version 2>/dev/null || true)"; \
		if [ -n "$$container_version" ]; then \
			break; \
		fi; \
		echo "Glance container not exec-ready; retrying ($$i/$(DEPLOY_RETRIES))..."; \
		sleep "$(DEPLOY_RETRY_DELAY)"; \
	done; \
	if [ -z "$$container_version" ]; then \
		echo "Deployment verification failed: container did not become exec-ready."; \
		docker logs "$(DEPLOY_CONTAINER)" --since 2m 2>&1 | tail -50 || true; \
		exit 1; \
	fi; \
	container_image="$$(docker inspect "$(DEPLOY_CONTAINER)" --format '{{.Image}}')"; \
	echo "Container version: $$container_version"; \
	echo "Container image:   $$container_image"; \
	if [ "$$container_version" != "$$release_tag" ]; then \
		echo "Deployment verification failed: container version does not match formal release."; \
		echo "Release:   $$release_tag"; \
		echo "Container: $$container_version"; \
		exit 1; \
	fi; \
	if [ "$$container_image" != "$$image_id" ]; then \
		echo "Deployment verification failed: container image does not match pulled image."; \
		echo "Pulled:    $$image_id"; \
		echo "Container: $$container_image"; \
		exit 1; \
	fi; \
	echo; \
	$(deploy_http_ready); \
	if [ "$$http_ok" -ne 1 ]; then \
		echo "Deployment verification failed: Glance did not become HTTP-ready."; \
		docker logs "$(DEPLOY_CONTAINER)" --since 2m 2>&1 | tail -50 || true; \
		exit 1; \
	fi; \
	echo; \
	echo "=== RECENT LOGS ==="; \
	docker logs "$(DEPLOY_CONTAINER)" --since 2m 2>&1 | tail -50 || true; \
	echo; \
	echo "=== DEPLOYMENT COMPLETE ==="; \
	echo "Release=$$release_tag"; \
	echo "Revision=$$local_revision"; \
	echo "Image=$$container_image"

deploy-finish:
	@set -euo pipefail; \
	$(shipping_timing); \
	branch="$$(git branch --show-current)"; \
	if [ "$$branch" != "$(STABLE_BRANCH)" ]; then \
		echo "deploy-finish requires $(STABLE_BRANCH); current branch is $$branch."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "deploy-finish requires a clean working tree."; \
		git status --short; \
		exit 1; \
	fi; \
	release_tag="$$(git tag --points-at HEAD --list 'v*-$(FORK_RELEASE_ID).r*' --sort=-version:refname | head -1)"; \
	if [ -z "$$release_tag" ]; then \
		echo "deploy-finish requires the current $(STABLE_BRANCH) revision to have a formal release tag."; \
		exit 1; \
	fi; \
	echo "=== PRODUCTION + SYNCHRONIZATION PIPELINE ==="; \
	echo "Release=$$release_tag"; \
	echo; \
	echo "=== EXPLICIT PRODUCTION DEPLOYMENT ==="; \
	stage_time "production-deploy-and-health" $(MAKE) deploy; \
	echo; \
	echo "=== PREPARE $(DEV_BRANCH) SYNCHRONIZATION ==="; \
	git fetch origin --prune; \
	git switch "$(DEV_BRANCH)"; \
	git pull --ff-only origin "$(DEV_BRANCH)"; \
	sync_body="$$(mktemp)"; \
	trap 'rm -f "$$sync_body"' EXIT; \
	printf '%s\n\n%s\n' \
		'## Summary' \
		'Synchronize the formally released stable branch back into development.' > "$$sync_body"; \
	echo; \
	echo "=== $(STABLE_BRANCH) -> $(DEV_BRANCH) ==="; \
	sync_pr="$$(gh pr list --repo "$(REPO)" --head "$(STABLE_BRANCH)" --base "$(DEV_BRANCH)" --state open --json number --jq '.[0].number // empty')"; \
	if [ -z "$$sync_pr" ]; then \
		stage_time "synchronization-pr-create" $(MAKE) sync-dev-create TITLE="Sync main back to dev after $$release_tag" BODY_FILE="$$sync_body"; \
		sync_pr="$$(python3 scripts/resolve_pr.py --repo "$(REPO)" --head "$(STABLE_BRANCH)" --base "$(DEV_BRANCH)")"; \
	else \
		echo "Reusing existing synchronization PR #$$sync_pr."; \
	fi; \
	stage_time "synchronization-finish" $(MAKE) sync-finish PR="$$sync_pr"; \
	echo; \
	echo "=== FINAL WORKFLOW VERIFICATION ==="; \
	git fetch origin --prune; \
	current="$$(git branch --show-current)"; \
	if [ "$$current" != "$(DEV_BRANCH)" ]; then \
		echo "Final verification failed: expected current branch $(DEV_BRANCH), found $$current."; \
		exit 1; \
	fi; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Final verification failed: working tree is not clean."; \
		git status --short; \
		exit 1; \
	fi; \
	if [ "$$(git rev-parse $(DEV_BRANCH))" != "$$(git rev-parse origin/$(DEV_BRANCH))" ]; then \
		echo "Final verification failed: local $(DEV_BRANCH) does not match origin/$(DEV_BRANCH)."; \
		exit 1; \
	fi; \
	if [ "$$(git rev-parse $(STABLE_BRANCH))" != "$$(git rev-parse origin/$(STABLE_BRANCH))" ]; then \
		echo "Final verification failed: local $(STABLE_BRANCH) does not match origin/$(STABLE_BRANCH)."; \
		exit 1; \
	fi; \
	if ! git merge-base --is-ancestor "$(STABLE_BRANCH)" "$(DEV_BRANCH)"; then \
		echo "Final verification failed: $(STABLE_BRANCH) is not contained in $(DEV_BRANCH)."; \
		exit 1; \
	fi; \
	container_version="$$(docker exec "$(DEPLOY_CONTAINER)" /app/glance --version 2>/dev/null || true)"; \
	if [ "$$container_version" != "$$release_tag" ]; then \
		echo "Final verification failed: production is not running $$release_tag."; \
		echo "Production: $${container_version:-unknown}"; \
		exit 1; \
	fi; \
	echo "Worktree:              clean"; \
	echo "Current branch:        $(DEV_BRANCH)"; \
	echo "Dev matches origin:    yes"; \
	echo "Main matches origin:   yes"; \
	echo "Main contained in dev: yes"; \
	echo "Production release:    $$container_version"; \
	echo "Production verified:   yes"; \
	echo; \
	stage_time "final-workflow-status" $(MAKE) workflow-status; \
	echo; \
	echo "=== WORKFLOW COMPLETE ==="

TEST_FIXTURE_SCRIPT ?= testdata/visual/fixture-server.js
TEST_FIXTURE_URL ?= http://127.0.0.1:18089/visual-test-extension
TEST_FIXTURE_PID_FILE ?= /tmp/glance-test-fixture.pid
TEST_FIXTURE_LOG ?= /tmp/glance-test-fixture.log

.PHONY: test-instance-fixture-start test-instance-fixture-stop

test-instance-fixture-start:
	@set -euo pipefail; \
	if [ -f "$(TEST_FIXTURE_PID_FILE)" ]; then \
		pid="$$(cat "$(TEST_FIXTURE_PID_FILE)")"; \
		if kill -0 "$$pid" 2>/dev/null; then \
			code="$$(curl -sS -o /dev/null -w '%{http_code}' "$(TEST_FIXTURE_URL)" 2>/dev/null || true)"; \
			if [ "$$code" = "200" ]; then \
				echo "Test fixture server is already running with PID $$pid."; \
				echo "Fixture URL=$(TEST_FIXTURE_URL)"; \
				exit 0; \
			fi; \
			echo "Stopping unhealthy test fixture server PID $$pid..."; \
			kill "$$pid" 2>/dev/null || true; \
		fi; \
		rm -f "$(TEST_FIXTURE_PID_FILE)"; \
	fi; \
	echo "=== START TEST FIXTURE SERVER ==="; \
	rm -f "$(TEST_FIXTURE_LOG)"; \
	node "$(TEST_FIXTURE_SCRIPT)" > "$(TEST_FIXTURE_LOG)" 2>&1 & \
	pid="$$!"; \
	echo "$$pid" > "$(TEST_FIXTURE_PID_FILE)"; \
	ready=0; \
	for i in $$(seq 1 50); do \
		if ! kill -0 "$$pid" 2>/dev/null; then \
			break; \
		fi; \
		code="$$(curl -sS -o /dev/null -w '%{http_code}' "$(TEST_FIXTURE_URL)" 2>/dev/null || true)"; \
		if [ "$$code" = "200" ]; then \
			ready=1; \
			break; \
		fi; \
		sleep 0.1; \
	done; \
	if [ "$$ready" -ne 1 ]; then \
		echo "Test fixture server failed to become ready."; \
		cat "$(TEST_FIXTURE_LOG)" || true; \
		kill "$$pid" 2>/dev/null || true; \
		rm -f "$(TEST_FIXTURE_PID_FILE)"; \
		exit 1; \
	fi; \
	echo "Test fixture server started."; \
	echo "PID=$$pid"; \
	echo "Fixture URL=$(TEST_FIXTURE_URL)"

test-instance-fixture-stop:
	@set -euo pipefail; \
	if [ -f "$(TEST_FIXTURE_PID_FILE)" ]; then \
		pid="$$(cat "$(TEST_FIXTURE_PID_FILE)")"; \
		if kill -0 "$$pid" 2>/dev/null; then \
			echo "Stopping test fixture server PID $$pid..."; \
			kill "$$pid" 2>/dev/null || true; \
			for i in $$(seq 1 20); do \
				if ! kill -0 "$$pid" 2>/dev/null; then \
					break; \
				fi; \
				sleep 0.1; \
			done; \
			if kill -0 "$$pid" 2>/dev/null; then \
				kill -9 "$$pid" 2>/dev/null || true; \
			fi; \
		fi; \
	fi; \
	rm -f "$(TEST_FIXTURE_PID_FILE)" "$(TEST_FIXTURE_LOG)"

test-instance-start:
	@set -euo pipefail; \
	$(MAKE) --no-print-directory test-all-stop >/dev/null; \
	python3 testdata/visual/generate-calendar.py; \
	$(MAKE) --no-print-directory test-instance-fixture-start; \
	if ss -ltn "sport = :$(TEST_PORT)" 2>/dev/null | tail -n +2 | grep -q .; then \
		echo "Test port $(TEST_PORT) is already in use."; \
		echo "Refusing to start a canonical test instance against an occupied endpoint."; \
		$(MAKE) --no-print-directory test-instance-fixture-stop; \
		exit 1; \
	fi; \
	if [ ! -f "$(TEST_CONFIG)" ]; then \
		echo "Canonical test configuration does not exist: $(TEST_CONFIG)"; \
		$(MAKE) --no-print-directory test-instance-fixture-stop; \
		exit 1; \
	fi; \
	echo "=== BUILD TEST BINARY ==="; \
	go build -ldflags "-X github.com/samcro1967/glance/internal/glance.buildRevision=$$(git rev-parse HEAD)" -o "$(TEST_BINARY)" . || { \
		$(MAKE) --no-print-directory test-instance-fixture-stop; \
		exit 1; \
	}; \
	echo; \
	echo "=== TEST CONFIG ==="; \
	echo "$(TEST_CONFIG)"; \
	echo; \
	echo "=== VALIDATE TEST CONFIG ==="; \
	"./$(TEST_BINARY)" --config "$(TEST_CONFIG)" config:validate || { \
		rm -f "$(TEST_BINARY)"; \
		$(MAKE) --no-print-directory test-instance-fixture-stop; \
		exit 1; \
	}; \
	echo; \
	echo "=== START TEST INSTANCE ==="; \
	"./$(TEST_BINARY)" --config "$(TEST_CONFIG)" > "$(TEST_LOG)" 2>&1 & \
	pid="$$!"; \
	echo "$$pid" > "$(TEST_PID_FILE)"; \
	ready=0; \
	for i in $$(seq 1 10); do \
		code="$$(curl -sS -o /dev/null -w '%{http_code}' "$(TEST_URL)/api/healthz" 2>/dev/null || true)"; \
		if [ "$$code" = "200" ]; then \
			ready=1; \
			break; \
		fi; \
		if ! kill -0 "$$pid" 2>/dev/null; then \
			break; \
		fi; \
		sleep 1; \
	done; \
	if [ "$$ready" -ne 1 ]; then \
		echo "Test instance failed to become ready."; \
		cat "$(TEST_LOG)" || true; \
		kill "$$pid" 2>/dev/null || true; \
		rm -f "$(TEST_PID_FILE)"; \
		$(MAKE) --no-print-directory test-instance-fixture-stop; \
		exit 1; \
	fi; \
	echo "Test instance started."; \
	echo "Config=$(TEST_CONFIG)"; \
	echo "PID=$$pid"; \
	echo "URL=$(TEST_URL)"; \
	echo "Fixture URL=$(TEST_FIXTURE_URL)"

test-instance-status:
	@set -euo pipefail; \
	if [ ! -f "$(TEST_PID_FILE)" ]; then \
		echo "Test instance is not running."; \
		exit 1; \
	fi; \
	pid="$$(cat "$(TEST_PID_FILE)")"; \
	if ! kill -0 "$$pid" 2>/dev/null; then \
		echo "Test instance PID $$pid is not running."; \
		exit 1; \
	fi; \
	code="$$(curl -sS -o /dev/null -w '%{http_code}' "$(TEST_URL)/" 2>/dev/null || true)"; \
	echo "Config=$(TEST_CONFIG)"; \
	echo "PID=$$pid"; \
	echo "URL=$(TEST_URL)"; \
	echo "HTTP=$${code:-unavailable}"; \
	fixture_code="$$(curl -sS -o /dev/null -w '%{http_code}' "$(TEST_FIXTURE_URL)" 2>/dev/null || true)"; \
	if [ -f "$(TEST_FIXTURE_PID_FILE)" ]; then \
		fixture_pid="$$(cat "$(TEST_FIXTURE_PID_FILE)")"; \
	else \
		fixture_pid="unavailable"; \
	fi; \
	echo "Fixture PID=$$fixture_pid"; \
	echo "Fixture URL=$(TEST_FIXTURE_URL)"; \
	echo "Fixture HTTP=$${fixture_code:-unavailable}"

test-instance-stop:
	@set -euo pipefail; \
	if [ -f "$(TEST_PID_FILE)" ]; then \
		pid="$$(cat "$(TEST_PID_FILE)")"; \
		if kill -0 "$$pid" 2>/dev/null; then \
			echo "Stopping test instance PID $$pid..."; \
			kill "$$pid"; \
			for i in $$(seq 1 10); do \
				if ! kill -0 "$$pid" 2>/dev/null; then \
					break; \
				fi; \
				sleep 1; \
			done; \
		fi; \
	fi; \
	rm -f testdata/visual/generated-calendar.ics; \
	rm -f "$(TEST_PID_FILE)" "$(TEST_BINARY)" "$(TEST_LOG)"; \
	$(MAKE) --no-print-directory test-instance-fixture-stop; \
	echo "Test instance stopped and runtime artifacts removed."; \
	echo "Preserved $(TEST_CONFIG)."

test-instance-restart:
	@$(MAKE) --no-print-directory test-instance-start

.PHONY: test-prod-start test-prod-restart test-prod-config-refresh test-prod-status test-prod-stop

.glance-test-prod-config-tool: Makefile scripts/testprodconfig/main.go go.mod go.sum $(wildcard third_party/yaml.v3/go.mod third_party/yaml.v3/*.go)
	@set -euo pipefail; \
	temporary="$$(mktemp "$@.XXXXXX")"; \
	trap 'rm -f "$$temporary"' EXIT; \
	$(call validation_stage,production-config-tool-build) go build -o "$$temporary" ./scripts/testprodconfig; \
	mv -f -- "$$temporary" "$@"

test-prod-config-refresh: .glance-test-prod-config-tool
	@set -euo pipefail; \
	if ! docker inspect "$(TEST_PROD_CONTAINER)" >/dev/null 2>&1; then \
		echo "Production-runtime test container is not running: $(TEST_PROD_CONTAINER)"; \
		exit 1; \
	fi; \
	config_override="$(TEST_PROD_CONFIG_DIR)/config"; \
	isolated="$$(docker inspect "$(TEST_PROD_CONTAINER)" --format '{{index .Config.Labels "com.glance.test.editor-isolation"}}')"; \
	if [ "$$isolated" != "true" ]; then \
		echo "Production-runtime refresh requires an isolated test container."; exit 1; \
	fi; \
	config_file="$$config_override/glance.yml"; \
	if [ ! -d "$$config_override" ] || [ ! -f "$$config_file" ]; then \
		echo "Production-runtime test config override is unavailable: $$config_override"; \
		exit 1; \
	fi; \
	config_source="$$(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{range .Mounts}}{{if eq .Destination "/app/config"}}{{println .Source}}{{end}}{{end}}')"; \
	if [ -z "$$config_source" ] || [ ! -d "$$config_source" ]; then \
		echo "Runtime reference does not have a usable /app/config bind mount."; \
		exit 1; \
	fi; \
	config_source="$$(realpath -- "$$config_source")"; \
	config_override="$$(realpath -- "$$config_override")"; \
	case "$$config_override/" in \
		"$$config_source/"*) echo "Test config must be isolated from the production config directory."; exit 1;; \
	esac; \
	case "$$config_source/" in \
		"$$config_override/"*) echo "Test config must be isolated from the production config directory."; exit 1;; \
	esac; \
	root_source="$$config_source/glance.yml"; \
	replacement_args=(); \
		reference_id="$$(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{.Id}}')"; \
		test_id="$$(docker inspect "$(TEST_PROD_CONTAINER)" --format '{{.Id}}')"; \
		running="$$(docker inspect "$(TEST_PROD_CONTAINER)" --format '{{.State.Running}}')"; \
		if [ -z "$$reference_id" ] || [ -z "$$test_id" ] || [ "$$reference_id" = "$$test_id" ] || [ "$$running" != true ]; then \
			echo "Replacement refresh requires a distinct running isolated editor container."; exit 1; \
		fi; \
		private_root="$$(realpath -m -- "$(TEST_PROD_CONFIG_DIR)")"; \
		if [ "$$config_override" != "$$private_root/config" ] || [ ! -d "$$private_root/recovery" ] || \
			[ "$$(realpath -- "$$private_root/recovery")" != "$$private_root/recovery" ]; then \
			echo "The isolated editor requires private configuration and recovery directories."; exit 1; \
		fi; \
		mount_sources="$$(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{range .Mounts}}{{println .Source}}{{end}}')"; \
		while IFS= read -r source; do \
			[ -n "$$source" ] || continue; \
			source="$$(realpath -m -- "$$source")"; \
			if [ "$$source" = "/" ] || [ "$$private_root" = "/" ]; then \
				echo "Test storage intersects a reference mount."; exit 1; \
			fi; \
			case "$$private_root/" in "$$source/"*) echo "Test storage intersects a reference mount."; exit 1;; esac; \
			case "$$source/" in "$$private_root/"*) echo "Test storage intersects a reference mount."; exit 1;; esac; \
		done <<< "$$mount_sources"; \
		test_config_mount="$$(docker inspect "$(TEST_PROD_CONTAINER)" --format '{{range .Mounts}}{{if and (eq .Destination "/app/config") (eq .Type "bind") .RW}}{{.Source}}{{end}}{{end}}')"; \
		test_recovery_mount="$$(docker inspect "$(TEST_PROD_CONTAINER)" --format '{{range .Mounts}}{{if and (eq .Destination "/app/config-editor-recovery") (eq .Type "bind") .RW}}{{.Source}}{{end}}{{end}}')"; \
		if [ "$$test_config_mount" != "$$config_override" ] || [ "$$test_recovery_mount" != "$$private_root/recovery" ]; then \
			echo "The isolated test mounts do not match the generated directory."; exit 1; \
		fi; \
		root_source="$$private_root/baseline.yml"; \
		lock="$$private_root/recovery/transaction.lock"; \
		if [ ! -f "$$root_source" ] || [ -L "$$root_source" ] || [ ! -f "$$lock" ] || [ -L "$$lock" ]; then \
			echo "The isolated editor requires its private baseline and transaction lock."; exit 1; \
		fi; \
		umask 077; \
		exec 9<>"$$lock"; \
		flock -n 9 || { echo "Configuration is being updated; retry refresh after Apply finishes."; exit 1; }; \
		replacement_args+=(--allow-replacements); \
	overlay_args=(); \
	if [ -n "$(TEST_PROD_CONFIG_APPEND_FILE)" ]; then \
		if [ ! -f "$(TEST_PROD_CONFIG_APPEND_FILE)" ]; then \
			echo "Test overlay does not exist or is not a regular file: $(TEST_PROD_CONFIG_APPEND_FILE)" >&2; exit 1; \
		fi; \
		overlay_args+=(--overlay "$(TEST_PROD_CONFIG_APPEND_FILE)"); \
	fi; \
	python3 scripts/prepare_test_prod_config.py \
		--source "$$root_source" \
		--destination "$$config_file" \
		--frontend-diagnostics "$(TEST_FRONTEND_DIAGNOSTICS)" \
		--https "$(TEST_PROD_HTTPS)" --proxied "$(TEST_PROD_PROXIED)" \
		--resource-proxy-origins "$${TEST_PROD_RESOURCE_PROXY_ORIGINS:-}" \
		"$${overlay_args[@]}" "$${replacement_args[@]}"; \
	echo "Refreshed $$config_file; running test instance will process the filesystem change."

test-prod-start: .glance-test-prod-config-tool
	@set -euo pipefail; \
	if [ "$(TEST_FRONTEND_DIAGNOSTICS)" != "false" ] && [ "$(TEST_FRONTEND_DIAGNOSTICS)" != "true" ]; then \
		echo "TEST_FRONTEND_DIAGNOSTICS must be true or false."; \
		exit 1; \
	fi; \
	if [ "$(TEST_PROD_HTTPS)" != "false" ] && [ "$(TEST_PROD_HTTPS)" != "true" ]; then \
		echo "TEST_PROD_HTTPS must be true or false."; \
		exit 1; \
	fi; \
	if [ "$(TEST_PROD_PROXIED)" != "false" ] && [ "$(TEST_PROD_PROXIED)" != "true" ]; then \
		echo "TEST_PROD_PROXIED must be true or false."; \
		exit 1; \
	fi; \
	if [ -z "$(TEST_RUNTIME_CONTAINER)" ]; then \
		echo "TEST_RUNTIME_CONTAINER is required."; \
		echo "Example: make test-prod-start TEST_RUNTIME_CONTAINER=glance"; \
		exit 1; \
	fi; \
	if ! docker inspect "$(TEST_RUNTIME_CONTAINER)" >/dev/null 2>&1; then \
		echo "Runtime reference container does not exist: $(TEST_RUNTIME_CONTAINER)"; \
		exit 1; \
	fi; \
		if [ "$$(id -u)" -eq 0 ]; then \
			echo "Production-runtime isolation requires a non-root operator."; exit 1; \
		fi; \
		reference_id="$$(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{.Id}}')"; \
		current_id="$$(docker inspect "$(TEST_PROD_CONTAINER)" --format '{{.Id}}' 2>/dev/null || true)"; \
		if [ "$$reference_id" = "$$current_id" ]; then \
			echo "The isolated test container cannot be the runtime reference."; exit 1; \
		fi; \
		private_root="$$(realpath -m -- "$(TEST_PROD_CONFIG_DIR)")"; \
		mount_sources="$$(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{range .Mounts}}{{println .Source}}{{end}}')"; \
		while IFS= read -r source; do \
			[ -n "$$source" ] || continue; \
			source="$$(realpath -m -- "$$source")"; \
			if [ "$$source" = "/" ] || [ "$$private_root" = "/" ]; then \
				echo "Test storage intersects a reference mount."; exit 1; \
			fi; \
			case "$$private_root/" in "$$source/"*) echo "Test storage intersects a reference mount."; exit 1;; esac; \
			case "$$source/" in "$$private_root/"*) echo "Test storage intersects a reference mount."; exit 1;; esac; \
		done <<< "$$mount_sources"; \
		$(MAKE) --no-print-directory test-prod-stop >/dev/null; \
	echo "=== START WITH PRODUCTION RUNTIME ==="; \
	config_override=""; \
	generated_dir=""; \
	test_started=false; \
	cleanup_config_override() { \
		if [ "$$test_started" = "true" ]; then \
			docker rm -f "$(TEST_PROD_CONTAINER)" >/dev/null || true; \
		fi; \
		if [ -n "$$generated_dir" ]; then \
			rm -rf -- "$$generated_dir"; \
		fi; \
	}; \
	trap cleanup_config_override EXIT; \
		config_source="$$(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{range .Mounts}}{{if eq .Destination "/app/config"}}{{println .Source}}{{end}}{{end}}')"; \
		if [ -z "$$config_source" ] || [ ! -d "$$config_source" ]; then \
			echo "Runtime reference does not have a usable /app/config bind mount."; \
			exit 1; \
		fi; \
		generated_dir="$(TEST_PROD_CONFIG_DIR)"; \
		config_override="$$generated_dir"; \
		root_source="$$config_source/glance.yml"; \
		rm -rf -- "$$generated_dir"; \
			umask 077; \
			config_override="$$generated_dir/config"; \
			mkdir -p -- "$$config_override" "$$generated_dir/recovery"; \
			chmod 00700 "$$generated_dir" "$$generated_dir/recovery"; \
			: > "$$generated_dir/recovery/transaction.lock"; \
			cp -R --preserve=links -- "$$config_source"/. "$$config_override"/; \
			dotenv_source="$$(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{range .Mounts}}{{if eq .Destination "/app/config/.env"}}{{println .Source}}{{end}}{{end}}')"; \
			if [ -n "$$dotenv_source" ]; then \
				rm -f -- "$$config_override/.env"; \
				install -m 0600 -- "$$dotenv_source" "$$config_override/.env"; \
			fi; \
			find "$$config_override" -type f -exec chmod 0600 {} +; \
			find "$$config_override" -type d -exec chmod 00700 {} +; \
			install -m 0600 -- "$$root_source" "$$generated_dir/baseline.yml"; \
			root_source="$$generated_dir/baseline.yml"; \
		config_file="$$config_override/glance.yml"; \
		overlay_args=(--allow-replacements); \
		if [ -n "$(TEST_PROD_CONFIG_APPEND_FILE)" ]; then \
			if [ ! -f "$(TEST_PROD_CONFIG_APPEND_FILE)" ]; then \
				echo "Test overlay does not exist or is not a regular file: $(TEST_PROD_CONFIG_APPEND_FILE)" >&2; exit 1; \
			fi; \
			overlay_args+=(--overlay "$(TEST_PROD_CONFIG_APPEND_FILE)"); \
		fi; \
		python3 scripts/prepare_test_prod_config.py \
			--source "$$root_source" \
			--destination "$$config_file" \
			--frontend-diagnostics "$(TEST_FRONTEND_DIAGNOSTICS)" \
			--https "$(TEST_PROD_HTTPS)" --proxied "$(TEST_PROD_PROXIED)" \
			--resource-proxy-origins "$${TEST_PROD_RESOURCE_PROXY_ORIGINS:-}" \
			"$${overlay_args[@]}"; \
	declare -a env_args=() mount_args=() network_args=() sysctl_args=() isolation_args=(); \
	while IFS= read -r entry; do \
		[ -n "$$entry" ] || continue; \
		key="$${entry%%=*}"; \
		value="$${entry#*=}"; \
		printf -v "$$key" "%s" "$$value"; \
		export "$$key"; \
		env_args+=(-e "$$key"); \
	done < <(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format "{{range .Config.Env}}{{println .}}{{end}}"); \
	for key in $(TEST_PROD_EXTRA_ENV); do \
		[ -n "$$key" ] || continue; \
		if [ -z "$${!key+x}" ]; then \
			echo "Requested test environment variable is not set: $$key"; \
			exit 1; \
		fi; \
		env_args+=(-e "$$key"); \
	done; \
	while IFS=$$'\t' read -r type source destination rw; do \
		[ -n "$$destination" ] || continue; \
			case "$$type:$$destination" in \
				bind:/app/assets) \
					mount_args+=(--mount "type=bind,src=$$source,dst=$$destination,readonly,bind-propagation=rprivate,bind-recursive=readonly");; \
				bind:/etc/localtime|bind:/etc/timezone) \
					mount_args+=(--mount "type=bind,src=$$source,dst=$$destination,readonly");; \
			esac; \
	done < <(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format "{{range .Mounts}}{{printf \"%s\\t%s\\t%s\\t%t\\n\" .Type .Source .Destination .RW}}{{end}}"); \
		isolation_args+=(--user "$$(id -u):$$(id -g)" --cap-drop ALL --security-opt no-new-privileges \
			--label com.glance.test.editor-isolation=true); \
		mount_args+=(--mount "type=bind,src=$$(realpath -- "$$config_override"),dst=/app/config" \
			--mount "type=bind,src=$$(realpath -- "$$generated_dir/recovery"),dst=/app/config-editor-recovery"); \
	while IFS= read -r network; do \
		[ -n "$$network" ] || continue; \
		network_args+=(--network "$$network"); \
	done < <(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{range $$name, $$network := .NetworkSettings.Networks}}{{println $$name}}{{end}}'); \
	while IFS= read -r sysctl; do \
		[ -n "$$sysctl" ] || continue; \
		sysctl_args+=(--sysctl "$$sysctl"); \
	done < <(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{range $$key, $$value := .HostConfig.Sysctls}}{{printf "%s=%s\n" $$key $$value}}{{end}}'); \
	echo "=== BUILD CURRENT SOURCE TEST IMAGE ==="; \
	docker build --build-arg BUILD_REVISION="$$(git rev-parse HEAD)" -t "$(TEST_PROD_IMAGE)" .; \
	image_id="$$(docker image inspect "$(TEST_PROD_IMAGE)" --format "{{.Id}}")"; \
	echo "Image ID: $$image_id"; \
	echo; \
	docker run -d \
		--name "$(TEST_PROD_CONTAINER)" \
		--hostname "$(TEST_PROD_CONTAINER)" \
		--restart=no \
		-p "$(TEST_CONTAINER_PORT):8080" \
		"$${isolation_args[@]}" \
		"$${env_args[@]}" \
		"$${mount_args[@]}" \
		"$${network_args[@]}" \
		"$${sysctl_args[@]}" \
		"$(TEST_PROD_IMAGE)" >/dev/null; \
	test_started=true; \
	ready=0; \
	for attempt in $$(seq 1 20); do \
		code="$$(curl -sS -o /dev/null -w "%{http_code}" "$(TEST_CONTAINER_URL)/" 2>/dev/null || true)"; \
		if [ "$$code" = "200" ] || [ "$$code" = "302" ] || [ "$$code" = "303" ]; then \
			ready=1; \
			break; \
		fi; \
		if [ "$$(docker inspect "$(TEST_PROD_CONTAINER)" --format "{{.State.Running}}" 2>/dev/null || true)" != "true" ]; then \
			break; \
		fi; \
		sleep 1; \
	done; \
	if [ "$$ready" -ne 1 ]; then \
		echo "Production-runtime test failed to become ready (HTTP $${code:-unknown})."; \
		docker inspect "$(TEST_PROD_CONTAINER)" --format "Status={{.State.Status}} ExitCode={{.State.ExitCode}} OOMKilled={{.State.OOMKilled}} RestartCount={{.RestartCount}}" || true; \
		echo "=== STARTUP ERRORS ==="; \
		docker logs "$(TEST_PROD_CONTAINER)" 2>&1 | grep -Ei "error|fatal|panic|denied|failed|invalid" || true; \
		echo "=== RECENT STARTUP LOGS ==="; \
		docker logs --tail 80 "$(TEST_PROD_CONTAINER)" 2>&1 || true; \
		exit 1; \
	fi; \
	container_image="$$(docker inspect "$(TEST_PROD_CONTAINER)" --format "{{.Image}}")"; \
	if [ "$$container_image" != "$$image_id" ]; then \
		echo "Production-runtime container image mismatch."; \
		echo "Built:     $$image_id"; \
		echo "Container: $$container_image"; \
		exit 1; \
	fi; \
	if [ -n "$$config_override" ]; then \
		trap - EXIT; \
	fi; \
	echo "Production-runtime test started."; \
	echo "Mode=current source + production runtime"; \
	echo "Frontend diagnostics=$(TEST_FRONTEND_DIAGNOSTICS)"; \
	echo "Runtime reference=$(TEST_RUNTIME_CONTAINER)"; \
	echo "Container=$(TEST_PROD_CONTAINER)"; \
	echo "Image=$(TEST_PROD_IMAGE)"; \
	echo "URL=$(TEST_CONTAINER_URL)"

test-prod-status:
	@set -euo pipefail; \
	if ! docker inspect "$(TEST_PROD_CONTAINER)" >/dev/null 2>&1; then \
		echo "Production-runtime test container does not exist."; \
		exit 1; \
	fi; \
	state="$$(docker inspect "$(TEST_PROD_CONTAINER)" --format "{{.State.Status}}")"; \
	isolated="$$(docker inspect "$(TEST_PROD_CONTAINER)" --format '{{index .Config.Labels "com.glance.test.editor-isolation"}}')"; \
	image="$$(docker inspect "$(TEST_PROD_CONTAINER)" --format "{{.Config.Image}}")"; \
	code="$$(curl -sS -o /dev/null -w "%{http_code}" "$(TEST_CONTAINER_URL)/" 2>/dev/null || true)"; \
	echo "Mode=current source + production runtime"; \
	echo "Container=$(TEST_PROD_CONTAINER)"; \
	echo "Image=$$image"; \
	echo "State=$$state"; \
	echo "Editor isolation=$$isolated"; \
	echo "URL=$(TEST_CONTAINER_URL)"; \
	echo "HTTP=$${code:-unavailable}"

test-prod-stop:
	@set -euo pipefail; \
	if docker inspect "$(TEST_PROD_CONTAINER)" >/dev/null 2>&1; then \
		docker rm -f "$(TEST_PROD_CONTAINER)" >/dev/null; \
		echo "Removed container $(TEST_PROD_CONTAINER)."; \
	else \
		echo "Production-runtime test container is not present."; \
	fi; \
	if docker image inspect "$(TEST_PROD_IMAGE)" >/dev/null 2>&1; then \
		docker image rm "$(TEST_PROD_IMAGE)" >/dev/null; \
		echo "Removed image $(TEST_PROD_IMAGE)."; \
	fi; \
	rm -rf "$(TEST_PROD_CONFIG_DIR)"

test-prod-restart:
	@$(MAKE) --no-print-directory test-prod-start TEST_FRONTEND_DIAGNOSTICS=$(TEST_FRONTEND_DIAGNOSTICS) TEST_PROD_HTTPS=$(TEST_PROD_HTTPS) TEST_PROD_PROXIED=$(TEST_PROD_PROXIED)

.PHONY: test-prod-editor-acceptance
test-prod-editor-acceptance:
	@node testdata/visual/config-editor-browser.js --production-derived "$(TEST_PROD_CONFIG_DIR)" "$(TEST_PROD_CONTAINER)" "$(TEST_RUNTIME_CONTAINER)" "$(TEST_CONTAINER_URL)"

.PHONY: test-all-stop

test-all-stop:
	@echo "=== STOP ALL DEVELOPMENT/TEST RUNTIMES ==="
	@$(MAKE) --no-print-directory test-instance-stop
	@$(MAKE) --no-print-directory test-prod-stop
	@$(MAKE) --no-print-directory test-container-stop
	@echo "All Makefile-managed development/test runtimes are stopped."

.PHONY: performance-runtime frontend-diagnostic pprof-capture pprof-summary

performance-runtime:
	@set -euo pipefail; \
	log=$$(mktemp /tmp/glance-performance-browser.XXXXXX.log); \
	browser_pid=""; \
	cleanup() { \
		if [ -n "$$browser_pid" ] && kill -0 "$$browser_pid" >/dev/null 2>&1; then \
			kill "$$browser_pid" >/dev/null 2>&1 || true; \
			wait "$$browser_pid" >/dev/null 2>&1 || true; \
		fi; \
		$(MAKE) --no-print-directory test-prod-stop >/dev/null 2>&1 || true; \
		rm -f "$$log"; \
	}; \
	trap cleanup EXIT INT TERM; \
	echo "=== PRODUCTION-REPRESENTATIVE PERFORMANCE ==="; \
	$(MAKE) --no-print-directory test-prod-stop >/dev/null; \
	$(MAKE) --no-print-directory test-prod-start \
		TEST_FRONTEND_DIAGNOSTICS=true; \
	GLANCE_PERFORMANCE_PAGE="$(PAGE)" \
	GLANCE_PERFORMANCE_DASHBOARD="$(DASHBOARD)" \
	GLANCE_PERFORMANCE_USERNAME="$(PERFORMANCE_USERNAME)" \
	GLANCE_PERFORMANCE_PASSWORD="$(PERFORMANCE_PASSWORD)" \
	node testdata/visual/performance.js >"$$log" 2>&1 & \
	browser_pid=$$!; \
	deadline=$$(( $$(date +%s) + 45 )); \
	while ! grep -q "^PERFORMANCE_BROWSER_READY$$" "$$log"; do \
		if ! kill -0 "$$browser_pid" >/dev/null 2>&1; then \
			echo "Performance browser exited before becoming ready."; \
			cat "$$log"; \
			exit 1; \
		fi; \
		if [ "$$(date +%s)" -ge "$$deadline" ]; then \
			echo "Timed out waiting for performance browser readiness."; \
			cat "$$log"; \
			exit 1; \
		fi; \
		sleep 0.25; \
	done; \
	cat "$$log"; \
	$(MAKE) --no-print-directory frontend-diagnostic COMMAND=performance-snapshot; \
	kill -USR1 "$$browser_pid"; \
	deadline=$$(( $$(date +%s) + 10 )); \
	while ! grep -q "^PERFORMANCE_BACKEND_DIAGNOSTICS_COMPLETE$$" "$$log"; do \
		if ! kill -0 "$$browser_pid" >/dev/null 2>&1; then \
			echo "Performance browser exited before backend diagnostics completed."; \
			cat "$$log"; \
			exit 1; \
		fi; \
		if [ "$$(date +%s)" -ge "$$deadline" ]; then \
			echo "Timed out waiting for backend performance diagnostics."; \
			cat "$$log"; \
			exit 1; \
		fi; \
		sleep 0.25; \
	done; \
	sed -n "/^=== CORRELATED BACKEND DIAGNOSTICS ===$$/,/^PERFORMANCE_BACKEND_DIAGNOSTICS_COMPLETE$$/p" "$$log"; \
	kill "$$browser_pid" >/dev/null 2>&1 || true; \
	wait "$$browser_pid"; \
	browser_pid=""; \
	echo; \
	echo "Performance runtime measurement complete for PAGE=$(PAGE)."

frontend-diagnostic:
	@set -euo pipefail; \
	case "$(COMMAND)" in \
		performance-snapshot) completion="performance_snapshot_complete"; timeout=10 ;; \
		long-task-capture) completion="long_task_capture_complete long_task_capture_unsupported long_task_capture_error"; timeout=40 ;; \
		runtime-state) completion="runtime_state"; timeout=10 ;; \
		*) \
			echo "Unsupported COMMAND=$(COMMAND)."; \
			echo "Supported: performance-snapshot long-task-capture runtime-state"; \
			exit 1; \
			;; \
	esac; \
	if ! docker inspect "$(TEST_PROD_CONTAINER)" >/dev/null 2>&1; then \
		echo "Production-runtime test container does not exist."; \
		echo "Start it with TEST_FRONTEND_DIAGNOSTICS=true first."; \
		exit 1; \
	fi; \
	if [ "$$(docker inspect "$(TEST_PROD_CONTAINER)" --format "{{.State.Running}}")" != "true" ]; then \
		echo "Production-runtime test container is not running."; \
		exit 1; \
	fi; \
	base="http://127.0.0.1:6060/debug/frontend-diagnostics"; \
	echo "Publishing frontend diagnostic command: $(COMMAND)"; \
	response="$$(docker exec "$(TEST_PROD_CONTAINER)" wget -qO- --post-data="" "$$base/$(COMMAND)")" || { \
		echo "Frontend diagnostics are not available in $(TEST_PROD_CONTAINER)."; \
		echo "Restart with TEST_FRONTEND_DIAGNOSTICS=true."; \
		exit 1; \
	}; \
	command_id="$$(RESPONSE="$$response" python3 -c 'import json, os; print(json.loads(os.environ["RESPONSE"])["id"])')"; \
	echo "Command ID: $$command_id"; \
	result_url="$$base/results/$$command_id"; \
	deadline=$$(( $$(date +%s) + timeout )); \
	while :; do \
		results="$$(docker exec "$(TEST_PROD_CONTAINER)" wget -qO- "$$result_url")" || { \
			echo "Failed to retrieve frontend diagnostic results for command $$command_id."; \
			exit 1; \
		}; \
		if RESULTS="$$results" COMPLETION="$$completion" python3 -c 'import json, os, sys; data=json.loads(os.environ["RESULTS"]); sys.exit(0 if any(item.get("Event", {}).get("event") in os.environ["COMPLETION"].split() for item in data) else 1)'; then \
			break; \
		fi; \
		if [ "$$(date +%s)" -ge "$$deadline" ]; then \
			echo "Timed out waiting for $$completion for command $$command_id."; \
			echo "$$results"; \
			exit 1; \
		fi; \
		sleep 0.25; \
	done; \
	echo; \
	echo "=== FRONTEND DIAGNOSTIC RESULTS ==="; \
	RESULTS="$$results" python3 -c 'import json, os; data=json.loads(os.environ["RESULTS"]); [print(json.dumps(item.get("Event", {}), sort_keys=True)) for item in data]'

pprof-capture:
	@set -euo pipefail; \
	case "$(PROFILE)" in \
		cpu|heap|allocs|goroutine|mutex|block|threadcreate) ;; \
		*) \
			echo "Unsupported PROFILE=$(PROFILE)."; \
			echo "Supported: cpu heap allocs goroutine mutex block threadcreate"; \
			exit 1; \
			;; \
	esac; \
	if ! docker inspect "$(TEST_PROD_CONTAINER)" >/dev/null 2>&1; then \
		echo "Production-runtime test container does not exist."; \
		echo "Start it with TEST_FRONTEND_DIAGNOSTICS=true first."; \
		exit 1; \
	fi; \
	if [ "$$(docker inspect "$(TEST_PROD_CONTAINER)" --format "{{.State.Running}}")" != "true" ]; then \
		echo "Production-runtime test container is not running."; \
		exit 1; \
	fi; \
	if ! docker exec "$(TEST_PROD_CONTAINER)" wget -qO /dev/null "http://127.0.0.1:6060/debug/pprof/"; then \
		echo "Profiling is not available in $(TEST_PROD_CONTAINER)."; \
		echo "Restart with TEST_FRONTEND_DIAGNOSTICS=true."; \
		exit 1; \
	fi; \
	mkdir -p "$(PPROF_DIR)"; \
	timestamp="$$(date +%Y%m%d-%H%M%S)"; \
	output="$(PPROF_DIR)/$(PROFILE)-$$timestamp.pprof"; \
	container_output="/tmp/glance-$(PROFILE)-$$timestamp.pprof"; \
	if [ "$(PROFILE)" = "cpu" ]; then \
		case "$(PPROF_SECONDS)" in \
			""|*[!0-9]*) echo "PPROF_SECONDS must be a positive integer."; exit 1 ;; \
		esac; \
		if [ "$(PPROF_SECONDS)" -lt 1 ]; then \
			echo "PPROF_SECONDS must be a positive integer."; \
			exit 1; \
		fi; \
		url="http://127.0.0.1:6060/debug/pprof/profile?seconds=$(PPROF_SECONDS)"; \
	else \
		url="http://127.0.0.1:6060/debug/pprof/$(PROFILE)"; \
	fi; \
	echo "Capturing $(PROFILE) profile from $(TEST_PROD_CONTAINER)..."; \
	docker exec "$(TEST_PROD_CONTAINER)" wget -qO "$$container_output" "$$url"; \
	docker cp "$(TEST_PROD_CONTAINER):$$container_output" "$$output" >/dev/null; \
	docker exec "$(TEST_PROD_CONTAINER)" rm -f "$$container_output"; \
	if [ ! -s "$$output" ]; then \
		echo "Captured profile is empty: $$output"; \
		rm -f "$$output"; \
		exit 1; \
	fi; \
	echo "Profile: $$output"; \
	wc -c "$$output"

pprof-summary:
	@set -euo pipefail; \
	case "$(PROFILE)" in \
		cpu|heap|allocs|goroutine|mutex|block|threadcreate) ;; \
		*) \
			echo "Unsupported PROFILE=$(PROFILE)."; \
			exit 1; \
			;; \
	esac; \
	profile="$$(ls -1t "$(PPROF_DIR)/$(PROFILE)-"*.pprof 2>/dev/null | head -1 || true)"; \
	if [ -z "$$profile" ]; then \
		echo "No captured $(PROFILE) profile found in $(PPROF_DIR)."; \
		exit 1; \
	fi; \
	echo "Profile: $$profile"; \
	go tool pprof -top "$$profile"

.PHONY: test-container-start test-container-restart test-container-status test-container-stop

test-container-start:
	@set -euo pipefail; \
	if [ -z "$(TEST_RUNTIME_CONTAINER)" ]; then \
		echo "TEST_RUNTIME_CONTAINER is required."; \
		echo "Example: make test-container-start TEST_RUNTIME_CONTAINER=<container>"; \
		exit 1; \
	fi; \
	if ! docker inspect "$(TEST_RUNTIME_CONTAINER)" >/dev/null 2>&1; then \
		echo "Runtime reference container does not exist: $(TEST_RUNTIME_CONTAINER)"; \
		exit 1; \
	fi; \
	$(MAKE) --no-print-directory test-all-stop >/dev/null; \
	echo "=== VERIFY DEVELOPMENT IMAGE ==="; \
	git fetch origin --prune; \
	dev_revision="$$(git rev-parse origin/$(DEV_BRANCH))"; \
	run_id="$$(gh run list \
		--repo "$(REPO)" \
		--workflow "$(IMAGE_WORKFLOW)" \
		--branch "$(DEV_BRANCH)" \
		--limit 20 \
		--json databaseId,headSha,status,conclusion \
		--jq '.[] | select(.headSha == "'"$$dev_revision"'" and .status == "completed" and .conclusion == "success") | .databaseId' \
		| head -1)"; \
	if [ -z "$$run_id" ]; then \
		echo "Refusing container test: no successful dev image build found for $$dev_revision."; \
		echo "Run make image-watch after the dev image workflow starts."; \
		exit 1; \
	fi; \
	echo "Dev revision: $$dev_revision"; \
	echo "Image run:    $$run_id"; \
	echo; \
	echo "=== PULL DEVELOPMENT IMAGE ==="; \
	docker pull "$(TEST_CONTAINER_IMAGE)"; \
	image_id="$$(docker image inspect "$(TEST_CONTAINER_IMAGE)" --format '{{.Id}}')"; \
	image_version="$$(docker run --rm --entrypoint /app/glance "$(TEST_CONTAINER_IMAGE)" --version)"; \
	echo "Image version: $$image_version"; \
	echo "Image ID:      $$image_id"; \
	if [ "$$image_version" != "dev" ]; then \
		echo "Refusing container test: $(TEST_CONTAINER_IMAGE) does not identify as dev."; \
		exit 1; \
	fi; \
	echo; \
	echo "=== START TEST CONTAINER ==="; \
	declare -a env_args mount_args network_args sysctl_args; \
	while IFS= read -r entry; do \
		[ -n "$$entry" ] || continue; \
		key="$${entry%%=*}"; \
		value="$${entry#*=}"; \
		printf -v "$$key" '%s' "$$value"; \
		export "$$key"; \
		env_args+=(-e "$$key"); \
	done < <(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{range .Config.Env}}{{println .}}{{end}}'); \
	while IFS=$$'\t' read -r type source destination rw; do \
		[ -n "$$destination" ] || continue; \
		case "$$type" in \
			bind) \
				if [ "$$rw" = "false" ]; then \
					mount_args+=(-v "$${source}:$${destination}:ro"); \
				else \
					mount_args+=(-v "$${source}:$${destination}"); \
				fi \
				;; \
		esac; \
	done < <(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{range .Mounts}}{{printf "%s\t%s\t%s\t%t\n" .Type .Source .Destination .RW}}{{end}}'); \
	while IFS= read -r network; do \
		[ -n "$$network" ] || continue; \
		network_args+=(--network "$$network"); \
	done < <(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{range $$name, $$network := .NetworkSettings.Networks}}{{println $$name}}{{end}}'); \
	while IFS= read -r sysctl; do \
		[ -n "$$sysctl" ] || continue; \
		sysctl_args+=(--sysctl "$$sysctl"); \
	done < <(docker inspect "$(TEST_RUNTIME_CONTAINER)" --format '{{range $$key, $$value := .HostConfig.Sysctls}}{{printf "%s=%s\n" $$key $$value}}{{end}}'); \
	docker run -d \
		--name "$(TEST_CONTAINER)" \
		--hostname "$(TEST_CONTAINER)" \
		--restart=no \
		-p "$(TEST_CONTAINER_PORT):8080" \
		"$${env_args[@]}" \
		"$${mount_args[@]}" \
		"$${network_args[@]}" \
		"$${sysctl_args[@]}" \
		"$(TEST_CONTAINER_IMAGE)" >/dev/null; \
	ready=0; \
	for attempt in $$(seq 1 20); do \
		code="$$(curl -sS -o /dev/null -w '%{http_code}' "$(TEST_CONTAINER_URL)/" 2>/dev/null || true)"; \
		if [ "$$code" = "200" ] || [ "$$code" = "302" ]; then \
			ready=1; \
			break; \
		fi; \
		if [ "$$(docker inspect "$(TEST_CONTAINER)" --format '{{.State.Running}}' 2>/dev/null || true)" != "true" ]; then \
			break; \
		fi; \
		sleep 1; \
	done; \
	if [ "$$ready" -ne 1 ]; then \
		echo "Test container failed to become ready."; \
		docker logs --tail 80 "$(TEST_CONTAINER)" 2>&1 || true; \
		exit 1; \
	fi; \
	short_revision="$${dev_revision:0:7}"; \
	if ! docker logs "$(TEST_CONTAINER)" 2>&1 | grep -Fq "revision=$$short_revision"; then \
		echo "Test container revision does not match origin/$(DEV_BRANCH): $$short_revision"; \
		docker logs --tail 80 "$(TEST_CONTAINER)" 2>&1 || true; \
		exit 1; \
	fi; \
	container_image="$$(docker inspect "$(TEST_CONTAINER)" --format '{{.Image}}')"; \
	if [ "$$container_image" != "$$image_id" ]; then \
		echo "Test container image does not match pulled dev image."; \
		echo "Pulled:    $$image_id"; \
		echo "Container: $$container_image"; \
		exit 1; \
	fi; \
	echo "Test container started."; \
	echo "Runtime reference=$(TEST_RUNTIME_CONTAINER)"; \
	echo "Revision=$$dev_revision"; \
	echo "Container=$(TEST_CONTAINER)"; \
	echo "Image=$(TEST_CONTAINER_IMAGE)"; \
	echo "URL=$(TEST_CONTAINER_URL)"

test-container-status:
	@set -euo pipefail; \
	if ! docker inspect "$(TEST_CONTAINER)" >/dev/null 2>&1; then \
		echo "Test container does not exist."; \
		exit 1; \
	fi; \
	state="$$(docker inspect "$(TEST_CONTAINER)" --format '{{.State.Status}}')"; \
	code="$$(curl -sS -o /dev/null -w '%{http_code}' "$(TEST_CONTAINER_URL)/" 2>/dev/null || true)"; \
	echo "Container=$(TEST_CONTAINER)"; \
	echo "State=$$state"; \
	echo "URL=$(TEST_CONTAINER_URL)"; \
	echo "HTTP=$${code:-unavailable}"

test-container-stop:
	@set -euo pipefail; \
	if docker inspect "$(TEST_CONTAINER)" >/dev/null 2>&1; then \
		docker rm -f "$(TEST_CONTAINER)" >/dev/null; \
		echo "Removed container $(TEST_CONTAINER)."; \
	else \
		echo "Test container is not present."; \
	fi; \
	echo "Preserved image $(TEST_CONTAINER_IMAGE).";

test-container-restart:
	@$(MAKE) --no-print-directory test-container-start TEST_RUNTIME_CONTAINER=$(TEST_RUNTIME_CONTAINER)

# -----------------------------------------------------------------------------
# Frontend validation and visual QA
# -----------------------------------------------------------------------------

.PHONY: frontend-audit frontend-unit frontend-check frontend-coverage config-editor-check config-editor-origins-check config-editor-registry-check config-editor-docker-check visual-check visual-screenshots visual-docs visual-docs-promote visual-all

config-editor-check:
	@bash testdata/visual/run.sh config-editor

.PHONY: config-editor-rss-filter-check
config-editor-rss-filter-check:
	@bash testdata/visual/run.sh config-editor-rss-filter

config-editor-origins-check:
	@bash testdata/visual/run.sh config-editor-origins

config-editor-registry-check:
	@bash testdata/visual/run.sh config-editor-registry

.PHONY: config-editor-gallery
config-editor-gallery:
	@bash testdata/visual/run.sh config-editor-gallery

.PHONY: config-editor-ux-check
config-editor-ux-check:
	@bash testdata/visual/run.sh config-editor-ux

.PHONY: config-editor-refinement-check config-editor-final-check
config-editor-refinement-check:
	@bash testdata/visual/run.sh config-editor-refinement

config-editor-final-check:
	@bash testdata/visual/run.sh config-editor-final

config-editor-docker-check:
	@bash testdata/visual/config-editor-docker.sh

frontend-audit:
	@echo "=== FRONTEND ARCHITECTURE AUDIT ==="
	@$(call validation_stage,frontend-audit) python3 scripts/audit_frontend.py

frontend-unit:
	@$(call validation_stage,frontend-unit-editor) node --test testdata/visual/config-inspector-editor.test.mjs testdata/visual/config-editor-acceptance.test.cjs testdata/visual/config-editor-gallery.test.cjs
	@echo "=== FRONTEND UNIT TESTS ==="
	@$(call validation_stage,frontend-unit-search) node --test testdata/visual/search.test.mjs
	@$(call validation_stage,frontend-unit-release-announcement) node --test testdata/visual/release-announcement-state.test.mjs
	@$(call validation_stage,frontend-unit-project-announcement) node --test testdata/visual/project-announcement-state.test.mjs
	@$(call validation_stage,frontend-unit-main) node --test testdata/visual/page-readiness.test.mjs testdata/visual/content-fetch.test.mjs testdata/visual/progressive-content.test.mjs testdata/visual/widget-loading.test.mjs testdata/visual/personal-state.test.mjs testdata/visual/todo-state.test.mjs testdata/visual/minesweeper.test.mjs testdata/visual/sudoku.test.mjs testdata/visual/2048.test.mjs testdata/visual/presentation.test.mjs testdata/visual/decorations.test.mjs testdata/visual/decoration-runtime.test.mjs testdata/visual/guest-access-screenshots.test.mjs

frontend-check:
	@echo "=== FRONTEND REGRESSION CHECK ==="
	@$(call validation_stage,frontend-regression) bash testdata/visual/run.sh $(if $(filter 1,$(FRONTEND_COVERAGE)),frontend-coverage,frontend)
	@$(call validation_stage,login-return-browser) $(MAKE) login-return-check
	@$(call validation_stage,todo-navigation-browser) $(MAKE) todo-navigation-check

.PHONY: todo-navigation-check
todo-navigation-check:
	@bash testdata/visual/run.sh todo-navigation
	@bash testdata/visual/run.sh todo-navigation-server

.PHONY: login-return-check
login-return-check:
	@bash testdata/visual/run.sh login-return

frontend-coverage:
	@echo "=== FRONTEND JS EXECUTION COVERAGE ==="
	@bash testdata/visual/run.sh frontend-coverage

visual-check:
	@echo "=== VISUAL QA CONTRACT ==="
	@$(call validation_stage,visual-contracts) python3 testdata/visual/check-gallery.py

visual-screenshots: visual-check
	@echo "=== VISUAL QA SCREENSHOTS ==="
	@bash testdata/visual/run.sh qa $(if $(VISUAL_WIDGET),--widget=$(VISUAL_WIDGET)) $(if $(VISUAL_DASHBOARD),--dashboard=$(VISUAL_DASHBOARD)) $(if $(VISUAL_PAGE),--page=$(VISUAL_PAGE)) $(if $(VIEWPORT),--viewport=$(VIEWPORT))

visual-docs:
	@echo "=== VISUAL DOCUMENTATION STAGING CONTRACT ==="
	@python3 testdata/visual/check-gallery.py --allow-missing-browser-images
	@echo "=== VISUAL DOCUMENTATION SCREENSHOTS - STAGING ONLY ==="
	@bash testdata/visual/run.sh docs $(if $(filter true,$(VISUAL_DECORATIONS)),--decorations) $(if $(VISUAL_DASHBOARD),--dashboard=$(VISUAL_DASHBOARD)) $(if $(VISUAL_PAGE),--page=$(VISUAL_PAGE)) $(if $(VISUAL_IMAGE),--image=$(VISUAL_IMAGE))
	@echo
	@echo "Documentation captures are staged only."
	@echo "Review testdata/visual/docs-staging before promotion."

visual-docs-promote:
	@echo "=== VISUAL DOCUMENTATION PROMOTION CONTRACT ==="
	@python3 testdata/visual/check-gallery.py --allow-missing-browser-images
	@echo "=== PROMOTE APPROVED DOCUMENTATION SCREENSHOTS ==="
	@python3 testdata/visual/promote-docs.py $(if $(filter true,$(VISUAL_DECORATIONS)),--decorations) $(if $(VISUAL_DASHBOARD),--dashboard=$(VISUAL_DASHBOARD)) $(if $(VISUAL_PAGE),--page=$(VISUAL_PAGE)) $(if $(VISUAL_IMAGE),--image=$(VISUAL_IMAGE))

visual-all: visual-check
	@echo "=== VISUAL QA + STAGED DOCUMENTATION SCREENSHOTS ==="
	@bash testdata/visual/run.sh all

visual-final: visual-all
	@echo
	@echo "=== PROMOTE FINAL DOCUMENTATION SCREENSHOTS ==="
	@python3 testdata/visual/promote-docs.py
	@echo
	@echo "=== VERIFY FINAL VISUAL CONTRACT ==="
	@$(MAKE) --no-print-directory visual-check

.PHONY: widget-loading-check
widget-loading-check:
	@bash testdata/visual/run.sh widget-loading

.PHONY: visual-guest
visual-guest:
	@echo "=== GUEST ACCESS VISUAL QA ==="
	@bash testdata/visual/run.sh guest
