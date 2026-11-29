#!/usr/bin/env python3
"""Attach a verified bundle to the existing published release by numeric ID."""

import argparse
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import sys
from urllib.parse import urlencode

from release_bundle import verify_release_bundle, version_from_tag

REPOSITORY = "matthewmorek/gitbuddy"
API_HOST = "api.github.com"
UPLOAD_HOST = "uploads.github.com"
MANIFEST = "SHA256SUMS"


def github_request(token, host, endpoint, asset=None):
    """Read JSON or create one asset; never follow redirects or retry writes."""
    connection = http.client.HTTPSConnection(host, timeout=60)
    headers = {
        "Accept": "application/vnd.github+json",
        "Authorization": f"Bearer {token}",
        "User-Agent": "gitbuddy-release-workflow",
        "X-GitHub-Api-Version": "2022-11-28",
    }
    try:
        if asset is None:
            connection.request("GET", endpoint, headers=headers)
        else:
            headers["Content-Type"] = "application/octet-stream"
            headers["Content-Length"] = str(asset.stat().st_size)
            with asset.open("rb") as body:
                connection.request("POST", endpoint, body=body, headers=headers)
        with connection.getresponse() as response:
            if response.status != (200 if asset is None else 201):
                raise ValueError(
                    f"GitHub returned HTTP {response.status} for {endpoint}. "
                    "Inspect the release (including immutability) and retained bundle."
                )
            return json.load(response)
    finally:
        connection.close()


def upload_bundle(request, tag, release_id, commit, tag_oid, directory):
    version = version_from_tag(tag)
    if not re.fullmatch(r"[1-9][0-9]*", release_id):
        raise ValueError("Expected a numeric release ID.")
    if not all(re.fullmatch(r"[0-9a-f]{40}", oid) for oid in (commit, tag_oid)):
        raise ValueError("Expected full commit and tag object IDs.")

    directory = Path(directory)
    names = verify_release_bundle(directory, version)
    expected = {}
    for name in names:
        data = (directory / name).read_bytes()
        expected[name] = (
            "uploaded",
            len(data),
            "sha256:" + hashlib.sha256(data).hexdigest(),
        )
    repo_path = f"/repos/{REPOSITORY}"
    release_path = f"{repo_path}/releases/{release_id}"
    asset_path = f"{release_path}/assets"
    ref = f"refs/tags/{tag}"

    def verify_identity():
        release = request(API_HOST, release_path)
        if (
            release.get("id") != int(release_id)
            or release.get("tag_name") != tag
            or release.get("draft") is not False
            or not release.get("published_at")
        ):
            raise ValueError("Release ID no longer identifies the published event tag.")
        if release.get("immutable") is not False:
            raise ValueError(
                "Release is immutable or its mutability could not be confirmed; "
                "cannot attach assets after publication."
            )
        upload_url = f"https://{UPLOAD_HOST}{asset_path}{{?name,label}}"
        if release.get("upload_url") != upload_url:
            raise ValueError("Unexpected upload URL for the event release ID.")
        tag_ref = request(API_HOST, f"{repo_path}/git/ref/tags/{tag}")
        obj = tag_ref.get("object", {})
        # Validation already peeled this exact object to the event commit.
        # A matching annotated object still points to that same commit.
        if (
            tag_ref.get("ref") != ref
            or obj.get("sha") != tag_oid
            or obj.get("type") != ("commit" if commit == tag_oid else "tag")
        ):
            raise ValueError(
                "Release tag changed since verification; stop and inspect."
            )

    def verify_asset(asset, name):
        actual = (asset.get("state"), asset.get("size"), asset.get("digest"))
        if asset.get("name") != name or actual != expected[name]:
            raise ValueError(
                f"Asset {name} does not match the verified bundle (state, size or digest); "
                "no asset will be replaced. Inspect the release and retained bundle."
            )

    def missing_assets():
        seen = set()
        page = 1
        while True:
            assets = request(API_HOST, f"{asset_path}?per_page=100&page={page}")
            if not isinstance(assets, list):
                raise ValueError("Unexpected release asset inventory.")
            for asset in assets:
                name = asset.get("name")
                if name not in expected:
                    continue
                if name in seen:
                    raise ValueError(
                        f"Multiple release assets named {name}; stop and inspect."
                    )
                verify_asset(asset, name)
                seen.add(name)
            if len(assets) < 100:
                break
            page += 1
        missing = [name for name in names if name not in seen]
        if missing and MANIFEST in seen:
            raise ValueError(
                "SHA256SUMS is already present but release assets are missing; "
                "inspect the release and retained bundle before manual recovery."
            )
        return missing

    verify_identity()
    for name in missing_assets():
        if name == MANIFEST:
            # Do not advertise a complete bundle before all payloads are present.
            remaining = missing_assets()
            if not remaining:
                break
            if remaining != [MANIFEST]:
                raise ValueError(
                    "Release assets changed before SHA256SUMS; stop and inspect."
                )
        verify_identity()
        asset = request(
            UPLOAD_HOST, f"{asset_path}?{urlencode({'name': name})}", directory / name
        )
        verify_asset(asset, name)
    verify_identity()
    if missing_assets():
        raise ValueError(
            "Release assets are incomplete after upload; stop and inspect."
        )
    print(f"Release {tag} (ID {release_id}) has all verified assets.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    parser.add_argument("release_id")
    parser.add_argument("commit")
    parser.add_argument("tag_oid")
    parser.add_argument("directory")
    args = parser.parse_args()
    token = os.environ.get("GH_TOKEN")
    if os.environ.get("GITHUB_REPOSITORY") != REPOSITORY or not token:
        raise ValueError(
            "Release upload requires this repository and the workflow token."
        )

    def request(host, endpoint, asset=None):
        return github_request(token, host, endpoint, asset)

    upload_bundle(
        request, args.tag, args.release_id, args.commit, args.tag_oid, args.directory
    )


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, http.client.HTTPException) as error:
        print(error, file=sys.stderr)
        sys.exit(1)
