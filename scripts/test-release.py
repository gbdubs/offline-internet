"""Offline tests. No Keychain, Apple or GitHub access."""
from contextlib import nullcontext
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import release
import release_keys as keys


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        # Keep simulated credential prompts and draft URLs out of check.sh.
        silence = patch("builtins.print")
        silence.start()
        self.addCleanup(silence.stop)

    def test_relock_on_failure(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(keys, "STATE", Path(tmp)), \
                patch.object(keys, "KEYCHAIN", Path(tmp) / "ark.keychain-db"), patch.object(keys, "run") as run:
            with self.assertRaisesRegex(ValueError, "missing"):
                with keys.session():
                    self.fail("missing keychain")
            run.assert_not_called()
            keys.KEYCHAIN.touch()
            with self.assertRaises(KeyboardInterrupt):
                with keys.session():
                    raise KeyboardInterrupt()
            self.assertEqual([c.args[1] for c in run.call_args_list],
                             ["lock-keychain", "unlock-keychain", "lock-keychain"])
            for call in run.call_args_list:
                self.assertEqual(call.args[-1], keys.KEYCHAIN)

    def test_authorization_only_in_terminal(self):
        with patch("sys.stdin.isatty", return_value=False), patch.object(keys, "session") as unlock:
            with self.assertRaisesRegex(ValueError, "Terminal"):
                with keys.deployment_session(authorize=True):
                    self.fail("should not enter the release session")
            unlock.assert_not_called()

    def test_authorization_scopes_partition_changes(self):
        edits = [{"name": "signing", "label": "Ark Developer ID Application", "partitions": "apple:"}]
        edits.extend({"name": name, "partitions": "cdhash:abc,apple-tool:"}
                     for name in (keys.UPDATE, keys.GITHUB))
        with patch.object(keys, "output", return_value=json.dumps(edits)) as plan, \
                patch.object(keys, "run") as change:
            keys.authorize_tools("helper")
            plan.assert_called_once_with("helper", "authorize", keys.KEYCHAIN)
            self.assertEqual(change.call_count, 3)
            self.assertEqual(change.call_args_list[0].args, (
                keys.SECURITY, "set-key-partition-list", "-s", "-t", "private", "-l",
                "Ark Developer ID Application", "-S", "apple:", keys.KEYCHAIN))
            for call, name in zip(change.call_args_list[1:], (keys.UPDATE, keys.GITHUB)):
                self.assertEqual(call.args, (keys.SECURITY, "set-generic-password-partition-list",
                                           "-a", "ark", "-s", name, "-S", "cdhash:abc,apple-tool:", keys.KEYCHAIN))
            change.reset_mock()
            plan.return_value = "[]"
            keys.authorize_tools("helper")
            for bad in [{"name": "signing"}, {"name": "other"}, {"name": keys.UPDATE, "partitions": "other"}]:
                plan.return_value = json.dumps([bad])
                with self.assertRaises(ValueError):
                    keys.authorize_tools("helper")
            change.assert_not_called()

    def test_preflight_fails_closed_and_relocks(self):
        def fail_check(tool, operation, *args, **kwargs):
            if operation == "check":
                raise subprocess.CalledProcessError(1, [tool, operation])

        with tempfile.TemporaryDirectory() as tmp, patch.object(keys, "STATE", Path(tmp)), \
                patch.object(keys, "KEYCHAIN", Path(tmp) / "ark-release.keychain-db"), \
                patch.object(keys, "run", side_effect=fail_check) as run, \
                patch.object(keys, "helper", return_value=nullcontext("helper")), \
                patch.object(keys, "identity", return_value="A" * 40), \
                patch.object(keys, "authorize_tools") as authorize:
            keys.KEYCHAIN.touch()
            with self.assertRaisesRegex(ValueError, "authorize"):
                with keys.deployment_session():
                    self.fail("release continued without permission")
            authorize.assert_not_called()
            self.assertEqual([c.args[1] for c in run.call_args_list],
                             ["lock-keychain", "unlock-keychain", "check", "lock-keychain"])

    def test_two_checks_one_session_without_publishing(self):
        for action in ("check", "authorize"):
            with patch("sys.argv", ["release.py", action]), patch("os.chdir"), \
                    patch.object(keys, "deployment_session", return_value=nullcontext("signer")) as session, \
                    patch.object(release, "run"), patch.object(release, "manifest") as manifest, \
                    patch.object(release, "check_credentials") as check, patch.object(release, "publish") as publish:
                release.main()
                session.assert_called_once_with(authorize=action == "authorize")
                self.assertEqual(manifest.call_count, 2)
                self.assertEqual(check.call_count, 2)
                self.assertNotEqual(check.call_args_list[0].args[1], check.call_args_list[1].args[1])
                publish.assert_not_called()

    def test_no_ambient_github_token(self):
        with patch.dict("os.environ", GH_TOKEN="ambient", GITHUB_TOKEN="ambient"), \
                patch.object(release, "output", return_value="") as read, \
                patch("http.client.HTTPSConnection") as connect:
            with self.assertRaises(ValueError):
                release.github("")
            read.assert_called_once_with(*keys.read_item(keys.GITHUB))
            self.assertIn(keys.KEYCHAIN, read.call_args.args)
            connect.assert_not_called()

    def test_identity_is_pinned(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(keys, "SIGNER", Path(tmp) / "pin"), \
                patch.object(keys, "output") as read:
            keys.SIGNER.write_text("A" * 40)
            read.return_value = '1) ' + "B" * 40 + ' "Developer ID Application: Example"'
            with self.assertRaises(ValueError):
                keys.identity()
            read.return_value += '\n2) ' + "A" * 40 + ' "Developer ID Application: Example"'
            self.assertEqual(keys.identity(), "A" * 40)
            self.assertEqual(read.call_args.args[-1], keys.KEYCHAIN)

    def test_signature_must_contain_the_pinned_certificate(self):
        def details(command, display, extract, path, **kwargs):
            self.assertTrue(extract.startswith("--extract-certificates="))
            Path(extract.split("=", 1)[1] + "0").write_bytes(b"same team, different certificate")
            return "Authority=Developer ID Application: Example\nTimestamp=today\nflags=runtime"

        with patch.object(release, "run"), patch.object(release, "output", side_effect=details):
            with self.assertRaisesRegex(ValueError, "pinned certificate"):
                release.sign("test", "A" * 40)

    def test_notarization_must_be_accepted(self):
        with patch.object(release, "output", return_value='{"status":"Invalid"}') as submit, \
                patch.object(release, "run") as run:
            with self.assertRaises(ValueError):
                release.notarize("archive", "app")
            self.assertIn(keys.KEYCHAIN, submit.call_args.args)
            self.assertIn("ark-release", submit.call_args.args)
            run.assert_not_called()

    def test_newer_release_required(self):
        with patch.object(release, "github") as github:
            for version in ("1.9.9", "1.10.0"):
                github.side_effect = [{"object": {"sha": "commit"}}, [], [{"tag_name": "v1.10.0", "draft": False}]]
                with self.assertRaises(ValueError):
                    release.check_remote("commit", version)
            github.side_effect = [{"object": {"sha": "changed"}}]
            with self.assertRaises(ValueError):
                release.check_remote("commit", "2.0.0")
            github.side_effect = [{"object": {"sha": "commit"}}, [{"ref": "refs/tags/v2.0.0"}]]
            with self.assertRaises(ValueError):
                release.check_remote("commit", "2.0.0")

    def test_draft_stays_private_until_assets_match(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(release, "github") as github, \
                patch.object(release, "check_source", return_value="commit"), patch.object(release, "check_remote"):
            asset = Path(tmp) / "Ark.dmg"
            asset.write_bytes(b"test")
            digest = "sha256:" + release.sha256(asset)
            for actual in ("sha256:bad", digest):
                draft = {"id": 1, "html_url": "test", "draft": True, "tag_name": "v1.0.0",
                         "assets": [{"name": asset.name, "digest": actual}]}
                github.reset_mock()
                github.side_effect = [{"sha": "tag"}, {}, draft, {}, draft,
                                      {"object": {"sha": "tag"}}, {"html_url": "done"}]
                if actual == digest:
                    release.publish("commit", "1.0.0", [asset])
                    self.assertEqual(github.call_args.args[1], "PATCH")
                    self.assertFalse(github.call_args.args[2]["draft"])
                else:
                    with self.assertRaises(ValueError):
                        release.publish("commit", "1.0.0", [asset])
                    self.assertFalse(any("PATCH" in c.args for c in github.call_args_list))


if __name__ == "__main__":
    unittest.main()
