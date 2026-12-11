// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"slices"
	"strings"
	"testing"
)

func TestParseSources(t *testing.T) {
	t.Parallel()
	const text = `requirements = ["https://example.com/${APP_COMMIT}/requirements.txt"]
extra = [{ requirement = "psycopg2>=2.9.5", reason = "PostgreSQL support the image enables" }]
leave_out = [{ name = "PyDrive2", reason = "Google Drive support is not in the image" }]
drop = [{ name = "nose", reason = "goodreads requires it and never imports it" }]
build = ["setuptools", "wheel"]
alone = [{ name = "jq", reason = "asks for one Cython exactly" }]
wheels = [{ name = "tiktoken", reason = "its source release has no Cargo.lock" }]
`
	s, err := ParseSources([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Requirements) != 1 || len(s.Extra) != 1 || s.Extra[0].Requirement != "psycopg2>=2.9.5" ||
		len(s.LeaveOut) != 1 || s.LeaveOut[0].Name != "PyDrive2" || len(s.Drop) != 1 || s.Drop[0].Name != "nose" ||
		!slices.Equal(s.Build, []string{"setuptools", "wheel"}) || len(s.Alone) != 1 || s.Alone[0].Name != "jq" ||
		len(s.Wheels) != 1 || s.Wheels[0].Name != "tiktoken" {
		t.Errorf("ParseSources() = %+v", s)
	}
	const empty = "requirements = []\nextra = []\nleave_out = []\ndrop = []\nbuild = []\nalone = []\nwheels = []\n"
	if _, err := ParseSources([]byte(empty)); err != nil {
		t.Errorf("ParseSources() of every list empty = %v", err)
	}
	without := func(key string) string {
		return strings.Replace(empty, key+" = []\n", "", 1)
	}
	// Each mistake that would drop a requirement, or build one another
	// way, without a word is refused
	for name, tt := range map[string]struct{ text, want string }{
		"unknown-key":   {empty + "extras = []\n", "unknown key(s) extras"},
		"unknown-field": {strings.Replace(empty, "extra = []", `extra = [{ requirement = "x", reason = "y", why = "z" }]`, 1), "extra.why"},
		"no-build":      {without("build"), "no build"},
		"no-leave-out":  {without("leave_out"), "no leave_out"},
		"no-drop":       {without("drop"), "no drop"},
		"no-alone":      {without("alone"), "no alone"},
		"no-wheels":     {without("wheels"), "no wheels"},
		"drop-why":      {strings.Replace(empty, "drop = []", `drop = [{ name = "x" }]`, 1), "drop 1 needs"},
		"no-reason":     {strings.Replace(empty, "extra = []", `extra = [{ requirement = "x" }]`, 1), "reason"},
		"leave-out-why": {strings.Replace(empty, "leave_out = []", `leave_out = [{ name = "x" }]`, 1), "leave_out 1 needs"},
		"leave-out-bad": {strings.Replace(empty, "leave_out = []", `leave_out = [{ name = "x>=1", reason = "y" }]`, 1), "leave_out 1 needs"},
		"alone-why":     {strings.Replace(empty, "alone = []", `alone = [{ name = "jq" }]`, 1), "alone 1 needs"},
		"wheels-why":    {strings.Replace(empty, "wheels = []", `wheels = [{ name = "tiktoken", reason = " " }]`, 1), "wheels 1 needs"},
		"not-toml":      {"requirements = [\n", "sources.toml"},
	} {
		if _, err := ParseSources([]byte(tt.text)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: ParseSources() = %v; want an error naming %q", name, err, tt.want)
		}
	}
}
