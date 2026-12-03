// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// TestMountedIn reads mount tables as /proc/self/mountinfo writes them:
// a volume at /datastore, one at a path the kernel escapes, and none.
func TestMountedIn(t *testing.T) {
	t.Parallel()
	const root = "36 35 0:31 / / ro,relatime master:1 - overlay overlay rw\n"
	for _, tt := range []struct {
		name, table, dir string
		want             bool
	}{
		{"a volume at /datastore", root + "40 36 254:1 /volumes/x/_data /datastore rw,relatime - ext4 /dev/vda1 rw\n", "/datastore", true},
		{"nothing at /datastore", root + "40 36 0:40 / /tmp rw - tmpfs tmpfs rw\n", "/datastore", false},
		{"a path with a space", root + "40 36 254:1 / /my\\040datastore rw - ext4 /dev/vda1 rw\n", "/my datastore", true},
		{"not a prefix", root + "40 36 254:1 / /datastore2 rw - ext4 /dev/vda1 rw\n", "/datastore", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "mountinfo")
			if err := os.WriteFile(path, []byte(tt.table), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := mountedIn(path, tt.dir)
			if err != nil || got != tt.want {
				t.Errorf("mountedIn(%q) = %t, %v; want %t", tt.dir, got, err, tt.want)
			}
		})
	}
	if _, err := mountedIn(filepath.Join(t.TempDir(), "none"), "/datastore"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("mountedIn() with no table: %v, want fs.ErrNotExist", err)
	}
	bad := filepath.Join(t.TempDir(), "mountinfo")
	if err := os.WriteFile(bad, []byte("40 36 254:1 / /x\\04\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mountedIn(bad, "/datastore"); err == nil {
		t.Error("mountedIn() of a cut escape: no error")
	}
}
