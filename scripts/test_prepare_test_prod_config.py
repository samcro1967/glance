import fcntl
import json
import os
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path

import prepare_test_prod_config as config


PRODUCTION_CONFIG = """\
server:
  port: 8080
  proxied: true
  trusted-proxies: [production-proxy]
  config-inspector:
    enabled: true
    editor:
      enabled: true
      origin: https://production.example.test
      recovery-directory: /production-recovery
      coordination: cooperative
auth:
  secret-key: ${FIXTURE_AUTH_SECRET} # preserved verbatim
  users:
    existing:
      password-hash: fixture-only
  config-inspector:
    local-users: [existing]
  config-inspector-writers:
    local-users: [existing]
  guest: {enabled: false}
# separate unchanged mapping
pages:
  $include: includes/page.yml
"""

REPLACEMENT_OVERLAY = """\
test-replace:
  - server.config-inspector.editor
  - server.trusted-proxies
  - auth.config-inspector
  - auth.config-inspector-writers
  - auth.guest
server:
  trusted-proxies: [fixture-caddy]
  config-inspector:
    editor:
      enabled: true
      allow-insecure: true
      origins: [https://test.example.test, http://test.example.test:18080]
      recovery-directory: /app/config-editor-recovery
      coordination: cooperative
auth:
  users:
    perf:
      password-hash: fixture-only
  config-inspector: {local-users: [fixture-admin, fixture-reader]}
  config-inspector-writers:
    local-users: [fixture-admin]
    oidc-users: [fixture-writer@example.test]
  guest:
    enabled: true
    dashboards: {Default: [sports]}
"""


