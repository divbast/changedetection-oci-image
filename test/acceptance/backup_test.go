// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// upload is one file a form sends.
type upload struct {
	field, name string
	data        []byte
}

// multipartForm posts fields and files to path in a as a browser posts a
// form with files, with the CSRF token of the form page csrfFrom, and
// returns the answer.
func (a *app) multipartForm(path, csrfFrom string, fields map[string]string, files ...upload) answer {
	a.r.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	err := w.WriteField("csrf_token", a.csrf(csrfFrom))
	for k, v := range fields {
		err = errors.Join(err, w.WriteField(k, v))
	}
	for _, f := range files {
		part, ferr := w.CreateFormFile(f.field, f.name)
		if ferr == nil {
			_, ferr = part.Write(f.data)
		}
		err = errors.Join(err, ferr)
	}
	if err = errors.Join(err, w.Close()); err != nil {
		a.r.Fatal(err)
	}
	return a.do(http.MethodPost, path, http.Header{"Content-Type": {w.FormDataContentType()}}, body.Bytes())
}

// listed is what the API's list of watches says of each, by UUID.
type listed map[string]struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	LastChecked int64  `json:"last_checked"`
}

// watches returns the API's list of watches in a.
func (a *app) watches() listed {
	a.r.Helper()
	l, err := a.watchesUnder(a.r.Context())
	if err != nil {
		a.r.Fatal(err)
	}
	return l
}

// watchesUnder is watches under ctx, returning an error when the API does
// not answer with them.
func (a *app) watchesUnder(ctx context.Context) (listed, error) {
	var l listed
	_, err := a.call(ctx, http.MethodGet, "/api/v1/watch", nil, http.StatusOK, &l)
	return l, err
}

// idle waits until the app in a has checked every watch it has once, the
// example watches a new datastore starts with among them, so that no
// check is running when a test stops it.
func (a *app) idle() {
	a.r.Helper()
	var waiting []string
	err := harness.Poll(a.r.Context(), checkWithin, healthEvery, func(ctx context.Context) error {
		l, lerr := a.watchesUnder(ctx)
		if lerr != nil {
			return lerr
		}
		waiting = waiting[:0]
		for _, w := range l {
			if w.LastChecked == 0 {
				waiting = append(waiting, w.URL)
			}
		}
		if len(waiting) > 0 {
			return harness.NotYet(errors.New("not every watch is checked"))
		}
		return nil
	})
	if err != nil {
		a.r.Fatalf("the app had not checked %s within %s", strings.Join(waiting, ", "), checkWithin)
	}
}

// backupWithin bounds the wait for a backup, or a restore, the app runs
// in the background.
const backupWithin = time.Minute

// TestBackupRestore watches a page, has the app make a backup through
// its backup page, downloads it, and restores it into a second app on a
// new datastore through its restore page, as a user moves an
// installation: the second app has the watch, by the same UUID, with its
// snapshot. The restore unpacks into /tmp.
func TestBackupRestore(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	network := isolated(r, e)
	f := startFakes(r, e, image, network)
	f.put(r, "kept.html", htmlPage("Divbast fixture, kept in the backup"))
	a := startApp(r, e, image, started{Network: network, Env: allowFakes})
	uuid := a.addWatch(siteURL("kept.html"), map[string]any{"title": "Divbast backup fixture"})
	a.snapshots(uuid, 1)
	checks := harness.NewChecks(r)

	got := a.form("/backups/request-backup", "/backups/create", nil)
	harness.Equal(checks, "the backup is asked for, and the page sends the browser back", http.StatusFound, got.Status)
	var backup []byte
	err := harness.Poll(r.Context(), backupWithin, healthEvery, func(ctx context.Context) error {
		ready, derr := a.send(ctx, http.MethodGet, "/backups/download/latest", nil, nil)
		if derr != nil {
			return derr
		}
		if ready.Status != http.StatusOK {
			return harness.NotYet(fmt.Errorf("GET /backups/download/latest answers %d", ready.Status))
		}
		backup = ready.Body
		return nil
	})
	if err != nil {
		r.Fatalf("the backup was never ready within %s: %v", backupWithin, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(backup), int64(len(backup)))
	if err != nil {
		r.Fatalf("the backup is no zip: %v", err)
	}
	names := make([]string, 0, len(zr.File))
	for _, zf := range zr.File {
		names = append(names, zf.Name)
	}
	checks.True("the backup holds the watch", strings.Contains(strings.Join(names, " "), uuid+"/watch.json"), strings.Join(names, ", "))

	b := startApp(r, e, image, started{Network: network, Env: allowFakes})
	got = b.multipartForm("/backups/restore/start", "/backups/restore", map[string]string{
		"include_groups": "y", "include_groups_replace_existing": "y",
		"include_watches": "y", "include_watches_replace_existing": "y",
	}, upload{"zip_file", "changedetection-backup.zip", backup})
	harness.Equal(checks, "the restore is started, and the page sends the browser back", http.StatusFound, got.Status)
	err = harness.Poll(r.Context(), backupWithin, healthEvery, func(ctx context.Context) error {
		l, lerr := b.watchesUnder(ctx)
		if lerr != nil {
			return lerr
		}
		if _, ok := l[uuid]; !ok {
			return harness.NotYet(errors.New("not yet restored"))
		}
		return nil
	})
	if err != nil {
		r.Fatalf("the second app never had watch %s within %s: %v", uuid, backupWithin, err)
	}
	w := b.watch(uuid)
	harness.Equal(checks, "the restored watch has the page's URL", siteURL("kept.html"), w.URL)
	harness.Equal(checks, "it has its title", "Divbast backup fixture", w.Title)
	checks.True("it has its snapshot", w.HistoryN >= 1, strconv.Itoa(w.HistoryN))
	harness.Contains(r, "the snapshot holds the page's text", "kept in the backup", b.latest(uuid))
}

// cell is one cell of a sheet, its text inline, as XML escapes it.
func cell(ref, text string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(text)) // a bytes.Buffer never fails a write
	return `<c r="` + ref + `" t="inlineStr"><is><t>` + b.String() + `</t></is></c>`
}

