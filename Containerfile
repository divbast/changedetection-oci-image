# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# changedetection.io's release, which tags the image: app-publish.yml
# reads it from this line, by the name build.yml gives as version-arg. The
# probe carries it too. CHANGEDETECTION_COMMIT is the commit the tag names,
# which the source stage checks out, and at which divbast/ci's
# divbast-pins and go run ./cmd/divbast-playwright read upstream's
# requirements.txt and Dockerfile. Renovate moves the two
# together, so they must stay adjacent and in this order.
ARG CHANGEDETECTION_VERSION=0.71.5
ARG CHANGEDETECTION_COMMIT=380a00902232d92cf23dd8bf765581f47eb60e2b
# Playwright, which upstream installs beside its requirements, built from
# playwright-python's release tag, PLAYWRIGHT_VERSION, at the commit the
# tag names, PLAYWRIGHT_COMMIT. Its driver is npm's playwright-core at the
# version playwright-python's setup.py bundles, checked by its sha512.
# go run ./cmd/divbast-playwright writes PLAYWRIGHT_DRIVER_VERSION and
# PLAYWRIGHT_CORE_SHA512 from PLAYWRIGHT_COMMIT, and its -check fails when
# they are stale, or when PLAYWRIGHT_VERSION is outside the range
# upstream's Dockerfile installs. The four must stay adjacent and in this
# order.
ARG PLAYWRIGHT_VERSION=1.56.0
ARG PLAYWRIGHT_COMMIT=75ceca04b7f4b29c1c026130696568fca68c9e88
ARG PLAYWRIGHT_DRIVER_VERSION=1.56.1
ARG PLAYWRIGHT_CORE_SHA512=86eb6b6b29f29f7d45f8189f99ef8fb3d56ae7d84ab940b3ec7d640ce701b3eda81a0b8a9164d4e746c15abb73df83945a6230a414d60f16913d7ac85e482f99
# The runtime: Docker Hardened Images' Python on Debian 13, with no shell,
# no package manager, its nonroot user 65532, and pip, setuptools and wheel,
# which DHI ships in it and nothing here runs. The app runs on its Python,
# from a venv the -dev image's Python of the same release builds:
# TOOLCHAIN_IMAGE, which the image also names in a label, for the plugin
# recipe to build with. Renovate moves the two in one PR, and divbast/ci's
# divbast-pins fails if they differ. Its version is also the Python the
# locks are generated for. CI verifies its signature by Docker before
# anything is built, as it does every stage's image below.
ARG RUNTIME_IMAGE=dhi.io/python:3.15.3-debian13@sha256:50f649ec1daf691d8e6d4717fa99fc73424fa2ded099817f1de431b364108832
ARG TOOLCHAIN_IMAGE=dhi.io/python:3.15.3-debian13-dev@sha256:ce53f8fe77aff375d3ca8559a83d6adbba4ff29b5f9d9e7835a2cb52ab49816d
# DHI's Node, on which Playwright's driver runs: its binary, at
# /usr/bin/node as in DHI's image, with its package's entry in
# /var/lib/dpkg/status.d, so the scan sees it as DHI's package. The
# release, from its tag, is what the build checks the driver runs.
ARG NODE_IMAGE=dhi.io/node:24.24.0-debian13@sha256:8fcb9970d5e80d20ba1c30dd09f3d5d1fd373d6e61d21f7bd8f81cc275010ffb
# The packages of uv.lock's app set the image builds from their source
# releases, against DHI's libraries: each with C or Rust code, which is
# any that ships a compiled wheel or no wheel, but those
# python/sources.toml takes PyPI's compiled wheels of. Every other package
# comes as its wheel. divbast/ci's divbast-pins writes it from uv.lock,
# and its -check fails when it is stale.
ARG PYTHON_FROM_SOURCE=aiohttp,brotli,cffi,chardet,charset-normalizer,cryptography,feedgen,frostwork,frozenlist,gevent,greenlet,hf-xet,jiter,jq,jstyleson,lazy-object-proxy,litellm,lxml,markupsafe,meteorjson,multidict,numpy,opencv-python-headless,pillow,propcache,psutil,pydantic-core,pyyaml,rapidfuzz,regex,rpds-py,tokenizers,websockets,yarl,zope-interface
# litellm's model cost map, the models' prices and limits, from the URL
# litellm itself fetches it from (the default of its
# LITELLM_MODEL_COST_MAP_URL, which the deps stage checks the locked
# release still names). It is deliberately unpinned: the fetch stage
# downloads it at every build, so the copy the image serves is as new as
# the build, and the publishing builds restore no cache. The deps stage
# compiles it into litellm in place of the copy litellm's source release
# carries, and the image sets LITELLM_LOCAL_MODEL_COST_MAP=True, so litellm
# serves it and never fetches the map itself.
ARG LITELLM_COST_MAP_URL=https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json
# The licences of everything the image ships beyond the runtime: this
# repository's, changedetection.io's, Go's and divbast/ci's supervise's,
# which PID 1 is built with, each Python package's and the crates their
# SBOMs list, the npm packages Playwright's driver bundles, every licence
# the copyright file of each DHI package added names, Node's, and
# poppler's and its libraries'. The
# libcheck stage's run of divbast/ci's check-licences.py, with
# build/licences_local.py beside it for the npm packages and Node, reads
# them from the tree the image takes, by build/licences.json for what
# declares no SPDX expression, and fails the build, naming the expression
# to set here, unless this is exactly them. divbast/ci's divbast-pins
# writes it, in every pull request that moves a Python package, from each
# package's metadata, the crates it reads from each source release's
# Cargo.lock and crates.io, and the table, whose other list holds the
# terms of what the tool cannot read before the build: the npm packages,
# DHI packages, Node and poppler.
# Which file carries which licence is in each package's dist-info, in
# /usr/share/doc/<package>/copyright, and in /usr/local/share/doc/poppler.
ARG LICENSES="BSD-2-Clause AND 0BSD AND Apache-2.0 AND Artistic-2.0 AND BlueOak-1.0.0 AND BSD-3-Clause AND BSL-1.0 AND bzip2-1.0.6 AND CC-BY-3.0 AND CC0-1.0 AND CDLA-Permissive-2.0 AND CNRI-Python AND FSFULLR AND FTL AND GPL-2.0-or-later AND GPL-3.0-or-later AND HPND-sell-variant AND ICU AND ISC AND LGPL-2.1-or-later AND Libpng AND LicenseRef-BSD-BY-LC-NE AND LicenseRef-BSD-like-with-advertising-clause AND LicenseRef-g10-permissive AND LicenseRef-OCB-1 AND LicenseRef-Public-Domain AND MIT AND MIT-0 AND MIT-CMU AND MPL-2.0 AND NAIST-2003 AND NTP AND OFL-1.1 AND PSF-2.0 AND Unicode-3.0 AND Unicode-DFS-2016 AND W3C AND X11 AND Zlib AND ZPL-2.1 AND ((Apache-2.0 WITH LLVM-exception) OR Apache-2.0 OR CC0-1.0) AND ((Apache-2.0 WITH LLVM-exception) OR Apache-2.0 OR MIT) AND (0BSD OR Apache-2.0 OR MIT) AND (Apache-2.0 OR BSD-1-Clause OR MIT) AND (Apache-2.0 OR BSD-2-Clause OR MIT) AND (Apache-2.0 OR BSD-2-Clause) AND (Apache-2.0 OR BSD-3-Clause OR Libpng) AND (Apache-2.0 OR BSD-3-Clause) AND (Apache-2.0 OR BSL-1.0 OR MIT) AND (Apache-2.0 OR BSL-1.0) AND (Apache-2.0 OR CC0-1.0 OR MIT OR Unlicense) AND (Apache-2.0 OR CC0-1.0 OR MIT-0) AND (Apache-2.0 OR GPL-2.0-only) AND (Apache-2.0 OR ISC OR MIT) AND (Apache-2.0 OR ISC OR MIT-0) AND (Apache-2.0 OR ISC) AND (Apache-2.0 OR LGPL-2.1-or-later OR MIT) AND (Apache-2.0 OR MIT OR Zlib) AND (Apache-2.0 OR MIT) AND (Apache-2.0 WITH LLVM-exception) AND (BSD-2-Clause OR CC0-1.0) AND (BSD-2-Clause OR LGPL-3.0-or-later) AND (BSD-3-Clause OR EPL-2.0) AND (BSD-3-Clause OR GPL-1.0-or-later) AND (BSD-3-Clause OR GPL-2.0-only) AND (BSD-3-Clause OR LGPL-2.1-or-later) AND (GPL-2.0-only OR GPL-3.0-only) AND (GPL-2.0-or-later OR LicenseRef-BSD-like-with-advertising-clause) AND (GPL-2.0-or-later WITH Autoconf-exception-2.0) AND (GPL-3.0-or-later WITH Autoconf-exception-3.0) AND (MIT OR Unlicense)"

