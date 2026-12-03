// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"fmt"
	"regexp"
)

// buildHook is a package's build hook the Containerfile turns on, which
// asks the build venv for more than the package's [build-system] does:
// file, by its path below the source release's top, holds what it asks,
// and read returns it as Requires-Dist entries.
type buildHook struct {
	file string
	read func(text []byte) ([]string, error)
}

// buildHooks are the build hooks the Containerfile's build turns on, by
// the package's normalised name: CHARSET_NORMALIZER_USE_CYTHON=1 has
// charset-normalizer's _build_hook ask for the Cython its CYTHON_SPEC
// names, and HATCH_BUILD_HOOK_ENABLE_CUSTOM and
// HATCH_BUILD_HOOK_ENABLE_MYPYC have chardet's two hatch wheel hooks ask
// for their dependencies. pip's --check-build-dependencies holds the
// build venv to each.
var buildHooks = map[string]buildHook{
	"charset-normalizer": {"_build_hook/backend.py", cythonSpec},
	"chardet":            {"pyproject.toml", hatchHooks("custom", "mypyc")},
}

// HookFiles returns the files below a source release's top that the build
// hook of the package name reads, none for a package with no hook.
func HookFiles(name string) []string {
	if h, ok := buildHooks[Normalize(name)]; ok && h.file != "pyproject.toml" {
		return []string{h.file}
	}
	return nil
}

// HookRequires returns what the build hook of the package name, which s
// is the source release of, asks of the build venv, as Requires-Dist
// entries; nothing for a package with no hook. A hook file the release
// does not hold, or one that no longer says what it asks in the form
// this tool reads, is an error: the hook still asks, and a bound that
// read nothing would hold nothing.
func HookRequires(name string, s Sdist) ([]string, error) {
	h, ok := buildHooks[Normalize(name)]
	if !ok {
		return nil, nil
	}
	text, found := s.Files[h.file], s.Files[h.file] != nil
	if h.file == "pyproject.toml" {
		text, found = s.Project, s.Project != nil
	}
	if !found {
		return nil, fmt.Errorf("%s's source release holds no %s, whose build hook the Containerfile turns on: "+
			"read what its build asks for now, and change this tool's buildHooks to read it", name, h.file)
	}
	reqs, err := h.read(text)
	if err != nil {
		return nil, fmt.Errorf("%s's %s, whose build hook the Containerfile turns on: %w: "+
			"read what its build asks for now, and change this tool's buildHooks to read it", name, h.file, err)
	}
	return reqs, nil
}

// cythonSpecs is the CYTHON_SPEC charset-normalizer's hook adds: a string
// alone, or one string for its abi3 wheels, under
// CHARSET_NORMALIZER_CYTHON_ABI3=1, and another, the last, for the rest.
var cythonSpecs = regexp.MustCompile(`(?m)^CYTHON_SPEC\s*=\s*(?:"([^"\n]*)"[ \t]*$|\(\s*"[^"\n]*"\s+if\s+os\.getenv\("CHARSET_NORMALIZER_CYTHON_ABI3"\)\s*==\s*"1"\s+else\s+"([^"\n]*)"\s*\))`)

// anyCythonSpec is any assignment to CYTHON_SPEC.
var anyCythonSpec = regexp.MustCompile(`(?m)^CYTHON_SPEC\s*=`)

// cythonSpec reads the Cython charset-normalizer's hook asks for when it
// builds the wheels this image takes, which are not abi3 ones.
func cythonSpec(text []byte) ([]string, error) {
	all, m := anyCythonSpec.FindAllIndex(text, -1), cythonSpecs.FindAllSubmatch(text, -1)
	if len(all) != 1 || len(m) != 1 {
		return nil, fmt.Errorf("it sets CYTHON_SPEC %d times, %d of them to a string, or to one string or another by CHARSET_NORMALIZER_CYTHON_ABI3, "+
			"where this tool reads it set once, so", len(all), len(m))
	}
	return []string{string(m[0][1]) + string(m[0][2])}, nil
}

// hatchHooks reads the dependencies array of each of hooks, a hatch
// wheel build hook's [tool.hatch.build.targets.wheel.hooks.<hook>]
// table: the first key of that name after the table's header, before any
// other table.
func hatchHooks(hooks ...string) func([]byte) ([]string, error) {
	return func(project []byte) ([]string, error) {
		var out []string
		for _, hook := range hooks {
			opener := regexp.MustCompile(`\[tool\.hatch\.build\.targets\.wheel\.hooks\.` + regexp.QuoteMeta(hook) +
				`\][ \t]*\r?\n(?:\r?\n|[^\[\r\n][^\n]*\n)*?dependencies\s*=\s*\[`)
			body, ok := array(project, opener)
			if !ok {
				return nil, fmt.Errorf("it holds no dependencies = [...] in [tool.hatch.build.targets.wheel.hooks.%s]", hook)
			}
			for _, q := range quoted.FindAllSubmatch(body, -1) {
				out = append(out, string(q[1])+string(q[2]))
			}
		}
		return out, nil
	}
}
