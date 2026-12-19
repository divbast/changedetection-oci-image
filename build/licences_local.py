# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

"""Read what only this image ships for divbast/ci's check-licences.py.

The libcheck stage copies this file beside check-licences.py, which loads
it and calls arguments, claims and gather. It reads:

- the npm packages Playwright's driver bundles, which its
  ThirdPartyNotices.txt, --notices, lists, by build/licences.json's npm
  table, its licence for each name;
- DHI's Node, which ships no copyright file, by the components of Node's
  own LICENSE at its release, as the table's node table lists them.

Both go to the table's other list, as divbast-pins cannot read them
before the build.
"""

import pathlib
import re
lazy import argparse
lazy from typing import Any


def arguments(parser: argparse.ArgumentParser) -> None:
    """Add --notices, Playwright's driver's ThirdPartyNotices.txt."""
    parser.add_argument(
        "--notices", type=pathlib.Path, required=True, help="Playwright's driver's ThirdPartyNotices.txt"
    )


def claims(package: str) -> bool:
    """Take DHI's Node, which ships no copyright file, from the copyright check."""
    return package.startswith("nodejs-")


# check is check-licences.py's Check, which no import can name: the script
# is loaded by its path, and its file name is no module name
def gather(check: Any, args: argparse.Namespace) -> None:  # noqa: ANN401
    """Add the licences of the npm packages the driver bundles, and of DHI's Node."""
    npm(check, args.notices)
    for package in sorted(p.name for p in args.added.iterdir() if not p.name.endswith(".md5sums")):
        if claims(package):
            node(check, package)


def npm(check: Any, notices: pathlib.Path) -> None:  # noqa: ANN401
    """Add the licence of every npm package Playwright's driver bundles."""
    names = check.table["npm"]
    listed = re.findall(r"^-\t(\S+)@\S+ \(", notices.read_text(), flags=re.MULTILINE)
    if not listed:
        check.errors.append(f"ERROR: {notices} lists no npm package")
    for name in sorted(set(listed)):
        if name in names:
            check.add(names[name], f"build/licences.json's npm entry for {name}", other=True)
        else:
            check.errors.append(
                f"ERROR: Playwright's driver bundles the npm package {name}, which build/licences.json's "
                "npm table does not name: read its licence in ThirdPartyNotices.txt, and add it"
            )


def node(check: Any, package: str) -> None:  # noqa: ANN401
    """Add the licences of the components of DHI's Node, which ships no copyright file."""
    nodes = check.table["node"]
    if package not in nodes:
        check.errors.append(
            f"ERROR: the image ships DHI's {package}, which build/licences.json's node table does "
            "not name: add the components of that release's LICENSE"
        )
        return
    for component, expression in nodes[package]["components"].items():
        check.add(expression, f"{package}'s {component}", other=True)
