# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

"""Check the image's Python tree, in a chroot of the final image, before the image takes it.

Run by the venv's own Python, with -I: what changedetection.io imports
must load, each package built from source must have built its compiled
modules and load them, OpenCV must hold only the modules it was built
for and compare screenshots, litellm must serve the cost map the build
fetched, Playwright must be the release the
Containerfile builds and run its driver on DHI's Node, every package's
requirements must be met, the venv must hold no pip, setuptools or wheel,
and every source file must have its bytecode. Every failure is printed,
one line each, and the exit status is 1 if there was any.
"""

import argparse
import importlib
import importlib.metadata
import os
import pathlib
import re
import subprocess
import sys
import sysconfig
import tomllib
import types
lazy from collections.abc import Callable

# The packages the image builds from source that install no
# compiled module: feedgen and jstyleson, whose source releases hold no
# compiled code, and PyYAML, whose libyaml binding does not build against
# DHI's libyaml, which declares yaml_set_max_nest_level without the
# LIBYAML_FEATURE_NEST_DEPTH_CONTROL macro PyYAML reads, so PyYAML's
# build skips it and PyYAML runs on its pure-Python parser. Each must stay
# pure Python, so a binding that starts to build fails here, for review.
PURE = frozenset({"feedgen", "jstyleson", "pyyaml"})

# For each other package the image builds from source, the
# compiled modules it must have built and must load: those a pure-Python
# fallback would stand in for if the build had left them out, and for the
# rest its one compiled module. OpenCV's cv2 is a Python package that
# loads its compiled module itself, and copies its functions into the
# package, keeping no module of its own: module:function names a function
# that must be compiled code, a builtin function, as only an extension
# gives. An empty list stands for every shared object the package
# installed, whatever its name: litellm renamed its one compiled module in
# a minor release, and has no pure-Python fallback for it.
COMPILED = {
    "aiohttp": [
        "aiohttp._http_parser",
        "aiohttp._http_writer",
        "aiohttp._websocket.mask",
        "aiohttp._websocket.reader_c",
    ],
    "brotli": ["_brotli"],
    "cffi": ["_cffi_backend"],
    "chardet": ["chardet._kernel", "chardet.pipeline.utf8", "chardet.pipeline.orchestrator"],
    "charset-normalizer": ["charset_normalizer.md", "charset_normalizer.cd"],
    "cryptography": ["cryptography.hazmat.bindings._rust"],
    "frostwork": ["frostwork._frostwork"],
    "frozenlist": ["frozenlist._frozenlist"],
    "gevent": ["gevent.libev.corecext", "gevent._gevent_cgreenlet"],
    "greenlet": ["greenlet._greenlet"],
    "hf-xet": ["hf_xet.hf_xet"],
    "jiter": ["jiter.jiter"],
    "jq": ["jq"],
    "lazy-object-proxy": ["lazy_object_proxy.cext"],
    "litellm": [],
    "lxml": ["lxml.etree", "lxml.objectify"],
    "markupsafe": ["markupsafe._speedups"],
    "meteorjson": ["meteorjson.meteorjson"],
    "multidict": ["multidict._multidict"],
    "numpy": ["numpy._core._multiarray_umath"],
    "opencv-python-headless": ["cv2:imdecode"],
    "pillow": ["PIL._imaging"],
    "propcache": ["propcache._helpers_c"],
    "psutil": ["psutil._psutil_linux"],
    "pydantic-core": ["pydantic_core._pydantic_core"],
    "rapidfuzz": ["rapidfuzz.fuzz_cpp", "rapidfuzz.distance._initialize_cpp"],
    "regex": ["regex._regex"],
    "rpds-py": ["rpds.rpds"],
    "tokenizers": ["tokenizers.tokenizers"],
    "websockets": ["websockets.speedups"],
    "yarl": ["yarl._quoting_c"],
    "zope-interface": ["zope.interface._zope_interface_coptimizations"],
}

# The one package the image takes PyPI's compiled wheels of, rather than
# its source release, as python/sources.toml's wheels says: tiktoken,
# whose source release carries no Cargo.lock to hold its Rust crates to.
# Its compiled module must load, from a manylinux wheel, and it must stay
# out of --no-binary.
WHEELS = {"tiktoken": ["tiktoken._tiktoken"]}

# What changedetection.io imports beside the compiled modules above, which
# must load.
IMPORTS = ["litellm", "gevent", "jq", "meteorjson", "rapidfuzz", "lxml", "cryptography", "playwright", "cv2"]