FROM ${RUNTIME_IMAGE} AS runtime

FROM ${NODE_IMAGE} AS node

# pdftohtml, which PDF watches run, from divbast/native-tools' poppler
# carrier, built there from poppler's source and attested: ci's
# divbast-verify-images checks the attestation of this digest before the
# image builds, and Renovate moves the digest. The binary finds the
# libraries it carries in ../lib/poppler, by its RUNPATH.
FROM ghcr.io/divbast/poppler:changedetection@sha256:4c4debe7f3c71d1cca4d90a2ba9c1ce55c01738785b10d17e58f4cc576dca688 AS poppler

# The tools every build stage below uses, from DHI's own repository alone:
# Debian's sources are deleted first, so apt takes nothing DHI does not
# build: it fails on a package DHI has no build of, rather than falling
# back. The packages are apt.toml's toolchain stage, installed by ci's
# apt-locked at exactly the builds apt.lock.json locks for the
# architecture, every dependency included, and nothing more:
# divbast-apt-lock resolves the lock, and Renovate moves apt.toml and
# regenerates it. The C, C++ and Rust compilers; git and curl for the
# fetches; cmake for OpenCV and RapidFuzz; the headers of the libraries
# the source builds link, which the runtimelibs stage ships: libxml2 and
# libxslt for lxml, libjpeg-turbo, libpng and zlib for OpenCV and Pillow,
# jq's and oniguruma's for jq, and libyaml, which PyYAML's build looks
# for, though its binding does not build against DHI's
# (build/check-imports.py says why); and the locale sources localedef
# reads. DHI builds
# no ninja or meson: they come from uv.lock's group build. Python's headers come
# with the image.
FROM ${TOOLCHAIN_IMAGE} AS toolchain
ARG TARGETARCH
# divbast-ci is the named build context ci's builds pass, which hadolint cannot know
# hadolint ignore=DL3022
COPY --from=divbast-ci share/apt-lock/apt-locked /usr/local/bin/
COPY apt.lock.json /tmp/
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN rm /etc/apt/sources.list.d/debian.sources \
    && apt-locked install toolchain \
    && rm -rf /var/lib/apt/lists/*

# The files of every Python package, from uv.lock: uv, copied by digest,
# exports each set from the lock alone, with no network, each requirement
# with every sha256 the lock holds for it: the app's, the backends every
# source build shares (the group build), and those each build alone takes
# over them (build-jq, build-litellm, build-playwright). Then pip
# downloads each, and checks each file against those sha256s: the build
# backends as wheels; the app's packages that PYTHON_FROM_SOURCE names as
# their source releases, and every other as its wheel, by formats.txt,
# which check-imports.py reads too. pip download reads each source
# release's metadata by running its build backend, from the build venv,
# with the network on; nothing is built or installed here. Then the Rust
# crates of each source release, fetched by cargo, which checks each
# against that release's Cargo.lock: the one nearest its top, wherever it
# sits, as litellm's in litellm/rust and hf-xet's in hf_xet. A source
# release with a Cargo.toml near its top and no Cargo.lock fails the
# build, rather than letting cargo choose the crates. Only the files are
# unpacked: cargo fetch compiles nothing. Each fetch gets three retries,
# 10s, 30s and 90s apart, so one dropped connection does not cost the
# daily slot.
FROM toolchain AS fetch
ARG PYTHON_FROM_SOURCE
ARG LITELLM_COST_MAP_URL
COPY --from=ghcr.io/astral-sh/uv:0.14.0@sha256:63f073253f2826c7776cfd6072c08003422c4ada0ed87c7edc734ad2358f2c7f /uv /usr/local/bin/uv
COPY pyproject.toml uv.lock /src/
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN --network=none export UV_NO_CACHE=1 UV_PYTHON_DOWNLOADS=never; \
    uv export --project /src --frozen --no-emit-project --hashes --no-dev -o /src/app.txt; \
    for set in build build-jq build-litellm build-playwright; do \
        uv export --project /src --frozen --no-emit-project --hashes --only-group "${set}" -o "/src/${set}.txt"; \
    done; \
    [[ "${PYTHON_FROM_SOURCE}" =~ ^[a-z0-9.-]+(,[a-z0-9.-]+)*$ ]] \
        || { echo "ERROR: PYTHON_FROM_SOURCE is ${PYTHON_FROM_SOURCE}, which must be package names, lower case, joined by commas" >&2; exit 1; }; \
    printf -- '--only-binary :all:\n--no-binary %s\n' "${PYTHON_FROM_SOURCE}" >/src/formats.txt
RUN retry() { \
        for delay in 10 30 90; do "$@" && return 0; sleep "${delay}"; done; \
        "$@"; \
    }; \
    install -d /dl; \
    for set in build build-jq build-litellm build-playwright; do \
        retry python3 -m pip download --no-cache-dir --no-deps --require-hashes --only-binary=:all: -d /dl -r "/src/${set}.txt"; \
    done
RUN --network=none python3 -m venv /opt/build \
    && /opt/build/bin/pip install --no-index --find-links /dl --no-deps --require-hashes -r /src/build.txt
RUN retry() { \
        for delay in 10 30 90; do "$@" && return 0; sleep "${delay}"; done; \
        "$@"; \
    }; \
    export PATH="/opt/build/bin:${PATH}"; \
    retry /opt/build/bin/pip download --no-cache-dir --no-deps --require-hashes --no-build-isolation -d /dl \
        -r /src/app.txt -r /src/formats.txt; \
    export CARGO_HOME=/cargo; \
    for sdist in /dl/*.tar.gz; do \
        listing=$(tar -tzf "${sdist}"); \
        lock=$(awk -F/ '/(^|\/)Cargo\.lock$/ && NF <= 4 { print NF, $0 }' <<<"${listing}" | sort -n | sed -n '1s/^[0-9]* //p'); \
        manifest=$(awk -F/ '/(^|\/)Cargo\.toml$/ && NF <= 4 { print NF, $0 }' <<<"${listing}" | sort -n | sed -n '1s/^[0-9]* //p'); \
        [[ -n "${lock}${manifest}" ]] || continue; \
        if [[ -n "${lock}" ]]; then dir=${lock%Cargo.lock}; else dir=${manifest%Cargo.toml}; fi; \
        rm -rf /tmp/sdist; \
        install -d /tmp/sdist; \
        tar -xzf "${sdist}" -C /tmp/sdist; \
        if [[ ! -f "/tmp/sdist/${dir}Cargo.lock" ]]; then \
            echo "ERROR: ${sdist##*/} has Rust code and no Cargo.lock to hold its crates to" >&2; \
            exit 1; \
        fi; \
        retry cargo fetch --locked --manifest-path "/tmp/sdist/${dir}Cargo.toml"; \
        echo "${sdist##*/}: the crates of ${dir}Cargo.lock"; \
    done; \
    rm -rf /tmp/sdist
# litellm's model cost map, at LITELLM_COST_MAP_URL, unpinned, as its
# ARG says, with the same three retries. GitHub's raw site can fail a
# runner for longer than they last: the same file then comes from GitHub's
# API, with no token. A file that is not a JSON object with entries fails
# here; the libcheck stage then has litellm itself load it, as it loads a
# map it fetches.
RUN retry() { \
        for delay in 10 30 90; do "$@" && return 0; sleep "${delay}"; done; \
        "$@"; \
    }; \
    [[ "${LITELLM_COST_MAP_URL}" == https://* ]] \
        || { echo "ERROR: LITELLM_COST_MAP_URL is ${LITELLM_COST_MAP_URL}, which must be an https:// URL" >&2; exit 1; }; \
    get() { curl --fail --silent --show-error --proto '=https' --tlsv1.2 -o /src/cost-map.json "$@"; }; \
    if ! retry get "${LITELLM_COST_MAP_URL}"; then \
        [[ "${LITELLM_COST_MAP_URL}" =~ ^https://raw\.githubusercontent\.com/([^/]+/[^/]+)/([^/]+)/(.+)$ ]] || exit 1; \
        echo "asking GitHub's API for the cost map instead" >&2; \
        get -H 'Accept: application/vnd.github.raw+json' \
            "https://api.github.com/repos/${BASH_REMATCH[1]}/contents/${BASH_REMATCH[3]}?ref=${BASH_REMATCH[2]}"; \
    fi; \
    python3 -I -c 'import json, sys; m = json.load(open(sys.argv[1], "rb")); sys.exit(0 if isinstance(m, dict) and m else f"{sys.argv[1]}: not a JSON object with entries")' \
        /src/cost-map.json

# The Python packages: the pure ones from their wheels, and those with C or
# Rust code built here from their source releases, against DHI's
# libraries, with no network at all, but those python/sources.toml's
# wheels names: tiktoken, whose source release carries no Cargo.lock, nor
# does its tag, so its Rust crates could not be held to one; it comes as
# PyPI's compiled wheel for each architecture, which uv.lock names by
# sha256. Every build reads formats.txt, so pip builds exactly the
# packages PYTHON_FROM_SOURCE names.
# --check-build-dependencies holds each build to what its pyproject.toml
# asks for, from a build venv that never ships, whose bin/ comes first on
# PATH, since maturin, meson, ninja and cmake run as programs. Each Rust
# build works from the crates the fetch stage checked, with cargo offline;
# a crate that links OpenSSL takes DHI's, never one it vendors. Every
# extension is linked bound at load with a read-only relocation table,
# and compiled with FORTIFY_SOURCE, which setuptools adds to Python's own
# flags.
#
# The shared venv is the group build's. Three packages ask for a backend
# at a version no other build takes, so each builds in a venv of its own,
# which takes build's backends and then its own group's over them: jq,
# which asks for Cython 3.2.3 exactly; litellm, maturin 1.15.0; and
# Playwright, below, setuptools 80.9.0 and the rest of its
# pyproject.toml's pins.
#
# cffi, greenlet and numpy come first, from their source releases, and
# their wheels go into the shared venv: cryptography's and gevent's
# builds import cffi, gevent's reads greenlet's headers, and OpenCV's
# compiles against numpy. Each build of a subset takes its packages' own
# entries of the app's set, so pip still holds each to its sha256s.
FROM toolchain AS deps
ARG LITELLM_COST_MAP_URL
COPY --from=fetch /dl /dl
COPY --from=fetch /cargo /cargo
COPY --from=fetch /src/app.txt /src/build.txt /src/build-jq.txt /src/build-litellm.txt /src/formats.txt /src/cost-map.json /src/
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
ENV CARGO_HOME=/cargo \
    CARGO_NET_OFFLINE=true \
    OPENSSL_NO_VENDOR=1 \
    LDFLAGS="-Wl,-z,relro,-z,now" \
    CPPFLAGS="-D_FORTIFY_SOURCE=3"
# numpy's meson reads none of Python's flags, so CFLAGS give it the stack
# protector and FORTIFY_SOURCE, beside meson's own -O3; it finds no BLAS
# library, and uses the LAPACK routines it carries. part writes the
# entries of the app's set whose names pick matches, when want is 1, or
# does not, when it is 0, each with its sha256s.
RUN --network=none python3 -m venv /opt/build \
    && /opt/build/bin/pip install --no-index --find-links /dl --no-deps --require-hashes -r /src/build.txt \
    && wheel() { PATH="/opt/build/bin:${PATH}" /opt/build/bin/pip wheel --no-index --find-links /dl --no-deps --no-build-isolation \
        --check-build-dependencies -w /wheels -r /src/formats.txt "$@"; } \
    && part() { awk -v pick="$1" -v want="$2" \
        '/^#/ { next } /^[^ ]/ { name = $1; sub(/[=;].*/, "", name); keep = ((name ~ "^(" pick ")$") == want) } keep' \
        /src/app.txt >"/tmp/$3.txt"; } \
    && part 'cffi|greenlet' 1 first \
    && test "$(grep -Ec '^(cffi|greenlet)==' /tmp/first.txt)" = 2 \
    && wheel --require-hashes -r /tmp/first.txt \
    && part numpy 1 numpy \
    && test "$(grep -c '^numpy==' /tmp/numpy.txt)" = 1 \
    && CFLAGS="-fstack-protector-strong -D_FORTIFY_SOURCE=3" CXXFLAGS="-fstack-protector-strong -D_FORTIFY_SOURCE=3" \
        wheel --require-hashes -r /tmp/numpy.txt \
    && /opt/build/bin/pip install --no-index --no-deps /wheels/cffi-*.whl /wheels/greenlet-*.whl /wheels/numpy-*.whl \
    && rm /tmp/first.txt /tmp/numpy.txt
# Every other package but those built on their own below.
RUN --network=none awk \
        '/^#/ { next } /^[^ ]/ { name = $1; sub(/[=;].*/, "", name); keep = name !~ "^(cffi|greenlet|numpy|charset-normalizer|chardet|jq|litellm|opencv-python-headless)$" } keep' \
        /src/app.txt >/tmp/others.txt \
    && PATH="/opt/build/bin:${PATH}" /opt/build/bin/pip wheel --no-index --find-links /dl --no-deps --no-build-isolation \
        --check-build-dependencies --require-hashes -w /wheels -r /src/formats.txt -r /tmp/others.txt \
    && rm /tmp/others.txt
# charset-normalizer and chardet build their compiled modules only when
# asked: charset-normalizer with Cython, and chardet with mypyc and with
# Cython, by its two hatch hooks, each off unless named.
RUN --network=none awk \
        '/^#/ { next } /^[^ ]/ { name = $1; sub(/[=;].*/, "", name); keep = name ~ "^(charset-normalizer|chardet)$" } keep' \
        /src/app.txt >/tmp/speedups.txt \
    && test "$(grep -Ec '^(charset-normalizer|chardet)==' /tmp/speedups.txt)" = 2 \
    && CHARSET_NORMALIZER_USE_CYTHON=1 HATCH_BUILD_HOOK_ENABLE_MYPYC=true HATCH_BUILD_HOOK_ENABLE_CUSTOM=true \
        PATH="/opt/build/bin:${PATH}" /opt/build/bin/pip wheel --no-index --find-links /dl --no-deps --no-build-isolation \
        --check-build-dependencies --require-hashes -w /wheels -r /src/formats.txt -r /tmp/speedups.txt \
    && rm /tmp/speedups.txt
# OpenCV, from opencv-python-headless's source release, with the modules
# changedetection.io calls, core, imgproc and imgcodecs, the two OpenCV 5
# builds them on, flann and geometry, features, without which the Python
# binding's typing stubs fail and opencv-python's packaging with them, and
# the Python binding: against DHI's libjpeg-turbo, libpng and zlib, with
# none of the code it can bundle or download: no HarfBuzz, Flatbuffers,
# KleidiCV, or carotene, the hardware layer its 3rdparty tree carries for
# ARM; and no video, GUI, OpenEXR, TIFF, WebP, JPEG 2000, AVIF or JPEG XL.
# check-imports.py fails on any bundled code OpenCV's build information
# names.
RUN --network=none awk \
        '/^#/ { next } /^[^ ]/ { name = $1; sub(/[=;].*/, "", name); keep = name == "opencv-python-headless" } keep' \
        /src/app.txt >/tmp/opencv.txt \
    && test "$(grep -c '^opencv-python-headless==' /tmp/opencv.txt)" = 1 \
    && ENABLE_HEADLESS=1 CMAKE_BUILD_PARALLEL_LEVEL="$(nproc)" \
        CMAKE_ARGS="-DBUILD_LIST=core,imgproc,imgcodecs,features,python3 -DWITH_KLEIDICV=OFF -DWITH_CAROTENE=OFF -DWITH_HARFBUZZ=OFF -DWITH_FLATBUFFERS=OFF -DWITH_FFMPEG=OFF -DWITH_GTK=OFF -DWITH_QT=OFF \
-DBUILD_JPEG=OFF -DBUILD_PNG=OFF -DBUILD_TIFF=OFF -DBUILD_WEBP=OFF -DBUILD_OPENJPEG=OFF -DBUILD_ZLIB=OFF -DBUILD_OPENEXR=OFF \
-DWITH_TIFF=OFF -DWITH_WEBP=OFF -DWITH_OPENJPEG=OFF -DWITH_JASPER=OFF -DWITH_OPENEXR=OFF -DWITH_AVIF=OFF -DWITH_JPEGXL=OFF \
-DWITH_JPEG=ON -DWITH_PNG=ON -DWITH_SPNG=OFF -DWITH_GSTREAMER=OFF -DWITH_V4L=OFF -DWITH_1394=OFF -DWITH_OPENCL=OFF \
-DWITH_IPP=OFF -DWITH_ITT=OFF -DWITH_PROTOBUF=OFF -DWITH_EIGEN=OFF -DWITH_LAPACK=OFF" \
        PATH="/opt/build/bin:${PATH}" /opt/build/bin/pip wheel --no-index --find-links /dl --no-deps --no-build-isolation \
        --check-build-dependencies --require-hashes -w /wheels -r /src/formats.txt -r /tmp/opencv.txt \
    && rm /tmp/opencv.txt
# jq, against DHI's libjq and oniguruma rather than the copies its source
# release carries, in its own venv, with the Cython it asks for.
RUN --network=none python3 -m venv /opt/build-jq \
    && /opt/build-jq/bin/pip install --no-index --find-links /dl --no-deps --require-hashes -r /src/build.txt \
    && /opt/build-jq/bin/pip install --no-index --find-links /dl --no-deps --require-hashes -r /src/build-jq.txt \
    && awk \
        '/^#/ { next } /^[^ ]/ { name = $1; sub(/[=;].*/, "", name); keep = name == "jq" } keep' \
        /src/app.txt >/tmp/jq.txt \
    && test "$(grep -c '^jq==' /tmp/jq.txt)" = 1 \
    && JQPY_USE_SYSTEM_LIBS=1 PATH="/opt/build-jq/bin:${PATH}" /opt/build-jq/bin/pip wheel --no-index --find-links /dl --no-deps \
        --no-build-isolation --check-build-dependencies --require-hashes -w /wheels -r /src/formats.txt -r /tmp/jq.txt \
    && rm -rf /tmp/jq.txt /opt/build-jq
# litellm, in its own venv, with the maturin it asks for, from its source
# release unpacked, so that it carries the cost map the fetch stage
# downloaded: the archive's sha256 must be one uv.lock holds for it, as
# pip would check, and the release must still name LITELLM_COST_MAP_URL
# as where it fetches the map. The map replaces both copies the release
# carries: model_prices_and_context_window.json at its top, which its
# native module compiles in and serves under
# LITELLM_LOCAL_MODEL_COST_MAP=True, and
# litellm/model_prices_and_context_window_backup.json, which its Python
# reads. The release's own map is kept as /src/cost-map-release.json, for
# libcheck to compare the fetched one with. pip writes the wheel's RECORD
# from what it builds, so the new file's sha256 is the one it records;
# check-imports.py proves litellm serves the map.
RUN --network=none python3 -m venv /opt/build-litellm \
    && /opt/build-litellm/bin/pip install --no-index --find-links /dl --no-deps --require-hashes -r /src/build.txt \
    && /opt/build-litellm/bin/pip install --no-index --find-links /dl --no-deps --require-hashes -r /src/build-litellm.txt \
    && awk \
        '/^#/ { next } /^[^ ]/ { name = $1; sub(/[=;].*/, "", name); keep = name == "litellm" } keep' \
        /src/app.txt >/tmp/litellm.txt \
    && { [ "$(grep -c '^litellm==' /tmp/litellm.txt)" = 1 ] \
        || { echo "ERROR: litellm: /src/app.txt must name litellm== exactly once, and names it $(grep -c '^litellm==' /tmp/litellm.txt) times" >&2; exit 1; }; } \
    && version=$(sed -n 's/^litellm==\([^ ;]*\).*/\1/p' /tmp/litellm.txt) \
    && sdist="/dl/litellm-${version}.tar.gz" \
    && sum=$(sha256sum "${sdist}" | cut -d ' ' -f 1) \
    && { grep -qF -- "--hash=sha256:${sum}" /tmp/litellm.txt \
        || { echo "ERROR: litellm ${version}: ${sdist} has sha256 ${sum}, which uv.lock (as /src/app.txt) does not hold for it" >&2; exit 1; }; } \
    && install -d /tmp/litellm \
    && tar -xzf "${sdist}" -C /tmp/litellm \
    && src="/tmp/litellm/litellm-${version}" \
    && { grep -qF "\"${LITELLM_COST_MAP_URL}\"" "${src}/litellm/__init__.py" \
        || { echo "ERROR: litellm ${version}: ${src}/litellm/__init__.py does not name ${LITELLM_COST_MAP_URL} as where it fetches its cost map; the cost-map swap needs it" >&2; exit 1; }; } \
    && { [ -f "${src}/model_prices_and_context_window.json" ] \
        || { echo "ERROR: litellm ${version}: its source release has no model_prices_and_context_window.json at ${src}; the cost-map swap needs it" >&2; exit 1; }; } \
    && { [ -f "${src}/litellm/model_prices_and_context_window_backup.json" ] \
        || { echo "ERROR: litellm ${version}: its source release has no litellm/model_prices_and_context_window_backup.json at ${src}; the cost-map swap needs it" >&2; exit 1; }; } \
    && cp "${src}/model_prices_and_context_window.json" /src/cost-map-release.json \
    && cp /src/cost-map.json "${src}/model_prices_and_context_window.json" \
    && cp /src/cost-map.json "${src}/litellm/model_prices_and_context_window_backup.json" \
    && PATH="/opt/build-litellm/bin:${PATH}" /opt/build-litellm/bin/pip wheel --no-index --find-links /dl --no-deps \
        --no-build-isolation --check-build-dependencies -w /wheels "${src}" \
    && { compgen -G "/wheels/litellm-${version}-*.whl" >/dev/null \
        || { echo "ERROR: litellm ${version}: pip wheel left no /wheels/litellm-${version}-*.whl" >&2; exit 1; }; } \
    && rm -rf /tmp/litellm.txt /tmp/litellm /opt/build-litellm

# Playwright, from playwright-python's tag, by commit, which git checks
# against its hash; the tag is asked for separately, peeled if it is ever
# annotated, so a tag moved upstream fails the build. Its driver is npm's
# playwright-core tarball, checked by the sha512 the Containerfile pins.
# playwright-python's setup.py downloads its driver, a zip of Node and
# playwright-core, unless driver/ already holds it: the build writes that
# zip itself, from DHI's Node and the checked tarball, and setup.py, run
# as upstream wrote it, with no network, puts it into the wheel. The
# version is the tag's, given to setuptools-scm, since .git is gone. Its
# build venv takes the group build's backends, then build-playwright's
# exact pins over them.
FROM toolchain AS playwright
ARG PLAYWRIGHT_VERSION
ARG PLAYWRIGHT_COMMIT
ARG PLAYWRIGHT_DRIVER_VERSION
ARG PLAYWRIGHT_CORE_SHA512
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN retry() { \
        for delay in 10 30 90; do "$@" && return 0; sleep "${delay}"; done; \
        "$@"; \
    }; \
    git init -q /src; \
    git -C /src remote add origin https://github.com/microsoft/playwright-python.git; \
    retry git -C /src fetch -q --depth 1 origin "${PLAYWRIGHT_COMMIT}"; \
    git -C /src checkout -q --detach FETCH_HEAD; \
    head=$(git -C /src rev-parse HEAD); \
    test "${head}" = "${PLAYWRIGHT_COMMIT}"; \
    retry git -C /src ls-remote origin \
        "refs/tags/v${PLAYWRIGHT_VERSION}" "refs/tags/v${PLAYWRIGHT_VERSION}^{}" >/tmp/tag; \
    tagged=$(awk -v tag="refs/tags/v${PLAYWRIGHT_VERSION}" \
        '$2 == tag "^{}" { peeled = $1 } $2 == tag { plain = $1 } END { print (peeled != "" ? peeled : plain) }' /tmp/tag); \
    if [[ "${tagged}" != "${PLAYWRIGHT_COMMIT}" ]]; then \
        echo "tag v${PLAYWRIGHT_VERSION} names '${tagged}', the Containerfile pins ${PLAYWRIGHT_COMMIT}" >&2; \
        exit 1; \
    fi; \
    rm -rf /src/.git /tmp/tag; \
    retry curl -fsSL --proto '=https' --tlsv1.2 -o /tmp/playwright-core.tgz \
        "https://registry.npmjs.org/playwright-core/-/playwright-core-${PLAYWRIGHT_DRIVER_VERSION}.tgz"; \
    echo "${PLAYWRIGHT_CORE_SHA512}  /tmp/playwright-core.tgz" | sha512sum -c --quiet -
COPY --from=fetch /dl /dl
COPY --from=fetch /src/build.txt /src/build-playwright.txt /locks/
COPY --from=node /usr/bin/node /tmp/driver/node
RUN --network=none python3 -m venv /opt/build-playwright \
    && /opt/build-playwright/bin/pip install --no-index --find-links /dl --no-deps --require-hashes -r /locks/build.txt \
    && /opt/build-playwright/bin/pip install --no-index --find-links /dl --no-deps --require-hashes -r /locks/build-playwright.txt
# The driver's zip, as setup.py would download it: node, and
# playwright-core's package/, each file's mode kept, which setup.py
# restores when it unpacks it.
RUN --network=none tar -xzf /tmp/playwright-core.tgz -C /tmp/driver \
    && case "$(uname -m)" in x86_64) zip=linux ;; aarch64) zip=linux-arm64 ;; *) echo "ERROR: no driver for $(uname -m)" >&2; exit 1 ;; esac \
    && install -d /src/driver \
    && python3 -I - "/tmp/driver" "/src/driver/playwright-${PLAYWRIGHT_DRIVER_VERSION}-${zip}.zip" <<'EOF'
import os, sys, zipfile
root, out = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    for here, _, files in os.walk(root):
        for name in sorted(files):
            path = os.path.join(here, name)
            info = zipfile.ZipInfo.from_file(path, os.path.relpath(path, root))
            with open(path, "rb") as f:
                z.writestr(info, f.read(), zipfile.ZIP_DEFLATED)
EOF

# The wheel, with no network: setup.py finds its driver's zip in driver/.
WORKDIR /src
RUN --network=none SETUPTOOLS_SCM_PRETEND_VERSION="${PLAYWRIGHT_VERSION}" PATH="/opt/build-playwright/bin:${PATH}" \
        /opt/build-playwright/bin/pip wheel --no-index --no-deps --no-build-isolation --check-build-dependencies -w /wheels . \
    && wheels=(/wheels/playwright-"${PLAYWRIGHT_VERSION}"-py3-none-manylinux*_"$(uname -m)".whl) \
    && test -f "${wheels[0]}" \
    && echo "${wheels[0]##*/}"

# changedetection.io at its release, fetched by commit, which git checks
# against its hash. Upstream's tags are not signed, so the commit is the
# pin; the tag is asked for separately, peeled if it is ever annotated,
# so a tag moved upstream fails the build instead of shipping a commit no
# release names. .git goes once checked.
FROM toolchain AS source
ARG CHANGEDETECTION_VERSION
ARG CHANGEDETECTION_COMMIT
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN retry() { \
        for delay in 10 30 90; do "$@" && return 0; sleep "${delay}"; done; \
        "$@"; \
    }; \
    git init -q /src; \
    git -C /src remote add origin https://github.com/dgtlmoon/changedetection.io.git; \
    retry git -C /src fetch -q --depth 1 origin "${CHANGEDETECTION_COMMIT}"; \
    git -C /src checkout -q --detach FETCH_HEAD; \
    head=$(git -C /src rev-parse HEAD); \
    test "${head}" = "${CHANGEDETECTION_COMMIT}"; \
    retry git -C /src ls-remote origin \
        "refs/tags/${CHANGEDETECTION_VERSION}" "refs/tags/${CHANGEDETECTION_VERSION}^{}" >/tmp/tag; \
    tagged=$(awk -v tag="refs/tags/${CHANGEDETECTION_VERSION}" \
        '$2 == tag "^{}" { peeled = $1 } $2 == tag { plain = $1 } END { print (peeled != "" ? peeled : plain) }' /tmp/tag); \
    if [[ "${tagged}" != "${CHANGEDETECTION_COMMIT}" ]]; then \
        echo "tag ${CHANGEDETECTION_VERSION} names '${tagged}', the Containerfile pins ${CHANGEDETECTION_COMMIT}" >&2; \
        exit 1; \
    fi; \
    rm -rf /src/.git /tmp/tag

# The app's venv, at the path it has in the runtime, with no pip of its
# own: every wheel installed into it by the build venv's pip, then pip's
# own check that each package's requirements are met there, judged by
# python/pip_check.py: a missing package passes only if pyproject.toml's
# override-dependencies drops it, from python/sources.toml's drop, as uv
# did; any other answer of pip's fails. Playwright's
# driver then runs DHI's Node, at /usr/bin/node, which the runtimelibs
# stage ships: its own copy in the wheel becomes a link to it, and its
# RECORD line loses the copy's hash. Then the app's tree as upstream's
# image ships it: changedetectionio, its tests included, as the pytest
# packages in the venv are, changedetection.py and the API's
# specification, with the translations compiled as upstream's image
# compiles them. /opt/plugins, empty, is where the plugin recipe installs:
# a .pth file in the venv's site-packages puts it on Python's path, after
# the venv's own packages, so a plugin can add packages but never replace
# one the app ships, as PYTHONPATH, which goes before them, would let it.
# The build fails unless the venv's Python puts it there, after them.
# Bytecode, at optimisation level 0, as the app runs, compiled now since
# the root is read-only at run time: a hash-based .pyc that is never
# checked against its source needs no timestamp, so the same sources give
# the same files. pip installs with --no-compile and compileall forces
# (-f): compileall leaves a file it finds current whatever mode it is asked
# for, so a timestamp .pyc pip or a build step wrote would stay, and goes
# stale once the export rewrites every mtime.
FROM deps AS app
COPY --from=playwright /wheels/ /wheels/
COPY --from=source /src /src
COPY pyproject.toml python/pip_check.py /pins/
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN --network=none python3 -m venv --without-pip /app/venv \
    && /opt/build/bin/pip --python /app/venv/bin/python install --no-index --no-deps --no-compile /wheels/*.whl \
    && python3 -I /pins/pip_check.py /pins/pyproject.toml /opt/build/bin/pip --python /app/venv/bin/python check \
    && site=$(/app/venv/bin/python -c 'import sysconfig; print(sysconfig.get_path("purelib"))') \
    && test -x "${site}/playwright/driver/node" \
    && ln -sf /usr/bin/node "${site}/playwright/driver/node" \
    && record=("${site}"/playwright-*.dist-info/RECORD) \
    && sed -i 's|^playwright/driver/node,.*$|playwright/driver/node,,|' "${record[0]}" \
    && grep -qx 'playwright/driver/node,,' "${record[0]}" \
    && cp -a /src/changedetectionio /app/changedetectionio \
    && cp /src/changedetection.py /app/changedetection.py \
    && install -D -m 0644 /src/docs/api-spec.yaml /app/docs/api-spec.yaml \
    && /app/venv/bin/pybabel compile -d /app/changedetectionio/translations >/tmp/babel.log 2>&1 \
    && mo=$(find /app/changedetectionio/translations -name '*.mo' | wc -l) \
    && if ((mo < 10)); then echo "ERROR: pybabel compiled ${mo} translations" >&2; cat /tmp/babel.log >&2; exit 1; fi \
    && echo "${mo} translations" \
    && install -d /opt/plugins \
    && echo /opt/plugins >"${site}/divbast-plugins.pth" \
    && /app/venv/bin/python -I -B -c 'import sys; p = sys.path; s = sys.argv[1]; sys.exit(0 if s in p and "/opt/plugins" in p and p.index("/opt/plugins") > p.index(s) else "ERROR: /opt/plugins is not on the path after %s: %s" % (s, p))' "${site}" \
    && python3 -m compileall -q -f -j0 --invalidation-mode unchecked-hash /app/venv/lib /app/changedetectionio /app/changedetection.py

# The 17 locales upstream's image generates, one for each UI translation,
# so prices and numbers read as each language writes them, built with
# glibc's localedef into the archive glibc reads. check-locales fails the
# build when upstream's Dockerfile lists other locales than these.
FROM toolchain AS locales
COPY build/check-locales.sh /usr/local/bin/check-locales
COPY --from=source /src/Dockerfile /tmp/upstream.Dockerfile
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN for l in cs_CZ de_DE en_GB en_US es_ES fr_FR id_ID it_IT ja_JP ko_KR pl_PL pt_BR ru_RU tr_TR uk_UA zh_CN zh_TW; do \
        localedef -i "${l}" -f UTF-8 "${l}.UTF-8"; \
    done \
    && check-locales /tmp/upstream.Dockerfile \
    && install -D -m 0644 /usr/lib/locale/locale-archive /out/usr/lib/locale/locale-archive

# The system libraries the Python packages and Node need beyond the
# runtime's own, from DHI's repository: apt.toml's runtimelibs stage, each
# .deb downloaded by ci's apt-locked at the build and sha256 apt.lock.json
# locks for the architecture, and unpacked into /out, which the image takes
# as it is. A runtime has no dpkg to install
# them, so each package's control file goes to
# /var/lib/dpkg/status.d/<name>, as DHI lists the runtime's own packages
# there, and the scanners read it, with its md5sums, the list of its
# files, beside it as status.d/<name>.md5sums, byte for byte. The list is
# what lxml links, libxml2 and libxslt, with libgcrypt and libgpg-error,
# which libxslt depends on; libjpeg-turbo and libpng, which OpenCV and
# Pillow link; and jq and oniguruma, which jq links. DHI's Node comes from its image with its own entry and
# md5sums. apt-get check then proves every package's dependencies are met
# by the runtime's packages and these. No maintainer script runs, and
# none is needed: the libraries are found in the loader's default
# directories.
FROM toolchain AS runtimelibs
ARG TARGETARCH
COPY --from=runtime /var/lib/dpkg/status.d /runtime/var/lib/dpkg/status.d
COPY --from=node /usr/bin/node /out/usr/bin/node
COPY --from=node /usr/share/doc/ /tmp/node/doc/
COPY --from=node /var/lib/dpkg/status.d/ /tmp/node/status.d/
COPY --from=node /var/lib/dpkg/info/ /tmp/node/info/
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
WORKDIR /tmp/debs
RUN apt-locked download runtimelibs /tmp/debs; \
    install -d /out/var/lib/dpkg/status.d /out/usr/share/doc; \
    for deb in /tmp/debs/*.deb; do \
        name=$(dpkg-deb -f "${deb}" Package); \
        if [[ -e "/runtime/var/lib/dpkg/status.d/${name}" ]]; then \
            echo "ERROR: the runtime already ships ${name}" >&2; \
            exit 1; \
        fi; \
        dpkg-deb -x "${deb}" /out; \
        dpkg-deb -f "${deb}" >"/out/var/lib/dpkg/status.d/${name}"; \
        rm -rf /tmp/ctl; \
        dpkg-deb -e "${deb}" /tmp/ctl; \
        if [[ -f /tmp/ctl/md5sums ]]; then cp /tmp/ctl/md5sums "/out/var/lib/dpkg/status.d/${name}.md5sums"; fi; \
    done; \
    nodes=(/tmp/node/status.d/nodejs-*); \
    if ((${#nodes[@]} != 1)); then echo "ERROR: DHI's Node image lists ${#nodes[@]} nodejs packages, not one" >&2; exit 1; fi; \
    name=${nodes[0]##*/}; \
    cp "${nodes[0]}" "/out/var/lib/dpkg/status.d/${name}"; \
    cp "/tmp/node/info/${name}.md5sums" "/out/var/lib/dpkg/status.d/${name}.md5sums"; \
    cp -a "/tmp/node/doc/${name}" "/out/usr/share/doc/${name}"; \
    grep -qx 'usr/bin/node' <(awk '{ print $2 }' "/out/var/lib/dpkg/status.d/${name}.md5sums"); \
    for f in /runtime/var/lib/dpkg/status.d/* /out/var/lib/dpkg/status.d/*; do \
        [[ "${f}" != *.md5sums ]] || continue; \
        sed '1a Status: install ok installed' "${f}"; \
        echo; \
    done >/tmp/status; \
    if ! apt-get check -o Dir::State::status=/tmp/status >/tmp/check 2>&1; then \
        cat /tmp/check >&2; \
        echo "ERROR: a runtime package needs one apt.lock.json does not download: add it to the runtimelibs stage of apt.toml and regenerate the lock" >&2; \
        exit 1; \
    fi; \
    rm -rf /out/usr/share/man /out/usr/share/lintian /out/usr/share/bug /tmp/debs/*.deb /tmp/status /tmp/check /tmp/ctl /tmp/node /var/lib/apt/lists/*; \
    echo "$(find /out/var/lib/dpkg/status.d -type f ! -name '*.md5sums' | wc -l) packages unpacked"

# The SBOM of what no scanner sees in the image: pdftohtml and the
# libraries beside it, which the carrier describes in its own records,
# each by the identifier the scan matches it by. ci's divbast-scan reads it
# through the label below. Each component stays as the carrier gave it;
# this adds only where poppler's binary sits in this image, and fails the
# build if the carrier names no poppler component the scan can match.
FROM toolchain AS sbom
COPY --from=poppler /records/sbom.cdx.json /tmp/sbom/poppler.cdx.json
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN install -d /out \
    && python3 -I - >/out/sbom.cdx.json <<'EOF'
import json, sys
carrier = json.load(open("/tmp/sbom/poppler.cdx.json"))
poppler = [c for c in carrier["components"] if c["name"] == "poppler"]
if len(poppler) != 1:
    sys.exit("the carrier's SBOM must hold exactly one poppler component, not %d" % len(poppler))
if not (poppler[0].get("cpe") or poppler[0].get("purl")):
    sys.exit("the carrier's poppler component has neither a cpe nor a purl, so the scan could not match it")
poppler[0].setdefault("properties", []).append({"name": "path", "value": "/usr/local/bin/pdftohtml"})
json.dump({"bomFormat": "CycloneDX", "specVersion": "1.6", "version": 1, "components": carrier["components"]}, sys.stdout, indent=2)
print()
EOF

# Every ELF the image adds, in a chroot of the final tree, must find every
# library it needs there: the venv's compiled modules, pdftohtml and the
# libraries it carries, DHI's Node, and the packages above. The carrier's
# libraries find each other in their own directory, as pdftohtml finds
# them, by its RUNPATH, once it has loaded the first. A package file
# that would replace one of the runtime's fails too. Then
# check-imports.py, by the venv's Python in that chroot, proves what the
# venv must hold: changedetection.io's imports load; each package built
# from source loads its compiled modules, and tiktoken its from PyPI's
# wheel; OpenCV holds the modules asked for alone, with no FFmpeg and no
# bundled code, and compares two screenshots; litellm serves the cost
# map the fetch stage downloaded, not the release's own, and that map
# holds at least half as many entries as the release's;
# Playwright is PLAYWRIGHT_VERSION, and its driver runs DHI's Node of
# NODE_IMAGE's release; every package's requirements are met; the venv
# holds no pip, setuptools or wheel; and every source file has its
# bytecode. It runs with -B, so it writes none itself, and with the two
# variables the final stage's ENV sets for litellm and hf-xet, given here,
# since this stage builds from the toolchain and cannot take the final
# stage's ENV; test/acceptance/imports' TestImageEnv holds the image's own
# ENV to the same values. pdftohtml runs
# there once, by the loader: without /proc, which a build cannot mount in
# the chroot, the loader cannot read where pdftohtml is to resolve its
# RUNPATH, $ORIGIN/../lib/poppler, when the kernel starts it. The image
# takes the packages and the locales from this stage, so none ships unless
# the check passed. Last, divbast/ci's check-licences.py, by the
# toolchain's Python, holds LICENSES to what the tree declares, as the
# comment above it says; build/licences_local.py, beside it, reads the npm
# packages Playwright's driver bundles and DHI's Node for it.
FROM runtimelibs AS libcheck
ARG PLAYWRIGHT_VERSION
ARG PLAYWRIGHT_DRIVER_VERSION
ARG NODE_IMAGE
ARG LICENSES
COPY --from=locales /out/ /out/
COPY --from=runtime / /check/
COPY --from=app /app /check/app
COPY --from=app /opt/plugins /check/opt/plugins
COPY --from=poppler /pdftohtml /check/usr/local/bin/pdftohtml
COPY --from=poppler /lib/ /check/usr/local/lib/poppler/
COPY --from=fetch /src/formats.txt /src/cost-map.json /check/tmp/
COPY pyproject.toml /check/tmp/
COPY --from=deps /src/cost-map-release.json /check/tmp/
COPY build/check-imports.py /check/tmp/
# divbast-ci is the named build context ci's builds pass, which hadolint cannot know
# hadolint ignore=DL3022
COPY --from=divbast-ci share/pins/check-licences.py /tmp/licences/
COPY build/licences_local.py build/licences.json /tmp/licences/
COPY --from=sbom /out/sbom.cdx.json /tmp/licences/
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN --network=none while read -r f; do \
        if [[ -e "/check/${f}" || -L "/check/${f}" ]]; then \
            echo "ERROR: the runtime packages would replace the runtime's own /${f}" >&2; \
            exit 1; \
        fi; \
    done < <(find /out ! -type d -printf '%P\n'); \
    cp -a /out/. /check/; \
    cp /usr/bin/env /check/tmp/env; \
    mapfile -t added < <(find /out -type f -printf '/check/%P\n'); \
    interp=$(readelf -lW /check/usr/local/bin/pdftohtml | sed -n 's/.*Requesting program interpreter: \(.*\)\]$/\1/p'); \
    printf '\177ELF' >/tmp/elf; \
    files=0; \
    : >/tmp/missing; \
    while IFS= read -r -d '' f; do \
        cmp -s -n 4 "${f}" /tmp/elf || continue; \
        dyn=$(readelf -d "${f}" 2>/dev/null) || dyn=; \
        [[ "${dyn}" == *"(NEEDED)"* ]] || continue; \
        path=${f#/check}; \
        files=$((files + 1)); \
        libs=(); \
        if [[ "${path}" == /usr/local/lib/poppler/* ]]; then libs=(LD_LIBRARY_PATH=/usr/local/lib/poppler); fi; \
        if ! chroot /check /tmp/env LD_TRACE_LOADED_OBJECTS=1 "${libs[@]}" "${interp}" "${path}" >/tmp/list 2>&1; then \
            echo "${path}: the loader failed on it" >>/tmp/missing; \
            sed "s|^|${path}: |" /tmp/list >>/tmp/missing; \
        fi; \
        grep 'not found' /tmp/list | sed "s|^|${path}: |" >>/tmp/missing || true; \
    done < <(find /check/app /check/usr/local "${added[@]}" \
        -type f \( -name '*.so' -o -name '*.so.*' -o -perm -u+x \) -print0); \
    if [[ -s /tmp/missing ]]; then \
        sort -u /tmp/missing >&2; \
        echo "ERROR: these files need libraries the image does not ship" >&2; \
        exit 1; \
    fi; \
    echo "${files} ELF files find every library they need"; \
    node=${NODE_IMAGE#*:}; \
    node=${node%%-*}; \
    chroot /check /tmp/env HOME=/tmp LITELLM_LOCAL_MODEL_COST_MAP=True HF_XET_LOG_DEST=/dev/null /app/venv/bin/python -I -B /tmp/check-imports.py \
        --formats /tmp/formats.txt --pyproject /tmp/pyproject.toml --cost-map /tmp/cost-map.json --release-cost-map /tmp/cost-map-release.json --playwright "${PLAYWRIGHT_VERSION}" --driver "${PLAYWRIGHT_DRIVER_VERSION}" --node "${node}" \
        /app/venv/lib /app/changedetectionio /app/changedetection.py; \
    chroot /check "${interp}" /usr/local/bin/pdftohtml -v >/tmp/pdftohtml 2>&1 || true; \
    cat /tmp/pdftohtml; \
    grep -q '^pdftohtml version ' /tmp/pdftohtml; \
    sites=(/check/app/venv/lib/python3*/site-packages); \
    python3 -I /tmp/licences/check-licences.py --table /tmp/licences/licences.json --site "${sites[0]}" \
        --notices "${sites[0]}/playwright/driver/package/ThirdPartyNotices.txt" \
        --added /out/var/lib/dpkg/status.d --root /check --sbom /tmp/licences/sbom.cdx.json --expect "${LICENSES}"; \
    rm -rf /check /tmp/elf /tmp/list /tmp/missing /tmp/pdftohtml /tmp/licences

