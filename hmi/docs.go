package main

// The Docs tab: work instructions (SWIs) and fault troubleshooting pages
// for the operators, read from a folder on the Pi (-docs), not built into
// the binary, so whoever writes them can update them without a rebuild.
//
//	01-start-a-test.md        shown in the table, in file-name order
//	02-export-results.pdf     PDFs work too (Chromium shows them itself)
//	fault-3-no-current.md     "fault-<code>": also linked from the fault box
//	images/start-button.jpg   anything else is served as-is (pictures)
//	_draft.md, .hidden        names starting with _ or . are not listed
//
// The title of a Markdown file is its first "# " heading; the line under
// the table entry is its first paragraph. A PDF's title comes from its file
// name ("02-export-results.pdf" → "Export results").
//
// Markdown is GitHub-flavoured (tables, task lists) plus GitHub's alert
// boxes: a quote starting with [!WARNING], [!CAUTION], [!IMPORTANT],
// [!NOTE] or [!TIP]. Raw HTML in the files is dropped, not rendered.
//
// Files are opened through os.Root, which refuses any path that leaves the
// folder (../, absolute paths, symlinks pointing outside).

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
)

type docLibrary struct {
	dir string
}

type docEntry struct {
	File    string    // file name inside the folder, e.g. "01-start-a-test.md"
	Title   string    // what the table shows
	Summary string    // first paragraph (Markdown only)
	PDF     bool      // a PDF, not Markdown
	Fault   FaultCode // which fault it explains; FaultNone for procedures
}

// faultDocName matches "fault-3-...", optionally after a sort prefix such
// as "50-": the doc explains fault code 3.
var faultDocName = regexp.MustCompile(`(?i)^(?:\d+[-_ ])?fault[-_ ]?(\d+)\b`)

// sortPrefix is the "01-" that only sets the order.
var sortPrefix = regexp.MustCompile(`^\d+[-_ ]+`)

// list returns the documents in the folder, in file-name order. A missing
// folder is not an error: there are just no docs yet.
func (d docLibrary) list() ([]docEntry, error) {
	if d.dir == "" {
		return nil, nil
	}
	ents, err := os.ReadDir(d.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []docEntry
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			continue
		}
		ext := strings.ToLower(path.Ext(name))
		if ext != ".md" && ext != ".pdf" {
			continue
		}
		de := docEntry{File: name, PDF: ext == ".pdf", Title: titleFromName(name)}
		if m := faultDocName.FindStringSubmatch(name); m != nil {
			if n, _ := strconv.Atoi(m[1]); n > int(FaultNone) && n <= int(FaultPicoReset) {
				de.Fault = FaultCode(n)
				de.Title = de.Fault.String() // unless the file has a heading
			}
		}
		if !de.PDF {
			if src, err := d.read(name); err == nil {
				if t, s := mdTitleSummary(src); t != "" {
					de.Title, de.Summary = t, s
				} else {
					de.Summary = s
				}
			}
		}
		out = append(out, de)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out, nil
}

// forFault returns the file that explains a fault code, or "".
func (d docLibrary) forFault(f FaultCode) string {
	if f == FaultNone {
		return ""
	}
	docs, _ := d.list()
	for _, de := range docs {
		if de.Fault == f {
			return de.File
		}
	}
	return ""
}

// read returns one file's bytes, confined to the folder.
func (d docLibrary) read(name string) ([]byte, error) {
	root, err := os.OpenRoot(d.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return fs.ReadFile(root.FS(), name)
}

// titleFromName: "02-export_results.pdf" → "Export results".
func titleFromName(name string) string {
	s := strings.TrimSuffix(name, path.Ext(name))
	s = sortPrefix.ReplaceAllString(s, "")
	s = strings.NewReplacer("-", " ", "_", " ").Replace(s)
	s = strings.TrimSpace(s)
	if s == "" {
		return name
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// mdTitleSummary pulls the first "# " heading and the first paragraph
// (as plain text, at most ~160 characters) out of a Markdown file.
func mdTitleSummary(src []byte) (title, summary string) {
	sc := bufio.NewScanner(bytes.NewReader(src))
	var para []string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case title == "" && len(para) == 0 && strings.HasPrefix(line, "# "):
			title = strings.TrimSpace(line[2:])
		case line == "":
			if len(para) > 0 {
				goto done
			}
		case strings.HasPrefix(line, "#"), strings.HasPrefix(line, ">"), strings.HasPrefix(line, "!["),
			strings.HasPrefix(line, "|"), strings.HasPrefix(line, "-"), strings.HasPrefix(line, "*"),
			strings.HasPrefix(line, "<"), len(line) > 1 && line[0] >= '0' && line[0] <= '9' && strings.Contains(line[:min(4, len(line))], "."):
			// headings, quotes, images, tables, lists: not a summary
			if len(para) > 0 {
				goto done
			}
		default:
			para = append(para, line)
		}
	}
done:
	summary = strings.Join(para, " ")
	summary = strings.NewReplacer("**", "", "__", "", "`", "").Replace(summary)
	if r := []rune(summary); len(r) > 160 {
		summary = strings.TrimSpace(string(r[:157])) + "…"
	}
	return title, summary
}

var markdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM), // tables, task lists, strikethrough, autolinks
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	// No html.WithUnsafe(): raw HTML in a file is left out of the page.
)