# The OpenCV modules the build asks for: core, imgproc and imgcodecs,
# which changedetection.io calls; features, without which the Python
# binding's typing stubs fail, and opencv-python's packaging with them;
# the two OpenCV 5 builds those on, flann and geometry; and the binding.
OPENCV_MODULES = frozenset({"core", "flann", "geometry", "features", "imgproc", "imgcodecs", "python3"})

# The screenshot the OpenCV check compares, and the block it changes in
# it: corners, and how far from them the comparison may find its edge
# after the blur.
SCREEN = (240, 320)
BLOCK = ((100, 80), (160, 120))
SLACK = 5
# The part of the changed screenshot the template match must find where
# it was cut from, and the score it must reach there
CUT = ((90, 70), (170, 130))
MATCHED = 0.99

# The packages the venv must not hold: nothing installs into it at run
# time.
INSTALLERS = frozenset({"pip", "setuptools", "wheel"})


def canonical(name: str) -> str:
    """Return name normalised as PEP 503 says."""
    return re.sub(r"[-_.]+", "-", name).lower()


def from_source(formats: pathlib.Path) -> set[str]:
    """Return the packages the formats file's --no-binary line names."""
    for line in formats.read_text(encoding="utf-8").splitlines():
        if line.startswith("--no-binary "):
            return {canonical(n) for n in line.removeprefix("--no-binary ").split(",")}
    return set()


def say(message: str) -> None:
    """Print one line saying what passed."""
    sys.stdout.write(message + "\n")


def is_compiled(module: object) -> bool:
    """Report whether module was loaded from a shared object."""
    return str(getattr(module, "__file__", "") or "").endswith(".so")


def check_compiled(formats: pathlib.Path, fail: Callable[[str], None]) -> str:
    """Check each package built from source built its compiled modules, and that they load."""
    built = from_source(formats)
    if not built:
        fail(f"{formats} has no --no-binary line naming the packages built from source")
    for name in sorted(built - PURE - COMPILED.keys()):
        fail(f"{name} is built from source, and this check names no compiled module of it: add it to COMPILED or PURE")
    for name in sorted((COMPILED.keys() | PURE) - built):
        fail(f"{name} is in this check, and the image no longer builds it from source: remove it")
    check_pure(built & PURE, fail)
    for name in sorted(built & COMPILED.keys()):
        check_modules(name, fail)
    for name in sorted(WHEELS):
        if name in built:
            fail(f"{name} is built from source, and this check takes it from PyPI's compiled wheel: change WHEELS")
            continue
        tags = importlib.metadata.distribution(name).read_text("WHEEL") or ""
        if not re.search(r"^Tag: \S+-manylinux_\S+$", tags, re.MULTILINE):
            fail(f"{name} was not installed from a manylinux wheel, but from one tagged {tags.split()}")
        check_modules(name, fail, WHEELS)
    return (
        f"{len(built & COMPILED.keys())} packages built from source load their compiled modules, "
        f"and {', '.join(sorted(WHEELS))} from PyPI's wheel"
    )


def check_pure(names: set[str], fail: Callable[[str], None]) -> None:
    """Check each of names, packages built from source with no compiled code, installed no shared object."""
    for name in sorted(names):
        files = importlib.metadata.distribution(name).files or []
        if shared := [str(f) for f in files if str(f).endswith(".so")]:
            fail(f"{name} should be pure Python, and installed {', '.join(shared)}")


def check_modules(name: str, fail: Callable[[str], None], modules: dict[str, list[str]] = COMPILED) -> None:
    """Check name, a package with compiled code, installed shared objects, and its compiled modules load from them."""
    files = importlib.metadata.distribution(name).files or []
    shared = sorted(str(f) for f in files if str(f).endswith(".so"))
    if not shared:
        fail(f"{name} installed no compiled module: its build left out its C or Rust code")
        return
    for entry in modules[name] or [f.partition(".")[0].replace("/", ".") for f in shared]:
        module, _, function = entry.partition(":")
        try:
            loaded = importlib.import_module(module)
        except ImportError as e:
            fail(f"{name}: {module} does not import ({e}); it installed {', '.join(shared)}")
            continue
        if function:
            if not isinstance(getattr(loaded, function, None), types.BuiltinFunctionType):
                fail(f"{name}: {module}.{function} is not compiled code")
            continue
        if not is_compiled(loaded):
            fail(f"{name}: {module} loaded from {getattr(loaded, '__file__', None)}, not a compiled module")


