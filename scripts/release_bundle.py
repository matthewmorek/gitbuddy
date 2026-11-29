"""Stable release tags and read-only bundle validation."""

import hashlib
from pathlib import Path
import re
import stat

STABLE = r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)"
TARGETS = ("darwin-arm64", "linux-amd64")
COMMON_ASSETS = ("THIRD_PARTY_NOTICES.txt", "install.sh")


def version_from_tag(tag):
    if not re.fullmatch("v" + STABLE, tag):
        raise ValueError("Release tag must be strict stable SemVer (vX.Y.Z).")
    return tag[1:]


def release_assets(version, target=None):
    """Return only uploadable filenames, with the readiness manifest last."""
    version_from_tag("v" + version)
    if target is not None and target not in TARGETS:
        raise ValueError("Unsupported release target.")
    targets = TARGETS if target is None else (target,)
    return [
        *(f"gitbuddy-{version}-{item}" for item in targets),
        *COMMON_ASSETS,
        "SHA256SUMS",
    ]


def verify_release_bundle(directory, version, target=None):
    """Validate the bundle and return its ordered asset names."""
    directory = Path(directory)
    assets = release_assets(version, target)
    for asset in assets:
        if not stat.S_ISREG((directory / asset).lstat().st_mode):
            raise ValueError(
                f"Release asset {asset} must be a regular non-symlink file."
            )
    expected = [asset for asset in assets if asset != "SHA256SUMS"]
    # Only LF/CRLF line endings are allowed, not arbitrary Unicode separators.
    lines = (directory / "SHA256SUMS").read_bytes().decode("utf-8").split("\n")
    if lines[-1] == "":
        lines.pop()
    checksums = {}
    for line in lines:
        entry = re.fullmatch(r"([a-fA-F0-9]{64}) [ *](.+?)\r?", line)
        if not entry or entry[2] not in expected:
            raise ValueError(
                "SHA256SUMS must contain only exact release filenames and SHA256 hashes."
            )
        digest, name = entry.groups()
        if name in checksums:
            raise ValueError(f"Duplicate SHA256SUMS entry for {name}.")
        checksums[name] = digest.lower()
    for asset in expected:
        if asset not in checksums:
            raise ValueError(f"Missing SHA256SUMS entry for {asset}.")
        if (
            hashlib.sha256((directory / asset).read_bytes()).hexdigest()
            != checksums[asset]
        ):
            raise ValueError(f"SHA256 mismatch for {asset}.")
    return assets
