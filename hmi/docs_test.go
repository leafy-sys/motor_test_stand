package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDocList(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"02-export-results.pdf":   "%PDF-1.4",
		"01-start-a-test.md":      "# Start a test\n\nHow to start one or more stations\nfrom the overview.\n\n## Steps\n1. Tap",
		"fault-3-no-current.md":   "# No current while ON\n\n> [!WARNING]\n> Mains.\n\nThe motor drew nothing.",
		"50-fault-5-ssr.md":       "No heading here.\n",
		"fault-99-bogus.md":       "# Not a real fault code",
		"_draft.md":               "# Draft",
		".hidden.md":              "# Hidden",
		"notes.txt":               "not a doc",
		"images/start-button.jpg": "jpeg",
		"images/nested-doc.md":    "# Subfolders are not listed",
	})
	got, err := docLibrary{dir: dir}.list()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range got {
		names = append(names, d.File)
	}
	want := "01-start-a-test.md 02-export-results.pdf 50-fault-5-ssr.md fault-3-no-current.md fault-99-bogus.md"
	if strings.Join(names, " ") != want {
		t.Fatalf("files = %v\nwant    %s", names, want)
	}
	byName := map[string]docEntry{}
	for _, d := range got {
		byName[d.File] = d
	}
	if d := byName["01-start-a-test.md"]; d.Title != "Start a test" || d.Summary != "How to start one or more stations from the overview." || d.Fault != FaultNone {
		t.Errorf("start doc = %+v", d)
	}
	if d := byName["02-export-results.pdf"]; d.Title != "Export results" || !d.PDF {
		t.Errorf("pdf = %+v", d)
	}
	// The summary skips the alert box and takes the first real paragraph.
	if d := byName["fault-3-no-current.md"]; d.Fault != FaultNoCurrent || d.Summary != "The motor drew nothing." {
		t.Errorf("fault doc = %+v", d)
	}
	if d := byName["50-fault-5-ssr.md"]; d.Fault != FaultCurrentWhileOff || d.Title != "Current while OFF (SSR shorted?)" {
		t.Errorf("prefixed fault doc = %+v", d)
	}
	if d := byName["fault-99-bogus.md"]; d.Fault != FaultNone {
		t.Errorf("unknown fault code should be a plain doc: %+v", d)
	}

	lib := docLibrary{dir: dir}
	if f := lib.forFault(FaultNoCurrent); f != "fault-3-no-current.md" {
		t.Errorf("forFault(3) = %q", f)
	}
	if f := lib.forFault(FaultCommsLost); f != "" {
		t.Errorf("forFault(6) = %q, want none", f)
	}
}

func TestDocListMissingFolder(t *testing.T) {
	got, err := docLibrary{dir: filepath.Join(t.TempDir(), "nope")}.list()
	if err != nil || len(got) != 0 {
		t.Fatalf("missing folder: %v, %v", got, err)
	}
}

func TestRenderMarkdown(t *testing.T) {
	out, err := renderMarkdown([]byte("# T\n\n> [!WARNING]\n> Lock out the cabinet first.\n\n" +
		"| a | b |\n|---|---|\n| 1 | 2 |\n\n<script>alert(1)</script>\n\n- [ ] check\n"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{
		`<blockquote class="alert alert-warning"><p class="alert-title">Warning</p><p>Lock out the cabinet first.`,
		"<table>", `type="checkbox"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "<script") || strings.Contains(s, "[!WARNING]") {
		t.Errorf("raw HTML or alert marker left in output:\n%s", s)
	}
}

func TestDocFilesStayInFolder(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "docs")
	writeFiles(t, base, map[string]string{"secret.txt": "stand.json", "docs/images/a.jpg": "jpeg"})
	os.Symlink(filepath.Join(base, "secret.txt"), filepath.Join(dir, "link.txt"))

	s := &server{docs: docLibrary{dir: dir}}
	get := func(p string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/docs/x", nil)
		req.SetPathValue("path", p)
		rec := httptest.NewRecorder()
		s.handleDoc(rec, req)
		return rec
	}
	if rec := get("images/a.jpg"); rec.Code != http.StatusOK || rec.Body.String() != "jpeg" {
		t.Errorf("image: %d %q", rec.Code, rec.Body.String())
	}
	for _, p := range []string{"../secret.txt", "images/../../secret.txt", "link.txt", "/etc/passwd", ".hidden", "images"} {
		if rec := get(p); rec.Code != http.StatusNotFound {
			t.Errorf("%q: status %d, want 404 (body %q)", p, rec.Code, rec.Body.String())
		}
	}
}

func TestImportDocsMirrorsTheStick(t *testing.T) {
	base := t.TempDir()
	stick := filepath.Join(base, "stick", usbDocsFolder)
	dst := filepath.Join(base, "state", "docs")
	writeFiles(t, base, map[string]string{
		"state/docs/old-doc.md":               "# Old",
		"stick/motor-stand-docs/01-a.md":      "# A",
		"stick/motor-stand-docs/images/a.png": "png",
		"stick/motor-stand-docs/._01-a.md":    "mac junk",
		"stick/motor-stand-docs/.Trashes/x":   "junk",
		"stick/elsewhere.txt":                 "outside",
	})
	os.Symlink(filepath.Join(base, "stick", "elsewhere.txt"), filepath.Join(stick, "link.md"))

	n, err := importDocs(stick, dst)
	if err != nil || n != 2 {
		t.Fatalf("import: n=%d err=%v", n, err)
	}
	for _, p := range []string{"01-a.md", "images/a.png"} {
		if _, err := os.Stat(filepath.Join(dst, p)); err != nil {
			t.Errorf("%s not copied", p)
		}
	}
	for _, p := range []string{"old-doc.md", "._01-a.md", ".Trashes", "link.md"} {
		if _, err := os.Stat(filepath.Join(dst, p)); err == nil {
			t.Errorf("%s should not be there", p)
		}
	}
	// No temp or .old folders left behind.
	ents, _ := os.ReadDir(filepath.Dir(dst))
	if len(ents) != 1 {
		t.Errorf("leftovers next to docs: %v", ents)
	}

	// A failed import (no folder) keeps the current docs.
	if _, err := importDocs(filepath.Join(base, "nope"), dst); err == nil {
		t.Error("import from a missing folder should fail")
	}
	if _, err := os.Stat(filepath.Join(dst, "01-a.md")); err != nil {
		t.Error("failed import removed the docs")
	}
}