def bundled_libraries(info: str) -> list[str]:
    """Return each line of OpenCV's build information that names code OpenCV bundles.

    OpenCV says so in four ways: a third-party library it compiled from its
    own tree, as "JPEG: build-libjpeg-turbo (ver ...)" or "HarfBuzz: build
    (14.2.1)"; a header library it carries, as "Flatbuffers:
    builtin/3rdparty (...)"; a hardware layer from its 3rdparty tree, as
    "Custom HAL: YES (carotene ...)"; and the "3rdparty dependencies:" line,
    which lists every one of those it links.
    """
    found = []
    for key, value in re.findall(r"^[ \t]*([^:\n]+?):[ \t]*([^\n]*?)[ \t]*$", info, re.MULTILINE):
        if (
            (key == "3rdparty dependencies" and value)
            or (key == "Custom HAL" and value.startswith("YES"))
            or re.match(r"build[- ]", value)
            or "builtin/3rdparty" in value
        ):
            found.append(f"{key}: {value}")
    return found


def check_opencv(fail: Callable[[str], None]) -> str:
    """Check OpenCV holds its modules and binding alone, no FFmpeg or bundled library, and compares screenshots."""
    cv2 = importlib.import_module("cv2")
    np = importlib.import_module("numpy")
    info = cv2.getBuildInformation()
    built = re.search(r"^\s*To be built:\s*(.*)$", info, re.MULTILINE)
    modules = frozenset(built.group(1).split()) if built else frozenset()
    if modules != OPENCV_MODULES:
        fail(f"OpenCV was built with the modules {sorted(modules)}, not {sorted(OPENCV_MODULES)}")
    if re.search(r"^\s*FFMPEG:\s*YES", info, re.MULTILINE) or "avcodec" in info:
        fail("OpenCV was built with FFmpeg")
    if bundled := bundled_libraries(info):
        fail(f"OpenCV was built with code it bundles: {'; '.join(bundled)}")
    # A screenshot and the same with a block changed, as the screenshot
    # comparison reads them: PNG bytes decoded, then compared
    before = np.full((*SCREEN, 3), 255, dtype=np.uint8)
    after = before.copy()
    cv2.rectangle(after, BLOCK[0], BLOCK[1], (0, 0, 255), -1)
    ok_before, png_before = cv2.imencode(".png", before)
    ok_after, png_after = cv2.imencode(".png", after)
    old = cv2.imdecode(png_before, cv2.IMREAD_COLOR) if ok_before else None
    new = cv2.imdecode(png_after, cv2.IMREAD_COLOR) if ok_after else None
    if old is None or new is None:
        fail("OpenCV cannot encode and decode a PNG")
        return "OpenCV cannot encode and decode a PNG"
    grey = [cv2.GaussianBlur(cv2.cvtColor(d, cv2.COLOR_BGR2GRAY), (5, 5), 0) for d in (old, new)]
    _, changed = cv2.threshold(cv2.absdiff(grey[0], grey[1]), 30, 255, cv2.THRESH_BINARY)
    ys, xs = np.nonzero(changed)
    found = ((int(xs.min()), int(ys.min())), (int(xs.max()), int(ys.max()))) if xs.size else None
    if found is None or any(
        abs(f - b) > SLACK for corner in zip(found, BLOCK, strict=True) for f, b in zip(*corner, strict=True)
    ):
        fail(f"OpenCV's comparison of two screenshots found the change at {found}, not {BLOCK}")
    (x0, y0), (x1, y1) = CUT
    template = cv2.resize(new[y0:y1, x0:x1], (x1 - x0, y1 - y0))
    _, score, _, at = cv2.minMaxLoc(cv2.matchTemplate(new, template, cv2.TM_CCOEFF_NORMED))
    if score < MATCHED or at != CUT[0]:
        fail(f"OpenCV's template match found {at} at {score:.3f}, not {CUT[0]}")
    if not cv2.Canny(grey[1], 50, 150).any():
        fail("OpenCV's Canny found no edge around the changed block")
    ok, jpeg = cv2.imencode(".jpg", new, [cv2.IMWRITE_JPEG_QUALITY, 80])
    if not ok or cv2.imdecode(jpeg, cv2.IMREAD_COLOR) is None:
        fail("OpenCV cannot encode and decode a JPEG")
    return f"OpenCV {cv2.__version__}: {' '.join(sorted(modules))}; compares screenshots"


