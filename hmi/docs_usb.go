package main

// Updating the Docs tab from a USB stick, so whoever writes the docs never
// needs a terminal: put the files in a folder named motor-stand-docs on a
// stick, plug it into the Pi, tap "Load docs from this stick".
//
// The stick's folder REPLACES the docs folder (it's a mirror, not a merge):
// the stick (or the author's PC) is the master copy, and a doc deleted
// there disappears here too. The new set is copied next to the old one
// first and only swapped in when the copy is complete, so a stick pulled
// out halfway leaves the old docs untouched.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const usbDocsFolder = "motor-stand-docs"

// Limits, so a stick with the wrong folder can't fill the SD card.
const (
	maxDocFiles = 500
	maxDocBytes = 200 << 20 // 200 MB
)

// docSticks returns the mounted sticks that have a motor-stand-docs folder.
func (s *server) docSticks() []usbDrive {
	var out []usbDrive
	for _, d := range s.usb.drives() {
		if st, err := os.Stat(filepath.Join(d.Path, usbDocsFolder)); err == nil && st.IsDir() {
			out = append(out, d)
		}
	}
	return out
}

// importDocs mirrors src into dst; returns the number of files copied.
func importDocs(src, dst string) (int, error) {
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		return 0, fmt.Errorf("no %s folder on the stick", usbDocsFolder)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dst), ".docs-new-*")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp) // gone after the swap; cleans up after a failure

	files, total := 0, int64(0)
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if rel == "." {
			return nil
		}
		// Skip hidden files and the junk other OSes leave on sticks
		// (.Trashes, ._x, System Volume Information...).
		base := d.Name()
		if strings.HasPrefix(base, ".") || base == "System Volume Information" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return os.Mkdir(filepath.Join(tmp, rel), 0o755)
		}
		if !d.Type().IsRegular() { // symlinks, devices: never followed
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files++
		total += info.Size()
		if files > maxDocFiles || total > maxDocBytes {
			return fmt.Errorf("too much in %s (limit %d files, %d MB)", usbDocsFolder, maxDocFiles, maxDocBytes>>20)
		}
		return copyFile(p, filepath.Join(tmp, rel))
	})
	if err != nil {
		return 0, err
	}
	if err := os.Chmod(tmp, 0o755); err != nil { // MkdirTemp makes it 0700
		return 0, err
	}

	// Swap: old → .docs-old, new → dst, then delete the old set.
	old := dst + ".old"
	os.RemoveAll(old)
	if err := os.Rename(dst, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Rename(old, dst) // put the old docs back
		return 0, err
	}
	os.RemoveAll(old)
	return files, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func (s *server) handleDocsUSB(w http.ResponseWriter, r *http.Request) {
	drive := r.FormValue("drive")
	if !s.usb.isDrive(drive) {
		http.Redirect(w, r, "/docs?err="+url.QueryEscape("That USB stick isn't mounted any more. Plug it in again and retry."), http.StatusSeeOther)
		return
	}
	n, err := importDocs(filepath.Join(drive, usbDocsFolder), s.docs.dir)
	if err != nil {
		log.Printf("docs: import from %s failed: %v", drive, err)
		http.Redirect(w, r, "/docs?err="+url.QueryEscape("Loading the docs failed, the old ones are kept: "+err.Error()), http.StatusSeeOther)
		return
	}
	log.Printf("docs: loaded %d files from %s", n, drive)
	http.Redirect(w, r, fmt.Sprintf("/docs?loaded=%d", n), http.StatusSeeOther)
}

// handleDocSticks is polled on the docs page (local only), like the
// export page's drive list.
func (s *server) handleDocSticks(w http.ResponseWriter, r *http.Request) {
	s.render(w, "docs.html", "docsticks", s.docSticks())
}