# The image's own command: PID 1 around changedetection.io's Python, and
# the HEALTHCHECK's probe. Static, on the standard library and
# divbast/ci's supervise.
FROM dhi.io/golang:1.27.5-debian13-dev@sha256:6d6c36cd73b3d39f751174fc4bb75884085d6c69ab8d2f07be4ec571baa4c3eb AS probe
ARG CHANGEDETECTION_VERSION
WORKDIR /src
# The root module takes one package from divbast/ci, supervise, which
# starts and reaps PID 1's children: go.mod replaces divbast/ci with .ci,
# so the build needs ci's go.mod and that package there, and nothing else
# of ci, and no network. The acceptance suite is the test module's, which
# the build never reads
COPY go.mod ./
# divbast-ci is the named build context ci's builds pass, which hadolint cannot know
# hadolint ignore=DL3022
COPY --from=divbast-ci go.mod .ci/go.mod
# hadolint ignore=DL3022
COPY --from=divbast-ci supervise/ .ci/supervise/
COPY cmd/divbast-changedetection/ cmd/divbast-changedetection/
COPY internal/probe/ internal/probe/
COPY internal/program/ internal/program/
COPY internal/secret/ internal/secret/
RUN CGO_ENABLED=0 GOFLAGS=-mod=readonly GOTOOLCHAIN=local \
    go build -trimpath -ldflags "-s -w -X main.version=${CHANGEDETECTION_VERSION}" \
    -o /out/divbast-changedetection ./cmd/divbast-changedetection \
    && install -d /out/datastore