def check_playwright(version: str, driver: str, node: str, fail: Callable[[str], None]) -> str:
    """Check Playwright is the release the Containerfile builds, and runs its driver on DHI's Node."""
    repo = importlib.import_module("playwright._repo_version")
    if repo.version != version:
        fail(f"Playwright reports version {repo.version}, and the Containerfile builds {version}")
    driver_module = importlib.import_module("playwright._impl._driver")
    executable, cli = driver_module.compute_driver_executable()
    if os.path.realpath(executable) != "/usr/bin/node":
        fail(f"Playwright's driver runs {executable}, which is {os.path.realpath(executable)}, not DHI's /usr/bin/node")
    ran = subprocess.run([executable, "--version"], capture_output=True, text=True, check=False)  # noqa: S603 - the venv's own driver
    if ran.returncode != 0 or ran.stdout.strip() != "v" + node:
        fail(f"Playwright's driver Node says {ran.stdout.strip()!r} {ran.stderr.strip()!r}, not v{node}")
    packaged = [
        p
        for p in pathlib.Path("/var/lib/dpkg/status.d").glob("nodejs*")
        if not p.name.endswith(".md5sums")
        and re.search(r"^Version: " + re.escape(node) + r"\b", p.read_text(encoding="utf-8"), re.MULTILINE)
    ]
    if not packaged:
        fail(f"no DHI package in /var/lib/dpkg/status.d is Node {node}")
    ran = subprocess.run([executable, cli, "--version"], capture_output=True, text=True, check=False)  # noqa: S603 - the venv's own driver
    if ran.returncode != 0 or ran.stdout.strip() != "Version " + driver:
        fail(f"Playwright's driver says {ran.stdout.strip()!r} {ran.stderr.strip()!r}, not Version {driver}")
    return f"Playwright {repo.version}, its driver {driver} on DHI's Node {node}"


def model_count(costs: types.ModuleType, path: pathlib.Path, fail: Callable[[str], None]) -> int:
    """Return the models in the cost map at path, as litellm's loader counts them, failing if it refuses it."""
    read = costs.model_cost_inputs.finalize(path.read_bytes())
    if not hasattr(read, "model_count"):
        fail(f"litellm refuses {path} as a cost map: {read.reason}")
        return 0
    return read.model_count


def check_cost_map(path: pathlib.Path, release: pathlib.Path, fail: Callable[[str], None]) -> str:
    """Check litellm serves the cost map at path, compiled in, takes it, and it is no smaller than litellm allows.

    By now the map litellm compiled in is the fetched one, so litellm's own
    shrink guard would compare it with itself: the map is compared here
    with release, the one litellm's source release carried, both counted
    by litellm's loader, as litellm compares a fetched map with its own.
    """
    try:
        return cost_map_summary(path, release, fail)
    except (ImportError, AttributeError, KeyError, TypeError) as e:
        fail(
            f"litellm's internals check_cost_map reads have moved ({type(e).__name__}: {e}); "
            "update check_cost_map in build/check-imports.py to the litellm release uv.lock names"
        )
        return "litellm's cost map was not checked"


def cost_map_summary(path: pathlib.Path, release: pathlib.Path, fail: Callable[[str], None]) -> str:
    """Run check_cost_map's checks, which read litellm's private modules, and return what they found."""
    costs = importlib.import_module("litellm.litellm_core_utils.get_model_cost_map")
    # litellm's own instance of its Rust loader, which needs no name of the
    # Rust module's. Its floor and shrink ratio, which litellm applies to a
    # fetch, are the Rust core's defaults, as no variable here sets them
    loader = costs.model_cost_inputs
    floor, ratio = loader.min_model_count, loader.max_shrink_ratio
    body = path.read_bytes()
    source = costs.get_model_cost_map_source_info()
    if source["source"] != "local" or not source["is_env_forced"]:
        fail(f"litellm loaded its cost map from {source['source']} {source['url']}, not its own copy")
    if source["source_revision"] != costs.git_blob_id(body):
        fail(f"the cost map compiled into litellm is not {path}: it is git blob {source['source_revision']}")
    if costs.GetModelCostMap.read_local_model_cost_map_bytes() != body:
        fail(f"litellm/model_prices_and_context_window_backup.json is not {path}")
    installed = loader.install(body, None)
    if not hasattr(installed, "model_count"):
        fail(f"litellm refuses {path} as a cost map, at its floor of {floor} models: {installed.reason}")
        return f"litellm refuses {path}"
    fetched, released = model_count(costs, path, fail), model_count(costs, release, fail)
    if fetched < ratio * released:
        fail(
            f"{path} holds {fetched} models, fewer than {ratio} times "
            f"the {released} of the map litellm's release carries, which litellm refuses from a fetch"
        )
    return f"litellm serves the cost map fetched at the build, compiled in: {fetched} models, the release's {released}"


