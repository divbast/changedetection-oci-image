// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// maxProject bounds the pyproject.toml SdistProject reads.
const maxProject = 1 << 20

// SdistProject fetches f, a source release the lock takes, checks it
// against its sha256, and returns the pyproject.toml at its top, and
// where it is from. Only the archive is read: nothing in it runs.
func SdistProject(ctx context.Context, c *PyPI, f File) (text []byte, where string, err error) {
	where = f.URL + "#pyproject.toml"
	if !strings.HasSuffix(f.Name, ".tar.gz") {
		return nil, "", fmt.Errorf("%s is no .tar.gz source release, whose pyproject.toml this tool reads", f.Name)
	}
	body, err := get(ctx, c.Client, f.URL, c.Delays)
	if err != nil {
		return nil, "", err
	}
	if h := sha256.Sum256(body); hex.EncodeToString(h[:]) != f.SHA256 {
		return nil, "", fmt.Errorf("%s does not match the sha256 PyPI gives for it, %s", f.URL, f.SHA256)
	}
	gz, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", f.Name, err)
	}
	tr := tar.NewReader(gz)
	for {
		h, nextErr := tr.Next()
		if errors.Is(nextErr, io.EOF) {
			return nil, "", fmt.Errorf("%s holds no pyproject.toml at its top", f.Name)
		}
		if nextErr != nil {
			return nil, "", fmt.Errorf("%s: %w", f.Name, nextErr)
		}
		// <top>/pyproject.toml, and no deeper one
		if h.Typeflag != tar.TypeReg || path.Base(h.Name) != "pyproject.toml" || strings.Count(path.Clean(h.Name), "/") != 1 {
			continue
		}
		if text, err = io.ReadAll(io.LimitReader(tr, maxProject+1)); err != nil {
			return nil, "", fmt.Errorf("%s: %w", f.Name, err)
		}
		if len(text) > maxProject {
			return nil, "", fmt.Errorf("%s's pyproject.toml is more than %d bytes", f.Name, maxProject)
		}
		return text, where, nil
	}
}