FROM runtime
ARG CHANGEDETECTION_VERSION
ARG TOOLCHAIN_IMAGE
ARG LICENSES

# Root-owned, and never written: the app writes to /datastore and /tmp
# alone. The runtime's extra packages, Node and the locales come from the
# stage that checked them, with their entries in /var/lib/dpkg/status.d.
COPY --from=libcheck /out /
COPY --from=app /app /app
COPY --from=app /opt/plugins /opt/plugins
COPY --from=poppler /pdftohtml /usr/local/bin/pdftohtml
COPY --from=poppler /lib/ /usr/local/lib/poppler/
# The licences poppler and the libraries beside it ship under
COPY --from=poppler /doc/poppler /usr/local/share/doc/poppler
COPY --from=sbom /out/sbom.cdx.json /usr/local/share/divbast/sbom.cdx.json
COPY --from=probe /out/divbast-changedetection /usr/local/bin/divbast-changedetection
# The datastore, empty and uid 65532's, and not a VOLUME: a new named
# volume mounted here takes its owner from it, so the app can write to it.
COPY --from=probe --chown=65532:65532 /out/datastore /datastore

# Numbers and prices in en_US's form, as upstream's image sets; no .pyc
# written at run time, on a read-only root, which the build compiled
# already; each log line to the engine as it is written; temporary files
# in /tmp, the one tmpfs, 2 GiB in the contract, as a backup's restore
# unpacks the whole backup there; and no check for a newer release,
# which users may turn on with DISABLE_VERSION_CHECK=false. Playwright
# needs nothing set: the app only connects to a browser over
# PLAYWRIGHT_DRIVER_URL, which never looks for a browser of Playwright's
# own, and never fetches one. litellm serves the model cost map the build
# compiled into it (LITELLM_COST_MAP_URL, above), and never fetches the
# map from GitHub when the app imports it. hf-xet, which
# huggingface_hub brings, writes its own log lines to /dev/null: by
# default it opens a log file under $HOME, which is read-only, and prints
# that it cannot to stdout each time it is imported. The empty value its
# documentation gives for logging to the console is read as unset by
# hf-xet 1.8.0, and its file logging is at INFO. Its errors still reach
# the app as Python exceptions.
ENV LC_ALL=en_US.UTF-8 \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    TMPDIR=/tmp \
    DISABLE_VERSION_CHECK=true \
    LITELLM_LOCAL_MODEL_COST_MAP=True \
    HF_XET_LOG_DEST=/dev/null

