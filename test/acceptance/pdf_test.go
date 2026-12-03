// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// textPDF is a one-page PDF that says text, in Helvetica, one of the
// fonts every PDF reader has built in, with a cross-reference table whose
// offsets are exact, so that pdftohtml reads it without repairing it.
func textPDF(text string) []byte {
	escaped := strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`).Replace(text)
	content := "BT /F1 18 Tf 72 720 Td (" + escaped + ") Tj ET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

// TestPDFWatch watches a PDF on the fakes' site: the app reads its text
// with pdftohtml, which the image ships, and when the PDF changes, its
// next check keeps the new text.
func TestPDFWatch(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	r := redacting(t)
	network := isolated(r, e)
	f := startFakes(r, e, image, network)
	f.put(r, "doc.pdf", textPDF("Divbast fixture PDF, version one"))
	a := startApp(r, e, image, started{Network: network, Env: allowFakes})

	uuid := a.addWatch(siteURL("doc.pdf"), nil)
	first := a.snapshots(uuid, 1)
	checks := harness.NewChecks(r)
	harness.Equal(checks, "the first check works", "", failure(first.LastError))
	harness.Contains(r, "the first snapshot holds the PDF's text", "Divbast fixture PDF, version one", a.latest(uuid))

	f.put(r, "doc.pdf", textPDF("Divbast fixture PDF, version two"))
	a.recheck(uuid)
	a.snapshots(uuid, 2)
	text := a.latest(uuid)
	harness.Contains(r, "the newest snapshot holds the new text", "Divbast fixture PDF, version two", text)
	harness.Lacks(r, "the newest snapshot lacks the old text", "version one", text)
}
