# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# The images the acceptance suite runs beside changedetection.io's, each
# pinned by tag and digest. Nothing builds this file: the suite reads each
# FROM's image by its stage name, and Renovate's dockerfile manager reads
# it as it reads any Dockerfile, so the pins move as the Containerfile's
# do. The lint job verifies each image before the suite can run it, as the
# build job verifies the Containerfile's.

# The browser the app fetches pages with: divbast's Chromium, from
# divbast/chromium-oci-image, which ci's divbast-verify-images checks by
# that repository's attestation. It is public, so the suite's test jobs,
# which hold no registry login, can pull it.
FROM ghcr.io/divbast/chromium:159.0.8154.107@sha256:68db1cfcd95f9f8b4d9d35e91322f593a2a0271d5465d0190dbc96242a9bfb92 AS chromium
