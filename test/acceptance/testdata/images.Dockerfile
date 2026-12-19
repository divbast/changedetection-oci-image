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
FROM ghcr.io/divbast/chromium:159.0.8154.112@sha256:fb1bb4831fd8677967dbd8ca4effadac8aa8e0981d4ac70b2ff1ee1e5e1c899e AS chromium
