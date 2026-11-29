#!/usr/bin/env python3
"""Read-only release validation. Never execute or download an artifact."""

import argparse
import sys

from release_bundle import TARGETS, verify_release_bundle, version_from_tag


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    parser.add_argument("directory", nargs="?", default="dist")
    parser.add_argument(
        "--target",
        choices=TARGETS,
        help="Validate one native bundle; default requires both targets",
    )
    args = parser.parse_args()
    verify_release_bundle(args.directory, version_from_tag(args.tag), args.target)


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError) as error:
        print(error, file=sys.stderr)
        sys.exit(1)
