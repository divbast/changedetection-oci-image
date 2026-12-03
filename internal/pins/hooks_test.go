// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"slices"
	"strings"
	"testing"
)

// charsetHook is charset-normalizer's _build_hook/backend.py, as 3.5.3
// writes its Cython requirement.
const charsetHook = `import os

USE_CYTHON = os.getenv("CHARSET_NORMALIZER_USE_CYTHON", "0") == "1"
# Cython 3.3 requires a Python 3.9+ Limited API; our abi3 wheels target 3.7.
CYTHON_SPEC = (
    "Cython>=3.2,<3.3"
    if os.getenv("CHARSET_NORMALIZER_CYTHON_ABI3") == "1"
    else "Cython>=3.2,<3.4"
)
`

// chardetProject is chardet's pyproject.toml, as 7.7.0 writes its two
// wheel hooks, comments and all.
const chardetProject = `[build-system]
requires = ["hatchling", "hatch-vcs"]

[tool.hatch.build.targets.wheel.hooks.custom]
# Off by default, like the mypyc hook below: [brackets] and "quotes"
# here are comments.
#   HATCH_BUILD_HOOK_ENABLE_MYPYC=true HATCH_BUILD_HOOK_ENABLE_CUSTOM=true
dependencies = ["Cython>=3.0", "setuptools"]

[tool.hatch.build.targets.wheel.hooks.mypyc]
enable-by-default = false
# mypy 1.15's generated C fails to compile on Python 3.14
dependencies = ["hatch-mypyc>=0.16.0", "mypy>=1.19"]
`

// TestHookRequires reads what the build hooks the Containerfile turns on
// ask of the build venv: charset-normalizer's Cython, from the string its
// hook adds, the one for the wheels this image builds, not abi3; and
// chardet's, from both of its hatch wheel hooks. A source release without
// the hook, or with one this tool cannot read, fails, naming the file,
// rather than asking for nothing.
func TestHookRequires(t *testing.T) {
	t.Parallel()
	beforeMypyc, _, _ := strings.Cut(chardetProject, "[tool.hatch.build.targets.wheel.hooks.mypyc]")
	for _, tt := range []struct {
		name string
		sd   Sdist
		want []string
	}{
		{"charset-normalizer", Sdist{Files: map[string][]byte{"_build_hook/backend.py": []byte(charsetHook)}}, []string{"Cython>=3.2,<3.4"}},
		{"charset_normalizer", Sdist{Files: map[string][]byte{"_build_hook/backend.py": []byte("CYTHON_SPEC = \"Cython>=3.2,<3.5\"\n")}}, []string{"Cython>=3.2,<3.5"}},
		{"chardet", Sdist{Project: []byte(chardetProject)}, []string{"Cython>=3.0", "setuptools", "hatch-mypyc>=0.16.0", "mypy>=1.19"}},
		{"lxml", Sdist{Project: []byte("[build-system]\nrequires = [\"Cython\"]\n")}, nil},
	} {
		got, err := HookRequires(tt.name, tt.sd)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("HookRequires(%s) = %q, %v; want %q", tt.name, got, err, tt.want)
		}
	}
	for name, tt := range map[string]struct {
		pkg  string
		sd   Sdist
		file string
	}{
		"no hook file":       {"charset-normalizer", Sdist{Files: map[string][]byte{}}, "_build_hook/backend.py"},
		"computed":           {"charset-normalizer", Sdist{Files: map[string][]byte{"_build_hook/backend.py": []byte("CYTHON_SPEC = spec()\n")}}, "_build_hook/backend.py"},
		"another condition":  {"charset-normalizer", Sdist{Files: map[string][]byte{"_build_hook/backend.py": []byte(strings.Replace(charsetHook, "CHARSET_NORMALIZER_CYTHON_ABI3", "OTHER", 1))}}, "_build_hook/backend.py"},
		"twice":              {"charset-normalizer", Sdist{Files: map[string][]byte{"_build_hook/backend.py": []byte(charsetHook + charsetHook)}}, "_build_hook/backend.py"},
		"mypyc hook gone":    {"chardet", Sdist{Project: []byte(beforeMypyc)}, "pyproject.toml"},
		"no pyproject":       {"chardet", Sdist{}, "pyproject.toml"},
		"dependencies moved": {"chardet", Sdist{Project: []byte(strings.Replace(chardetProject, "dependencies = [\"Cython", "deps = [\"Cython", 1))}, "pyproject.toml"},
	} {
		_, err := HookRequires(tt.pkg, tt.sd)
		if err == nil || !strings.Contains(err.Error(), tt.file) || !strings.Contains(err.Error(), tt.pkg) {
			t.Errorf("HookRequires(%s) with %s = %v; want an error naming %s and %s", tt.pkg, name, err, tt.pkg, tt.file)
		}
		if missing := strings.HasPrefix(name, "no "); err != nil && missing != strings.Contains(err.Error(), "holds no "+tt.file) {
			t.Errorf("HookRequires(%s) with %s = %v; want it to say whether the release holds no %s", tt.pkg, name, err, tt.file)
		}
	}
}

// TestBuildAskersHooks adds what a build hook asks for to what its
// package's [build-system] asks, so the bound and the move read both.
func TestBuildAskersHooks(t *testing.T) {
	t.Parallel()
	locked := []Locked{{Name: "charset-normalizer", Version: "3.5.3", FromSource: true}}
	sdists := map[string]Sdist{"charset-normalizer": {
		Project: []byte("[build-system]\nrequires = [\"setuptools>=77,<84.3\"]\n"),
		Files:   map[string][]byte{"_build_hook/backend.py": []byte(charsetHook)},
	}}
	got, err := BuildAskers(locked, sdists, nil, nil, "1.56.0")
	if want := []string{"setuptools>=77,<84.3", "Cython>=3.2,<3.4"}; err != nil || len(got) != 1 || !slices.Equal(got[0].Requires, want) {
		t.Errorf("BuildAskers() = %+v, %v; want charset-normalizer asking for %q", got, err, want)
	}
	sdists["charset-normalizer"] = Sdist{Project: sdists["charset-normalizer"].Project}
	if _, err = BuildAskers(locked, sdists, nil, nil, "1.56.0"); err == nil {
		t.Error("BuildAskers() of a charset-normalizer with no hook file = nil; want an error")
	}
}