# The licences label is LICENSES, above, which libcheck held to what the
# image ships. The SBOM label is what ci's scan reads. The plugin recipe
# builds in the -dev image named here, whose Python is the runtime's.
LABEL org.opencontainers.image.source="https://github.com/divbast/changedetection-oci-image" \
    org.opencontainers.image.url="https://github.com/divbast/changedetection-oci-image" \
    org.opencontainers.image.title="changedetection.io" \
    org.opencontainers.image.version="${CHANGEDETECTION_VERSION}" \
    org.opencontainers.image.licenses="${LICENSES}" \
    io.github.divbast.scan.sboms="/usr/local/share/divbast/sbom.cdx.json" \
    io.github.divbast.plugins.python-dev="${TOOLCHAIN_IMAGE}"

EXPOSE 5000
# The start period, the timeout and the retries are the other divbast
# images'; the app was healthy about 6 s after its start, well inside
# the start period. Podman reads no
# HEALTHCHECK from an image published as an OCI index: its users pass the
# same array as --health-cmd.
HEALTHCHECK --interval=30s --timeout=10s --start-period=60s --retries=3 \
    CMD ["/usr/local/bin/divbast-changedetection", "health"]
USER 65532:65532
# PID 1 checks the settings and /datastore, runs changedetection.io, passes
# a stop on to it as SIGTERM, and collects every process that ends in the
# container.
ENTRYPOINT ["/usr/local/bin/divbast-changedetection", "serve"]
