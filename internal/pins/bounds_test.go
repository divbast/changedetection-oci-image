// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestParseRequiresDist(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in, name, spec, marker string
		wantErr                string
	}{
		// The old form, with the specifier in parentheses
		{in: "importlib-metadata (<=9.0.0,>=3.3.0)", name: "importlib-metadata", spec: "<=9.0.0,>=3.3.0"},
		{in: "pycountry<23.0.0,>=20.7.3", name: "pycountry", spec: "<23.0.0,>=20.7.3"},
		{in: `foo[bar,baz]>=1; python_version < "3.16"`, name: "foo", spec: ">=1", marker: `python_version < "3.16"`},
		{in: "py7zr (<=0.21.0) ; extra == '7z'", name: "py7zr", spec: "<=0.21.0", marker: "extra == '7z'"},
		{in: "attrs >=19.2.0", name: "attrs", spec: ">=19.2.0"},
		{in: "google-api-core!=2.0.*,<3.0.0", name: "google-api-core", spec: "!=2.0.*,<3.0.0"},
		{in: "zope.event", name: "zope.event"},
		{in: "foo @ https://example.com/foo.whl", wantErr: "URL"},
		{in: "(bad)", wantErr: "(bad)"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			t.Parallel()
			name, spec, marker, err := ParseRequiresDist(tt.in)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("ParseRequiresDist(%q) = %q, %q, %q, %v; want an error naming %q", tt.in, name, spec, marker, err, tt.wantErr)
				}
				return
			}
			if err != nil || name != tt.name || spec != tt.spec || marker != tt.marker {
				t.Errorf("ParseRequiresDist(%q) = %q, %q, %q, %v; want %q, %q, %q", tt.in, name, spec, marker, err, tt.name, tt.spec, tt.marker)
			}
		})
	}
}

func TestWriteBounds(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	if err := WriteBounds(&b, []TagBound{{DepName: "microsoft/playwright-python", Package: "playwright", Spec: "~=1.56.0", Allowed: `/^v?1\.56\.[0-9]+$/`}}, nil); err != nil {
		t.Fatal(err)
	}
	want := `{
  "$schema": "https://docs.renovatebot.com/renovate-schema.json",
  "description": "` + boundsDescription + `",
  "packageRules": [
    {
      "description": "microsoft/playwright-python: upstream's Dockerfile installs playwright~=1.56.0, so its tags are held to that range.",
      "matchDatasources": [
        "github-tags"
      ],
      "matchDepNames": [
        "microsoft/playwright-python"
      ],
      "allowedVersions": "/^v?1\\.56\\.[0-9]+$/"
    }
  ]
}
`
	if got := b.String(); got != want {
		t.Errorf("WriteBounds() =\n%s\nwant\n%s", got, want)
	}
}

func TestTagPattern(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ spec, want string }{
		{"~=1.56.0", `/^v?1\.56\.[0-9]+$/`},
		{"~=1.56", `/^v?1\.[0-9]+(\.[0-9]+)?$/`},
		{"==1.56.*", `/^v?1\.56\.[0-9]+$/`},
		{"==1.56.2", `/^v?1\.56\.2$/`},
	} {
		got, err := TagPattern(tt.spec)
		if err != nil || got != tt.want {
			t.Errorf("TagPattern(%q) = %q, %v; want %q", tt.spec, got, err, tt.want)
		}
	}
	for _, spec := range []string{">=1.56", "~=1", "<2", "~=1.56.0,!=1.56.1", "==1.*.0", "~=1.x.0"} {
		if got, err := TagPattern(spec); err == nil {
			t.Errorf("TagPattern(%q) = %q; want an error, as no tag pattern holds Renovate to it", spec, got)
		}
	}
}

// TestWriteBoundsTwice leaves the build backends a group alone pins at
// another version to lock file maintenance, by their names, in order.
func TestWriteBoundsTwice(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	if err := WriteBounds(&b, nil, []string{"setuptools", "cython"}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		PackageRules []map[string]any `json:"packageRules"`
	}
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.PackageRules) != 1 {
		t.Fatalf("WriteBounds() =\n%s\nwant one rule", b.String())
	}
	r := got.PackageRules[0]
	if fmt.Sprint(r["matchManagers"]) != "[pep621]" || fmt.Sprint(r["matchDepTypes"]) != "[dependency-groups]" ||
		fmt.Sprint(r["matchDepNames"]) != "[cython setuptools]" || r["enabled"] != false || r["allowedVersions"] != nil {
		t.Errorf("WriteBounds() rule = %v", r)
	}
}
