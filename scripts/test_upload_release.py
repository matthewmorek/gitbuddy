"""Offline contracts for attaching release assets without overwriting."""

import hashlib
from pathlib import Path
import tempfile
import unittest

from test_release import ASSETS, VERSION, load, write_bundle

upload = load("upload-release-assets")
TAG = "v" + VERSION
ID = "123456"
COMMIT = "1" * 40
TAG_OID = "a" * 40
RELEASE = f"/repos/matthewmorek/gitbuddy/releases/{ID}"
REF = f"/repos/matthewmorek/gitbuddy/git/ref/tags/{TAG}"


class UploadTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="gitbuddy-upload-")
        self.addCleanup(temp.cleanup)
        self.bundle = Path(temp.name)
        write_bundle(self.bundle)
        self.release = {
            "id": int(ID),
            "tag_name": TAG,
            "draft": False,
            "immutable": False,
            "published_at": "2026-01-01T00:00:00Z",
            "upload_url": f"https://uploads.github.com{RELEASE}/assets{{?name,label}}",
        }
        self.tag = {
            "ref": f"refs/tags/{TAG}",
            "object": {"sha": TAG_OID, "type": "tag"},
        }
        self.assets = {}
        self.posts = []
        self.refs_checked = 0
        self.fail_at = None
        self.retarget_after = None

    def asset(self, name):
        data = (self.bundle / name).read_bytes()
        return {
            "name": name,
            "state": "uploaded",
            "size": len(data),
            "digest": "sha256:" + hashlib.sha256(data).hexdigest(),
        }

    def request(self, host, path, asset=None):
        if asset is not None:
            self.assertEqual(host, "uploads.github.com")
            self.assertEqual(path, f"{RELEASE}/assets?name={asset.name}")
            self.assertEqual(asset, self.bundle / asset.name)
            self.assertNotIn(asset.name, self.assets)
            self.posts.append(asset.name)
            if asset.name == self.fail_at:
                raise ValueError("HTTP 502")
            self.assets[asset.name] = self.asset(asset.name)
            return self.assets[asset.name]
        self.assertEqual(host, "api.github.com")
        if path == RELEASE:
            return self.release
        if path == REF:
            self.refs_checked += 1
            if (
                self.retarget_after is not None
                and len(self.posts) >= self.retarget_after
            ):
                self.tag["object"]["sha"] = "b" * 40
            return self.tag
        page_prefix = f"{RELEASE}/assets?per_page=100&page="
        self.assertTrue(path.startswith(page_prefix), path)
        start = (int(path.removeprefix(page_prefix)) - 1) * 100
        return list(self.assets.values())[start : start + 100]

    def attach(self, commit=COMMIT, oid=TAG_OID):
        upload.upload_bundle(self.request, TAG, ID, commit, oid, self.bundle)

    def test_partial_upload_recovers_and_complete_rerun_is_noop(self):
        self.fail_at = ASSETS[2]
        with self.assertRaisesRegex(ValueError, "HTTP 502"):
            self.attach()
        self.assertEqual(list(self.assets), ASSETS[:2])
        self.assertEqual(self.posts, ASSETS[:3])
        self.posts.clear()
        self.fail_at = None
        self.attach()
        self.assertEqual(self.posts, ASSETS[2:])
        self.assertEqual(list(self.assets), ASSETS)
        self.posts.clear()
        self.attach()
        self.assertEqual(self.posts, [])
        self.assertGreater(self.refs_checked, len(ASSETS))

    def test_immutable_or_wrong_release_never_writes(self):
        for changed, message in [
            ({"immutable": True}, "immutable"),
            ({"immutable": None}, "mutability"),
            ({"id": 123457}, "release|Release"),
            ({"draft": True}, "published event tag"),
            ({"tag_name": "v9.8.7"}, "published event tag"),
            (
                {"upload_url": f"https://example.com{RELEASE}/assets{{?name,label}}"},
                "Unexpected upload URL",
            ),
        ]:
            with self.subTest(changed=changed):
                original = self.release
                self.release = {**original, **changed}
                try:
                    with self.assertRaisesRegex(ValueError, message):
                        self.attach()
                finally:
                    self.release = original
                self.assertEqual(self.posts, [])

    def test_moved_tag_stops_after_first_upload(self):
        self.retarget_after = 1
        with self.assertRaisesRegex(ValueError, "tag changed"):
            self.attach()
        self.assertEqual(self.posts, ASSETS[:1])
        self.assertEqual(list(self.assets), ASSETS[:1])

    def test_lightweight_tag_and_paginated_partial_inventory(self):
        self.tag["object"] = {"sha": COMMIT, "type": "commit"}
        self.assets.update({f"extra-{i}": {"name": f"extra-{i}"} for i in range(100)})
        self.assets[ASSETS[0]] = self.asset(ASSETS[0])
        self.attach(oid=COMMIT)
        self.assertEqual(self.posts, ASSETS[1:])
        self.assertIn("extra-0", self.assets)

    def test_conflicting_missing_digests_and_starter_assets_are_preserved(self):
        name = ASSETS[1]
        for changed in [
            {"digest": "sha256:" + "0" * 64},
            {"digest": None},
            {"state": "starter"},
            {"size": 0},
        ]:
            with self.subTest(changed=changed):
                existing = self.assets[name] = {**self.asset(name), **changed}
                with self.assertRaisesRegex(ValueError, "no asset will be replaced"):
                    self.attach()
                self.assertEqual(self.assets, {name: existing})
                self.assertEqual(self.posts, [])

    def test_incomplete_release_with_existing_manifest_requires_manual_recovery(self):
        self.assets["SHA256SUMS"] = self.asset("SHA256SUMS")
        with self.assertRaisesRegex(ValueError, "SHA256SUMS is already present"):
            self.attach()
        self.assertEqual(self.posts, [])

    def test_corrupt_bundle_is_rejected_before_api(self):
        (self.bundle / ASSETS[0]).write_text("corrupt")
        with self.assertRaisesRegex(ValueError, "SHA256 mismatch"):
            upload.upload_bundle(self.fail, TAG, ID, COMMIT, TAG_OID, self.bundle)


if __name__ == "__main__":
    unittest.main()
