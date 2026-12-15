// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

module github.com/divbast/changedetection-oci-image

go 1.27.4

// divbast-pins reads python/sources.toml, which people edit, and must
// refuse a key it does not know, and reads uv.lock, the pyproject.toml of
// Playwright and of each source release, and the Cargo.toml and
// Cargo.lock of each Rust build; the standard library has no TOML reader.
// It is the reader divbast/ci's apt lock uses, at the same version, and
// only that tool imports it, never the image's command.
require github.com/BurntSushi/toml v1.6.0