// xlsx is a workbook of one sheet holding rows, its cells' text inline:
// the parts of the Office Open XML package openpyxl needs, and no more.
func xlsx(tb testing.TB, rows [][]string) []byte {
	tb.Helper()
	const rels = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	const pkgRels = "http://schemas.openxmlformats.org/package/2006/relationships"
	const main = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet xmlns="` + main + `"><sheetData>`)
	for i, row := range rows {
		fmt.Fprintf(&sheet, `<row r="%d">`, i+1)
		for j, text := range row {
			sheet.WriteString(cell(fmt.Sprintf("%c%d", 'A'+j, i+1), text))
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	parts := []struct{ name, body string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
			`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>` +
			`</Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="` + pkgRels + `">` +
			`<Relationship Id="rId1" Type="` + rels + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><workbook xmlns="` + main +
			`" xmlns:r="` + rels + `"><sheets><sheet name="Watches" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="` + pkgRels + `">` +
			`<Relationship Id="rId1" Type="` + rels + `/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`},
		{"xl/worksheets/sheet1.xml", sheet.String()},
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, p := range parts {
		w, err := zw.Create(p.name)
		if err == nil {
			_, err = w.Write([]byte(p.body))
		}
		if err != nil {
			tb.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		tb.Fatal(err)
	}
	return out.Bytes()
}

// TestXLSXImport imports two watches from a Wachete .xlsx export through
// the app's import page, as a user moving from Wachete does: the app has
// both, by their URLs and names.
func TestXLSXImport(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	network := isolated(r, e)
	f := startFakes(r, e, image, network)
	f.put(r, "one.html", htmlPage("Divbast fixture, imported one"))
	f.put(r, "two.html", htmlPage("Divbast fixture, imported two"))
	a := startApp(r, e, image, started{Network: network, Env: allowFakes})
	want := map[string]string{siteURL("one.html"): "Divbast import one", siteURL("two.html"): "Divbast import two"}

	book := xlsx(r, [][]string{
		{"Name", "URL"},
		{want[siteURL("one.html")], siteURL("one.html")},
		{want[siteURL("two.html")], siteURL("two.html")},
	})
	got := a.multipartForm("/imports/import", "/imports/import", map[string]string{"file_mapping": "wachete"},
		upload{"xlsx_file", "wachete-export.xlsx", book})
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the import page answers 200", http.StatusOK, got.Status)
	harness.Contains(r, "it says two were imported", "2 imported from Wachete .xlsx", string(got.Body))

	found := map[string]string{}
	for _, w := range a.watches() {
		found[w.URL] = w.Title
	}
	for u, title := range want {
		harness.Equal(checks, "the app watches "+u+" by its name", title, found[u])
	}
}