// GitHub alert syntax: goldmark renders "> [!WARNING]\n> text" as
// <blockquote>\n<p>[!WARNING]\ntext ...; turn that into a styled box.
var alertRe = regexp.MustCompile(`<blockquote>\s*<p>\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*`)

func renderMarkdown(src []byte) (template.HTML, error) {
	var buf bytes.Buffer
	if err := markdown.Convert(src, &buf); err != nil {
		return "", err
	}
	out := alertRe.ReplaceAllStringFunc(buf.String(), func(m string) string {
		kind := alertRe.FindStringSubmatch(m)[1]
		label := kind[:1] + strings.ToLower(kind[1:])
		return fmt.Sprintf(`<blockquote class="alert alert-%s"><p class="alert-title">%s</p><p>`,
			strings.ToLower(kind), label)
	})
	// An alert with nothing after the marker on its line leaves "<p></p>".
	out = strings.ReplaceAll(out, "<p></p>", "")
	return template.HTML(out), nil // goldmark escaped the text; raw HTML was dropped
}

// ---- Handlers ----

type docsPage struct {
	basePage
	Dir        string
	Procedures []docEntry
	Faults     []docEntry
	Error      string
	Loaded     string // files loaded from a stick (after a redirect)
	Sticks     []usbDrive
}

func (s *server) handleDocs(w http.ResponseWriter, r *http.Request) {
	p := docsPage{basePage: s.base(r, "Docs", "docs"), Dir: s.docs.dir,
		Error: r.URL.Query().Get("err"), Loaded: r.URL.Query().Get("loaded")}
	if !p.ViewOnly {
		p.Sticks = s.docSticks()
	}
	all, err := s.docs.list()
	if err != nil {
		p.Error = "Can't read the docs folder: " + err.Error()
	}
	for _, d := range all {
		if d.Fault != FaultNone {
			p.Faults = append(p.Faults, d)
		} else {
			p.Procedures = append(p.Procedures, d)
		}
	}
	s.render(w, "docs.html", "layout", p)
}

type docPage struct {
	basePage
	File      string
	Body      template.HTML // rendered Markdown
	PDF       bool
	Back      string // where the back button goes
	BackLabel string
}

// handleDoc shows one document inside the HMI's layout (the kiosk has no
// browser back button, so every page needs its own way back), or serves a
// file as-is: pictures, and the PDF itself for the viewer's <iframe>.
func (s *server) handleDoc(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("path")
	for _, part := range strings.Split(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") {
			http.NotFound(w, r)
			return
		}
	}
	ext := strings.ToLower(path.Ext(name))
	_, raw := r.URL.Query()["raw"]
	if (ext == ".md" || ext == ".pdf") && !raw {
		s.showDoc(w, r, name, ext == ".pdf")
		return
	}
	s.serveDocFile(w, r, name)
}

func (s *server) showDoc(w http.ResponseWriter, r *http.Request, name string, pdf bool) {
	src, err := s.docs.read(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	p := docPage{File: name, PDF: pdf, Back: "/docs", BackLabel: "All docs"}
	title := titleFromName(name)
	if !pdf {
		if t, _ := mdTitleSummary(src); t != "" {
			title = t
		}
		if p.Body, err = renderMarkdown(src); err != nil {
			http.Error(w, "can't render "+name+": "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	// Opened from a station's fault box: go back to that station.
	if from := r.URL.Query().Get("from"); strings.HasPrefix(from, "/station/") {
		if id, err := strconv.Atoi(strings.TrimPrefix(from, "/station/")); err == nil && id >= 1 && id <= NumStations {
			p.Back, p.BackLabel = from, fmt.Sprintf("Station %d", id)
		}
	}
	p.basePage = s.base(r, title, "docs")
	s.render(w, "doc.html", "layout", p)
}

func (s *server) serveDocFile(w http.ResponseWriter, r *http.Request, name string) {
	root, err := os.OpenRoot(s.docs.dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	// ServeContent picks the Content-Type from the extension and handles
	// range requests (the PDF viewer uses them).
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}
