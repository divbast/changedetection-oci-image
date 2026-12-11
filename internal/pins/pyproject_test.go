// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// TestPyproject checks pyproject.toml reads back as uv reads it: the
// dependencies in order, markers and quotes kept, the build group and each
// group alone, which conflicts with build, requires-python the image's
// minor, and every resolve held back 3 days, for the image's platform
// alone.
func TestPyproject(t *testing.T) {
	t.Parallel()
	deps := []string{"six==1.17.0", `requests>=2 ; python_version >= "3.8"`, `odd\name`}
	data, err := Pyproject(&Project{
		Python: "3.15", Dependencies: deps, Build: []string{"setuptools"}, Drop: []string{"nose"},
		Alone: []Group{{Name: "build-jq", Reason: "jq's build asks for one Cython exactly", Requires: []string{"cython==3.2.3"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Project struct {
			Name           string   `toml:"name"`
			RequiresPython string   `toml:"requires-python"`
			Dependencies   []string `toml:"dependencies"`
		} `toml:"project"`
		Groups map[string][]string `toml:"dependency-groups"`
		Tool   struct {
			UV struct {
				Package      bool                  `toml:"package"`
				ExcludeNewer string                `toml:"exclude-newer"`
				Environments []string              `toml:"environments"`
				Overrides    []string              `toml:"override-dependencies"`
				Conflicts    [][]map[string]string `toml:"conflicts"`
			} `toml:"uv"`
		} `toml:"tool"`
	}
	if _, err = toml.Decode(string(data), &got); err != nil {
		t.Fatalf("pyproject.toml is no TOML: %v\n%s", err, data)
	}
	if strings.Join(got.Project.Dependencies, "|") != strings.Join(deps, "|") {
		t.Errorf("dependencies = %q, want %q", got.Project.Dependencies, deps)
	}
	uv := got.Tool.UV
	if got.Project.RequiresPython != "==3.15.*" || got.Groups["build"][0] != "setuptools" || got.Groups["build-jq"][0] != "cython==3.2.3" || uv.Package ||
		uv.ExcludeNewer != "3 days" || len(uv.Environments) != 1 || uv.Environments[0] != Environments ||
		len(uv.Overrides) != 1 || uv.Overrides[0] != "nose ; sys_platform == 'never'" ||
		len(uv.Conflicts) != 1 || uv.Conflicts[0][0]["group"] != "build" || uv.Conflicts[0][1]["group"] != "build-jq" {
		t.Errorf("pyproject.toml =\n%s", data)
	}
	if _, err = Pyproject(&Project{Python: "3.15", Dependencies: []string{"six\n"}}); err == nil {
		t.Error("Pyproject() took a requirement with a newline")
	}
	if _, err = Pyproject(&Project{Python: "3.15", Alone: []Group{{Name: "build-x", Reason: "a\nb"}}}); err == nil {
		t.Error("Pyproject() took a group reason with a newline")
	}
	plain, err := Pyproject(&Project{Python: "3.15"})
	if err != nil || strings.Contains(string(plain), "conflicts") || strings.Contains(string(plain), "override-dependencies") {
		t.Errorf("Pyproject() with no group alone and no drop = %v\n%s; want neither conflicts nor overrides", err, plain)
	}
}