def dropped(pyproject: pathlib.Path) -> set[str]:
    """Return the names pyproject's override-dependencies drops, as python/pip_check.py reads them."""
    with pyproject.open("rb") as f:
        overrides = tomllib.load(f).get("tool", {}).get("uv", {}).get("override-dependencies", [])
    return {canonical(re.split(r"[\s;<>=!~\[]", o, maxsplit=1)[0]) for o in overrides}


def check_requirements(site: pathlib.Path, drops: set[str], fail: Callable[[str], None]) -> str:
    """Check each installed package's requirements are met, as pip check reads them, with no extra.

    A requirement the project drops, by [tool.uv] override-dependencies, may be missing.
    """
    requirements = importlib.import_module("packaging.requirements")
    have = {canonical(d.metadata["Name"]): d.version for d in importlib.metadata.distributions(path=[str(site)])}
    for name in sorted(have.keys() & INSTALLERS):
        fail(f"the venv holds {name}")
    for dist in importlib.metadata.distributions(path=[str(site)]):
        for entry in dist.requires or []:
            req = requirements.Requirement(entry)
            if req.marker is not None and not req.marker.evaluate({"extra": ""}):
                continue
            installed = have.get(canonical(req.name))
            if installed is None and canonical(req.name) in drops:
                continue
            if installed is None:
                fail(f"{dist.metadata['Name']} {dist.version} requires {req}, which is not installed")
            elif not req.specifier.contains(installed, prereleases=True):
                fail(f"{dist.metadata['Name']} {dist.version} requires {req}, and {req.name} {installed} is installed")
    return f"{len(have)} packages, each with what it requires"


def check_bytecode(roots: list[pathlib.Path], fail: Callable[[str], None]) -> str:
    """Check every source file under roots has its bytecode, at optimisation level 0."""
    tag = sys.implementation.cache_tag
    sources = 0
    for root in roots:
        for source in root.rglob("*.py"):
            sources += 1
            if not (source.parent / "__pycache__" / f"{source.stem}.{tag}.pyc").is_file():
                fail(f"{source} has no {tag} bytecode")
    if not sources:
        fail(f"no source file under {' '.join(map(str, roots))}")
    return f"{sources} source files, each with its bytecode"


def main() -> int:
    """Run every check, and return 1 if any failed."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--formats",
        type=pathlib.Path,
        required=True,
        help="the pip options file the fetch stage writes, whose --no-binary line is PYTHON_FROM_SOURCE",
    )
    parser.add_argument(
        "--cost-map",
        type=pathlib.Path,
        required=True,
        help="litellm's model cost map the fetch stage downloaded, which the build compiled into litellm",
    )
    parser.add_argument(
        "--release-cost-map",
        type=pathlib.Path,
        required=True,
        help="the cost map litellm's source release carried, which the fetched one must not shrink from",
    )
    parser.add_argument(
        "--pyproject",
        type=pathlib.Path,
        required=True,
        help="the project's pyproject.toml, whose override-dependencies name the requirements the venv does without",
    )
    parser.add_argument("--playwright", required=True, help="the playwright-python release the Containerfile builds")
    parser.add_argument("--driver", required=True, help="the playwright-core release its driver is")
    parser.add_argument("--node", required=True, help="the release of DHI's Node the driver runs on")
    parser.add_argument("bytecode", type=pathlib.Path, nargs="+", help="trees whose every source file needs bytecode")
    args = parser.parse_args()

    failures: list[str] = []

    def fail(message: str) -> None:
        failures.append(message)
        sys.stderr.write(f"ERROR: {message}\n")

    for module in IMPORTS:
        try:
            importlib.import_module(module)
        except ImportError as e:
            fail(f"{module} does not import: {e}")
    checks: list[tuple[str, Callable[[], str]]] = [
        ("check_compiled", lambda: check_compiled(args.formats, fail)),
        ("check_opencv", lambda: check_opencv(fail)),
        ("check_cost_map", lambda: check_cost_map(args.cost_map, args.release_cost_map, fail)),
        ("check_playwright", lambda: check_playwright(args.playwright, args.driver, args.node, fail)),
        (
            "check_requirements",
            lambda: check_requirements(pathlib.Path(sysconfig.get_path("purelib")), dropped(args.pyproject), fail),
        ),
        ("check_bytecode", lambda: check_bytecode(args.bytecode, fail)),
    ]
    # Each check's summary only when it found nothing wrong. A check that
    # raises fails, and the rest still run, so one round shows every failure.
    for name, check in checks:
        before = len(failures)
        try:
            summary = check()
        except Exception as e:  # noqa: BLE001 # whatever it is, it is this check's failure, and the others must run
            fail(f"{name} raised {type(e).__name__}: {e}")
            continue
        if len(failures) == before:
            say(summary)
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