class TestProductionConfigPreparation(unittest.TestCase):
    def test_recovery_directory_is_always_isolated(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = root / "source.yml"
            destination = root / "prepared.yml"
            overlay = root / "overlay.yml"
            source.write_text(PRODUCTION_CONFIG)

            for name, content in (
                ("absent", None),
                ("empty", ""),
                ("ordinary", "server:\n  host: 127.0.0.1\n"),
                ("replacement", REPLACEMENT_OVERLAY.replace(
                    "/app/config-editor-recovery", "/alternate-recovery"
                )),
            ):
                with self.subTest(overlay=name):
                    if content is not None:
                        overlay.write_text(content)
                    config.prepare(
                        source=source,
                        destination=destination,
                        overlay=overlay if content is not None else None,
                        frontend_diagnostics=True,
                        https=False,
                        proxied=True,
                        resource_proxy_origins=[],
                        allow_replacements=True,
                    )
                    prepared = destination.read_text()
                    self.assertIn(
                        "recovery-directory: /app/config-editor-recovery",
                        prepared,
                    )
                    self.assertNotIn("/production-recovery", prepared)
                    self.assertNotIn("/alternate-recovery", prepared)
                    self.assertIn(
                        "secret-key: ${FIXTURE_AUTH_SECRET} # preserved verbatim",
                        prepared,
                    )
                    self.assertEqual(source.read_text(), PRODUCTION_CONFIG)

    @unittest.skipIf(os.geteuid() == 0, "the editor isolation profile requires a non-root operator")
    def test_editor_isolation_start_and_refresh(self):
        repository = Path(__file__).resolve().parents[1]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source, generated = root / "source", root / "generated"
            (source / "includes").mkdir(parents=True)
            (source / "glance.yml").write_text(PRODUCTION_CONFIG)
            (source / ".env").write_text("SOURCE=tree\n")
            (root / "bind.env").write_text("SOURCE=production-bind\n")
            (source / "includes" / "page.yml").write_text("width: default\n")
            overlay = root / "overlay.yml"
            overlay.write_text("server:\n" + REPLACEMENT_OVERLAY.partition("server:\n")[2])

            docker = root / "docker"
            docker.write_text("#!/usr/bin/env python3\n" + textwrap.dedent("""\
                import json, os, sys
                from pathlib import Path
                root = Path(os.environ["GLANCE_FIXTURE_ROOT"])
                source, generated = root / "source", root / "generated"
                args = sys.argv[1:]
                run = root / "run.json"
                mounts = [
                    (source, "/app/config"),
                    (root / "bind.env", "/app/config/.env"),
                    (root / "assets", "/app/assets"),
                    (root / "production-data", "/app/data"),
                ]
                if args[0] == "inspect" and args[1] == "fixture-production":
                    fmt = args[3] if len(args) == 4 else ""
                    if ".Id" in fmt:
                        print("production-id")
                    elif ".Destination" not in fmt and ".Source" in fmt:
                        print(*(base for base, _ in mounts), sep="\\n")
                    elif '"/app/config/.env"' in fmt:
                        print(root / "bind.env")
                    elif '"/app/config"' in fmt:
                        print(source)
                    elif ".RW" in fmt:
                        for base, destination in mounts:
                            print("bind", base, destination, "true", sep="\\t")
                    elif ".Networks" in fmt:
                        print("fixture-network")
                elif args[:2] == ["inspect", "fixture-test"]:
                    if not run.exists():
                        sys.exit(1)
                    fmt = args[3] if len(args) == 4 else ""
                    if "editor-isolation" in fmt:
                        print("true")
                    elif ".Id" in fmt:
                        print("test-id")
                    elif ".State.Running" in fmt:
                        print("false" if (root / "stopped").exists() else "true")
                    elif '"/app/config-editor-recovery"' in fmt:
                        if not (root / "invalid-mount").exists():
                            print(generated / "recovery")
                    elif '"/app/config"' in fmt:
                        print(generated / "config")
                    elif ".Image" in fmt:
                        print("image-id")
                elif args[:2] == ["image", "inspect"]:
                    if len(args) < 4:
                        sys.exit(1)
                    print("image-id")
                elif args[0] == "run":
                    run.write_text(json.dumps(args))
                elif args[0] == "rm" or args[:2] == ["image", "rm"]:
                    run.unlink(missing_ok=True)
                elif args[0] != "build":
                    sys.exit("unexpected Docker invocation")
                """))
            curl = root / "curl"
            curl.write_text("#!/bin/bash\nprintf 200\n")
            for command_file in (docker, curl):
                command_file.chmod(0o755)
            env = dict(os.environ, PATH=f"{root}{os.pathsep}{os.environ['PATH']}", GLANCE_FIXTURE_ROOT=str(root))
            options = [
                f"TEST_ENV_FILE={root / 'unused.env'}", f"TEST_PROD_CONFIG_DIR={generated}",
                f"TEST_PROD_CONFIG_APPEND_FILE={overlay}", "TEST_PROD_EXTRA_ENV=",
                "TEST_RUNTIME_CONTAINER=fixture-production", "TEST_PROD_CONTAINER=fixture-test",
                "TEST_PROD_IMAGE=fixture-image",
            ]

            def run_target(target, overrides=()):
                return subprocess.run(
                    ["make", "--no-print-directory", "-C", str(repository), target, *options, *overrides],
                    env=env, capture_output=True, text=True, timeout=20,
                )

            original = (source / "glance.yml").read_bytes()
            conflict = run_target("test-prod-start")
            self.assertNotEqual(conflict.returncode, 0)
            self.assertIn("overlay conflicts with an existing property", conflict.stderr)
            self.assertFalse((root / "run.json").exists())
            self.assertFalse(generated.exists())
            overlay.write_text(REPLACEMENT_OVERLAY)

            result = run_target("test-prod-start", ())
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            prepared = generated / "config" / "glance.yml"
            first = prepared.read_text()
            for expected in (
                "proxied: true", "allow-insecure: true", "fixture-caddy",
                "https://test.example.test", "http://test.example.test:18080",
                "recovery-directory: /app/config-editor-recovery",
                "fixture-reader", "fixture-writer@example.test", "Default: [sports]",
                "secret-key: ${FIXTURE_AUTH_SECRET} # preserved verbatim",
            ):
                self.assertIn(expected, first)
            for absent in ("test-replace", "origin:", "production-proxy", "/production-recovery"):
                self.assertNotIn(absent, first)
            args = json.loads((root / "run.json").read_text())
            actual_mounts = [arg for arg in args if arg.startswith("type=bind,")]
            self.assertCountEqual(actual_mounts, [
                f"type=bind,src={generated}/config,dst=/app/config",
                f"type=bind,src={generated}/recovery,dst=/app/config-editor-recovery",
                f"type=bind,src={root}/assets,dst=/app/assets,readonly,bind-propagation=rprivate,bind-recursive=readonly",
            ])
            env_copy = generated / "config" / ".env"
            lock = generated / "recovery" / "transaction.lock"
            self.assertEqual(env_copy.read_text(), "SOURCE=production-bind\n")
            self.assertEqual(env_copy.stat().st_mode & 0o777, 0o600)
            self.assertEqual(lock.parent.stat().st_mode & 0o7777, 0o700)
            self.assertEqual(lock.stat().st_mode & 0o777, 0o600)
            page = generated / "config" / "includes" / "page.yml"
            page.write_text("width: wide\n")
            overlay.write_text(REPLACEMENT_OVERLAY.replace("fixture-admin", "refreshed-admin"))
            inode = prepared.stat().st_ino
            for marker, diagnostic in (
                ("stopped", "distinct running isolated editor container"),
                ("invalid-mount", "isolated test mounts do not match"),
            ):
                sentinel = root / marker
                sentinel.touch()
                try:
                    denied = run_target("test-prod-config-refresh")
                    self.assertNotEqual(denied.returncode, 0)
                    self.assertIn(diagnostic, denied.stdout)
                    self.assertEqual(prepared.stat().st_ino, inode)
                    self.assertEqual(prepared.read_text(), first)
                finally:
                    sentinel.unlink()
            with lock.open("r+") as lock_file:
                fcntl.flock(lock_file, fcntl.LOCK_EX | fcntl.LOCK_NB)
                blocked = run_target("test-prod-config-refresh")
                self.assertNotEqual(blocked.returncode, 0)
                self.assertIn("retry refresh after Apply finishes", blocked.stdout)
            self.assertEqual(prepared.stat().st_ino, inode)
            refreshed = run_target("test-prod-config-refresh")
            self.assertEqual(refreshed.returncode, 0, refreshed.stdout + refreshed.stderr)
            self.assertIn("refreshed-admin", prepared.read_text())
            self.assertNotIn("fixture-admin", prepared.read_text())
            self.assertIn("proxied: true", prepared.read_text())
            self.assertNotIn("test-replace", prepared.read_text())

            overlay.write_text(REPLACEMENT_OVERLAY.replace("auth.guest", "auth.secret-key"))
            latest = prepared.read_bytes()
            inode = prepared.stat().st_ino
            invalid = run_target("test-prod-config-refresh")
            self.assertNotEqual(invalid.returncode, 0)
            self.assertIn("unsupported test-replace path", invalid.stderr)
            self.assertEqual(prepared.stat().st_ino, inode)
            self.assertEqual(prepared.read_bytes(), latest)

            overlay.write_text("")
            reset = run_target("test-prod-config-refresh")
            self.assertEqual(reset.returncode, 0, reset.stdout + reset.stderr)
            self.assertNotIn("fixture-admin", prepared.read_text())
            self.assertIn("origin: https://production.example.test", prepared.read_text())
            self.assertIn("recovery-directory: /app/config-editor-recovery", prepared.read_text())
            self.assertNotIn("/production-recovery", prepared.read_text())
            self.assertEqual((source / "glance.yml").read_bytes(), original)
            self.assertEqual(page.read_text(), "width: wide\n")
            self.assertEqual((source / "includes" / "page.yml").read_text(), "width: default\n")
            self.assertEqual((root / "bind.env").read_text(), env_copy.read_text())

    def prepare_config(self, source_text, proxied=False, overlay_text=None, origins=(), allow_replacements=False):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = root / "source.yml"
            destination = root / "generated.yml"
            source.write_bytes(source_text.encode("utf-8"))

            overlay = None
            if overlay_text is not None:
                overlay = root / "overlay.yml"
                overlay.write_bytes(overlay_text.encode("utf-8"))

            config.prepare(
                source=source,
                destination=destination,
                overlay=overlay,
                frontend_diagnostics=True,
                https=False,
                proxied=proxied,
                resource_proxy_origins=origins,
                allow_replacements=allow_replacements,
            )
            self.assertEqual(source.read_bytes(), source_text.encode("utf-8"))
            return destination.read_bytes().decode("utf-8")

    def test_proxy_awareness_enabled(self):
        result = self.prepare_config(
            "server:\n  frontend-diagnostics: false\nauth:\n  users: []\n",
            proxied=True,
        )
        self.assertIn("  proxied: true\n", result)
        self.assertIn("  frontend-diagnostics: true\n", result)
        self.assertEqual(result.count("server:\n"), 1)

    def test_default_does_not_enable_proxy(self):
        result = self.prepare_config(
            "server:\n  frontend-diagnostics: false\n",
        )
        self.assertNotIn("  proxied: true\n", result)
        self.assertEqual(result.count("server:\n"), 1)

    def test_existing_proxy_setting_is_updated(self):
        result = self.prepare_config(
            "server:\n  proxied: false\n",
            proxied=True,
        )
        self.assertEqual(result.count("  proxied:"), 1)
        self.assertIn("  proxied: true\n", result)

    def test_duplicate_server_sections_rejected(self):
        with self.assertRaisesRegex(ValueError, "duplicate mapping key"):
            self.prepare_config("server:\nserver:\n", proxied=True)

    def test_overlay_preserves_single_server_mapping(self):
        result = self.prepare_config(
            "server:\n  frontend-diagnostics: false\n",
            proxied=True,
            overlay_text="auth:\n  guest:\n    enabled: true\n",
        )
        self.assertEqual(result.count("server:\n"), 1)
        self.assertIn("  proxied: true\n", result)
        self.assertIn("  guest:\n", result)

    def test_overlay_adds_to_server_and_nested_auth(self):
        source = (
            "# source heading\nserver: # server comment\n  port: 8080\n"
            "  frontend-diagnostics: true\n"
            "auth:\n  config-inspector:\n    local-users: [local-admin]\n"
            "pages:\n  !include: shared/pages.yml\n"
        )
        addon = (
            "server:\n  # inspector comment\n  config-inspector:\n    enabled: true\n"
            "auth:\n  config-inspector:\n    oidc-subjects:\n"
            "      - issuer: https://accounts.google.com\n        subject: 'fixture-only'\n"
            "branding:\n  custom-css: |\n    .example { color: red; }\n"
        )
        result = self.prepare_config(source, overlay_text=addon)
        self.assertEqual(result.count("\nserver:"), 1)
        self.assertIn("  # inspector comment\n  config-inspector:\n    enabled: true\n", result)
        self.assertIn("    oidc-subjects:\n      - issuer: https://accounts.google.com\n", result)
        self.assertIn("    local-users: [local-admin]\n", result)
        self.assertIn("server: # server comment\n", result)
        self.assertIn("pages:\n  !include: shared/pages.yml\n", result)
        self.assertIn("branding:\n  custom-css: |\n    .example { color: red; }\n", result)

    def test_real_mapping_wins_over_fake_key_in_multiline_scalar(self):
        source = (
            "branding:\n  custom-css: \"the next line is scalar text\n"
            "server:\n    not-a-mapping\"\n"
            "server:\n  frontend-diagnostics: true\n"
        )
        self.assertEqual(
            self.prepare_config(source, overlay_text="server:\n  config-inspector:\n    enabled: true\n"),
            source.replace("  frontend-diagnostics:", "  config-inspector:\n    enabled: true\n  frontend-diagnostics:"),
        )

    def test_source_layout_and_variable_survive(self):
        source = (
            "\ufeff---\r\n# header\r\n\"server\":\r\n  frontend-diagnostics: true\r\n"
            "  # production comment\r\n  host: '$" + "{GLANCE_HOST}'\r\n"
            "pages:\r\n  - $include: extras.yml\r\n"
            "branding:\r\n  custom-css: |+\r\n    .example { color: red; }\r\n\r\n"
        )
        self.assertEqual(self.prepare_config(source, overlay_text="  # empty overlay\n"), source)
        self.assertEqual(
            self.prepare_config(source, overlay_text="server:\r\n  config-inspector:\r\n    enabled: true\r\n"),
            source.replace("  frontend-diagnostics:", "  config-inspector:\r\n    enabled: true\r\n  frontend-diagnostics:"),
        )
        no_newline = "server:\n  frontend-diagnostics: true"
        self.assertEqual(self.prepare_config(no_newline), no_newline)

    def test_preserves_comments_on_managed_server_overrides(self):
        source = (
            "server:\n  # production server\n  https: true  # keep comment\n"
            "  proxied: false\n  frontend-diagnostics: true\n"
        )
        result = self.prepare_config(source, proxied=True, origins=["https://test.example.invalid"])
        self.assertIn("  https: false  # keep comment\n", result)
        self.assertIn("  proxied: true\n", result)
        self.assertIn("    allowed-origins:\n      - https://test.example.invalid\n", result)
        self.assertIn("  https: false # keep comment\n", self.prepare_config("server:\n  https: # keep comment\n"))

    def test_refuses_conflicts_and_ambiguous_mappings(self):
        server = "server:\n  port: 8080\n"
        cases = [
            (server, "server:\n  port: 8080\n", "conflicts"),
            (server, "server:\n  frontend-diagnostics: false\n", "conflicts"),
            (server, "server:\n  \"port\": 8080\n  port: 8081\n", "duplicate"),
            (server, "auth:\n  users:\n    - name: first\n      name: second\n", "duplicate"),
            (server + 'other:\n  name: first\n  "name": second\n', "auth: {}\n", "duplicate"),
            (server + "auth: {name: x}\n", "auth:\n  extra: true\n", "block mapping"),
            (server + "auth: &shared\n  name: x\n", "auth:\n  extra: true\n", "block mapping"),
            (server, "auth:\n  defaults: &shared {}\n  users: *shared\n", "anchor, alias, or tag"),
            (server, "auth:\n  a: !!str ok\n", "anchor, alias, or tag"),
            (server + "auth:\n  <<: {name: x}\n", "auth:\n  extra: true\n", "ambiguous"),
            (server + "auth:\n  $" + "{KEY}: x\n", "auth:\n  extra: true\n", "ambiguous"),
            (server + "auth:\n  $include: private.yml\n", "auth:\n  extra: true\n", "ambiguous"),
            (server + "auth:\n  users:\n  - $include: private.yml\n", "auth:\n  extra: true\n", "include may supply keys"),
            (server, "server:\n    new-setting: true\n", "indentation differs"),
            (server, "auth: {}\n---\nauth: {}\n", "exactly one YAML document"),
        ]
        for source, overlay, message in cases:
            with self.subTest(source=source, overlay=overlay), self.assertRaisesRegex(ValueError, message):
                self.prepare_config(source, overlay_text=overlay)

    def test_replacement_preserves_unrelated_bytes(self):
        generated = self.prepare_config(
            PRODUCTION_CONFIG, proxied=True, overlay_text=REPLACEMENT_OVERLAY, allow_replacements=True,
        )
        for expected in (
            "secret-key: ${FIXTURE_AUTH_SECRET} # preserved verbatim",
            "    existing:\n      password-hash: fixture-only",
            "    perf:\n      password-hash: fixture-only",
            "# separate unchanged mapping\npages:\n  $include: includes/page.yml\n",
            "  trusted-proxies: [fixture-caddy]",
            "  config-inspector: {local-users: [fixture-admin, fixture-reader]}",
        ):
            self.assertIn(expected, generated)
        for replaced in ("test-replace:", "origin:", "/production-recovery", "production-proxy"):
            self.assertNotIn(replaced, generated)

    def test_replaces_flow_mapping_and_inserts_missing_ancestors(self):
        overlay = "test-replace: [auth.guest]\nauth:\n  guest: {enabled: true}\n"
        for source in (
            "server:\n  port: 8080\n",
            "server:\n  port: 8080\nauth:\n  guest: {enabled: false}\n",
        ):
            with self.subTest(source=source):
                got = self.prepare_config(source, overlay_text=overlay, allow_replacements=True)
                self.assertIn("guest: {enabled: true}", got)
                self.assertNotIn("test-replace", got)
        new_editor = "test-replace: [server.config-inspector.editor]\nserver:\n  config-inspector:\n    editor: {enabled: true}\n"
        got = self.prepare_config("server:\n  port: 8080\n", overlay_text=new_editor, allow_replacements=True)
        self.assertIn("    editor: {enabled: true}", got)

    def test_replacement_preserves_outer_comments_and_line_endings(self):
        source = (
            "server:\r\n  port: 8080\r\n"
            "auth:\r\n  # Test profile description\r\n  guest: {enabled: false}\r\n"
            "\r\n# release note for adjacent mapping\r\n"
            "pages:\r\n  $include: pages.yml\r\n...\r\n"
        )
        overlay = "auth:\r\n  guest: {enabled: true}\r\ntest-replace: [auth.guest]\r\n"
        self.assertEqual(
            self.prepare_config(source, overlay_text=overlay, allow_replacements=True),
            source.replace("  port:", "  frontend-diagnostics: true\r\n  port:").replace(
                "guest: {enabled: false}", "guest: {enabled: true}"
            ),
        )

    def test_invalid_replacements_fail_closed(self):
        server = "server:\n  port: 8080\n"
        valid = "test-replace: [auth.guest]\nauth:\n  guest: {enabled: true}\n"
        with self.assertRaisesRegex(ValueError, "requires isolated"):
            self.prepare_config(server, overlay_text=valid)
        cases = [
            (server, valid.replace("auth.guest]", "auth.guest, auth.guest]"), "duplicate test-replace"),
            (server, valid.replace("auth.guest]", "auth, auth.guest]"), "unsupported test-replace"),
            (server, valid.replace("auth.guest]", "auth..guest]"), "unsupported test-replace"),
            (server, valid.replace("auth.guest]", "server.proxied]"), "unsupported test-replace"),
            (server, valid.replace("[auth.guest]", "auth.guest"), "nonempty sequence"),
            (server, valid.replace("[auth.guest]", "[]"), "nonempty sequence"),
            (server, "auth:\n  test-replace: [auth.guest]\n", "must be a top-level overlay property"),
            (server, valid.replace("  guest: {enabled: true}", "  guest: false"), "wrong value type"),
            (server, valid.replace("  guest: {enabled: true}", "  other: true"), "requires an overlay value"),
            (server, valid.replace("auth:\n  guest", '"auth.guest"'), "requires an overlay value"),
            (server, valid + "server:\n  https: true\n", "managed server.https"),
            (server + "auth:\n  guest: &guest {enabled: false}\n", valid, "anchor, alias, or tag"),
            (server + "auth:\n  any: &other {enabled: false}\n  guest: *other\n", valid, "anchor, alias, or tag"),
            (server + "auth:\n  guest: !!map {enabled: false}\n", valid, "anchor, alias, or tag"),
            (server + "auth:\n  guest:\n    $include: private.yml\n", valid, "ambiguous replacement"),
            (server + "auth:\n  $include: private.yml\n", valid, "ambiguous mapping ownership"),
            (server, valid.replace("{enabled: true}", "\n    $include: private.yml"), "ambiguous replacement"),
            (server, valid.replace("{enabled: true}", "&new {enabled: true}"), "anchor, alias, or tag"),
            (server, valid.replace("{enabled: true}", "{enabled: true, enabled: false}"), "duplicate mapping key"),
        ]
        for source, overlay, message in cases:
            with self.subTest(message=message), self.assertRaisesRegex(ValueError, message):
                self.prepare_config(source, overlay_text=overlay, allow_replacements=True)

    def test_splice_must_reparse_to_expected_values(self):
        # With no final newline the overlay's literal scalar has no trailing
        # newline. Inserting this stanza before an existing key changes it.
        with self.assertRaisesRegex(ValueError, "semantic verification"):
            self.prepare_config("server:\n  port: 8080\n", overlay_text="branding:\n  custom-css: |\n    body {}")

    def test_refresh_keeps_watched_root_until_preparation_succeeds(self):
        repository = Path(__file__).resolve().parents[1]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source, generated = root / "source", root / "generated"
            (source / "includes").mkdir(parents=True)
            private = generated
            generated = private / "config"
            generated.mkdir(parents=True)
            (private / "recovery").mkdir()
            (private / "recovery" / "transaction.lock").touch()
            source_root = source / "glance.yml"
            source_text = "server:\n  port: 8080\npages:\n  $include: includes/pages.yml\n"
            source_root.write_text(source_text, encoding="utf-8")
            (source / "includes" / "pages.yml").write_text("- name: Refreshed\n", encoding="utf-8")
            (source / ".metadata").write_text("hidden file\n", encoding="utf-8")
            (source / "link").symlink_to("includes")
            (private / "baseline.yml").write_text(source_text, encoding="utf-8")
            (generated / "includes").mkdir()
            (generated / "includes" / "pages.yml").write_text("- name: Refreshed\n")
            (generated / ".metadata").write_text("hidden file\n")
            (generated / "link").symlink_to("includes")
            watched = generated / "glance.yml"
            watched.write_text("# previously prepared\n", encoding="utf-8")
            inode = watched.stat().st_ino

            # Exercise the isolated refresh recipe without Docker or private configuration.
            docker = root / "docker"
            docker.write_text("#!/usr/bin/env python3\n" + textwrap.dedent("""\
                import os, sys
                from pathlib import Path
                source = Path(os.environ["GLANCE_FIXTURE_SOURCE"])
                private = Path(os.environ["GLANCE_FIXTURE_PRIVATE"])
                args = sys.argv[1:]
                if args[0] != "inspect":
                    sys.exit(1)
                fmt = args[3] if len(args) == 4 else ""
                if args[1] == "fixture-production":
                    print("production-id" if ".Id" in fmt else source)
                elif args[1] == "fixture-test":
                    if "editor-isolation" in fmt or ".State.Running" in fmt:
                        print("true")
                    elif ".Id" in fmt:
                        print("test-id")
                    elif "/app/config-editor-recovery" in fmt:
                        print(private / "recovery")
                    elif "/app/config" in fmt:
                        print(private / "config")
                else:
                    sys.exit(1)
                """))
            docker.chmod(0o755)
            env = dict(os.environ, PATH=f"{root}{os.pathsep}{os.environ["PATH"]}",
                       GLANCE_FIXTURE_SOURCE=str(source), GLANCE_FIXTURE_PRIVATE=str(private))
            overlay = root / "test-prod.yml"
            command = [
                "make", "--no-print-directory", "-C", str(repository), "test-prod-config-refresh",
                f"TEST_ENV_FILE={root / 'unused.env'}",
                f"TEST_PROD_CONFIG_DIR={private}",
                f"TEST_PROD_CONFIG_APPEND_FILE={overlay}",
                "TEST_RUNTIME_CONTAINER=fixture-production", "TEST_PROD_CONTAINER=fixture-test",
            ]

            # A missing overlay makes the existing helper fail before rename.
            rejected = subprocess.run(command, env=env, text=True, capture_output=True, timeout=15)
            self.assertNotEqual(rejected.returncode, 0)
            self.assertIn("Test overlay does not exist", rejected.stderr)
            self.assertEqual(watched.read_text(encoding="utf-8"), "# previously prepared\n")
            self.assertEqual(watched.stat().st_ino, inode)
            self.assertEqual((generated / "includes" / "pages.yml").read_text(encoding="utf-8"), "- name: Refreshed\n")
            self.assertEqual((generated / ".metadata").read_text(encoding="utf-8"), "hidden file\n")
            self.assertEqual((generated / "link").readlink(), Path("includes"))

            overlay.write_text(
                "server:\n  config-inspector:\n    enabled: true\n"
                "auth:\n  config-inspector:\n    local-users: [admin]\n"
                "    oidc-subjects:\n      - issuer: https://accounts.google.com\n"
                "        subject: 'temporary-fixture-subject'\n",
                encoding="utf-8",
            )
            accepted = subprocess.run(command, env=env, text=True, capture_output=True, timeout=15)
            self.assertEqual(accepted.returncode, 0, accepted.stderr)
            self.assertNotEqual(watched.stat().st_ino, inode)
            prepared = watched.read_text(encoding="utf-8")
            self.assertEqual(prepared.count("server:\n"), 1)
            self.assertIn("  frontend-diagnostics: true\n", prepared)
            self.assertIn("  $include: includes/pages.yml\n", prepared)
            self.assertIn("  config-inspector:\n    enabled: true\n", prepared)
            self.assertIn("subject: 'temporary-fixture-subject'\n", prepared)

            overlay.write_text(
                "server:\n  config-inspector:\n    enabled: true\n"
                "auth:\n  config-inspector:\n    local-users: [admin]\n",
                encoding="utf-8",
            )
            revoked = subprocess.run(command, env=env, text=True, capture_output=True, timeout=15)
            self.assertEqual(revoked.returncode, 0, revoked.stderr)
            prepared = watched.read_text(encoding="utf-8")
            self.assertIn("  config-inspector:\n    enabled: true\n", prepared)
            self.assertIn("local-users: [admin]\n", prepared)
            self.assertNotIn("oidc-subjects", prepared)

            current_inode = watched.stat().st_ino
            overlay.write_text("server:\n  port: 9090\n", encoding="utf-8")
            conflict = subprocess.run(command, env=env, text=True, capture_output=True, timeout=15)
            self.assertNotEqual(conflict.returncode, 0)
            self.assertIn("conflicts with an existing property", conflict.stderr)
            self.assertEqual(watched.stat().st_ino, current_inode)
            self.assertEqual(watched.read_text(encoding="utf-8"), prepared)

            (source / "config").mkdir()
            (source / "config" / "glance.yml").write_text(source_text)
            overlapping = subprocess.run(
                [*command, f"TEST_PROD_CONFIG_DIR={source}"], env=env, text=True, capture_output=True, timeout=15
            )
            self.assertNotEqual(overlapping.returncode, 0)
            self.assertIn("must be isolated", overlapping.stdout)
            self.assertEqual(source_root.read_text(encoding="utf-8"), source_text)


if __name__ == "__main__":
    unittest.main()
