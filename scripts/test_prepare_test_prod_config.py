import os
import subprocess
import tempfile
import unittest
from pathlib import Path

import prepare_test_prod_config as config


class TestProductionConfigPreparation(unittest.TestCase):
    def prepare_config(self, source_text, proxied=False, overlay_text=None, origins=()):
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
            generated.mkdir()
            source_root = source / "glance.yml"
            source_text = "server:\n  port: 8080\npages:\n  $include: includes/pages.yml\n"
            source_root.write_text(source_text, encoding="utf-8")
            (source / "includes" / "pages.yml").write_text("- name: Refreshed\n", encoding="utf-8")
            (source / ".metadata").write_text("hidden file\n", encoding="utf-8")
            (source / "link").symlink_to("includes")
            watched = generated / "glance.yml"
            watched.write_text("# previously prepared\n", encoding="utf-8")
            inode = watched.stat().st_ino

            # Exercise the actual Make recipe with fixtures for its two
            # docker inspect calls. No Docker socket or private config is used.
            docker = root / "docker"
            docker.write_text(
                '#!/bin/bash\n'
                'if [[ $1 == inspect && $2 == fixture-production && $3 == --format ]]; then\n'
                '  printf "%s\\n" "$GLANCE_FIXTURE_SOURCE"\n'
                'else\n'
                '  [[ $1 == inspect && $2 == fixture-test ]]\n'
                'fi\n',
                encoding="utf-8",
            )
            docker.chmod(0o755)
            env = {"PATH": f"{root}{os.pathsep}{os.environ['PATH']}", "GLANCE_FIXTURE_SOURCE": str(source)}
            overlay = root / "test-prod.yml"
            command = [
                "make", "--no-print-directory", "-C", str(repository), "test-prod-config-refresh",
                f"TEST_ENV_FILE={root / 'unused.env'}",
                f"TEST_PROD_CONFIG_DIR={generated}",
                f"TEST_PROD_CONFIG_APPEND_FILE={overlay}",
                "TEST_PROD_CONFIG_OVERRIDE=true",
                "TEST_RUNTIME_CONTAINER=fixture-production", "TEST_PROD_CONTAINER=fixture-test",
            ]

            # A missing overlay makes the existing helper fail before rename.
            rejected = subprocess.run(command, env=env, text=True, capture_output=True, timeout=15)
            self.assertNotEqual(rejected.returncode, 0)
            self.assertIn("test-prod config preparation failed", rejected.stderr)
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

            overlapping = subprocess.run(
                [*command, f"TEST_PROD_CONFIG_DIR={source}"], env=env, text=True, capture_output=True, timeout=15
            )
            self.assertNotEqual(overlapping.returncode, 0)
            self.assertIn("must be isolated", overlapping.stdout)
            self.assertEqual(source_root.read_text(encoding="utf-8"), source_text)


if __name__ == "__main__":
    unittest.main()
