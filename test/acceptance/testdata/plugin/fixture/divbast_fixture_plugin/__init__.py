# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

"""A changedetection.io plugin that writes a line beside each watch."""

import importlib

# Loaded by name: the app's packages are in the image alone, not on the
# host that lints this file
hookimpl = importlib.import_module("changedetectionio.plugin_api").hookimpl


@hookimpl
def watch_list_extra_text(watch: object) -> str:  # noqa: ARG001 - the hook's signature names it
    """Return the text the watch list shows beside every watch."""
    return "Divbast fixture plugin ran"
