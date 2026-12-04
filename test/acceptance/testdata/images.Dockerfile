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
FROM ghcr.io/divbast/chromium:156.0.8078.114@sha256:fd9081ba236afb277bbafad35cdebe4212c6571fc6691bc68609b40bfb4099fe AS chromium
