package main

import (
	"embed"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"time"
)

// server holds everything the handlers need. Right now that's only the
// parsed templates; in M3 the simulator (and later the serial link) goes
// here too, so handlers can reach it without global variables.
type server struct {
	tmpl *template.Template
}

// pageData is what the index template sees as "." (dot).
// Fields must be exported (capitalized) or the template can't read them.
type pageData struct {
	Title string
}

// handleIndex is a method on *server, so it can use s.tmpl. Its signature
// still matches http.HandlerFunc, so the mux accepts s.handleIndex directly.
func (s *server) handleIndex(w http.ResponseWriter, r *http.Request) {
	data := pageData{Title: "Motor Test Stand"}

	// "index.html" is the template's name: the file's base name, not its path.
	if err := s.tmpl.ExecuteTemplate(w, "index.html", data); err != nil {
		// The template may have written part of the page already, so we
		// can't reliably send a clean error page. Log it so it isn't lost.
		log.Printf("render index: %v", err)
	}
}

func hello(w http.ResponseWriter, _ *http.Request) {
	fmt.Fprintf(w, "hello\n")
}

func headers(w http.ResponseWriter, req *http.Request) {
	for name, values := range req.Header {
		for _, v := range values {
			fmt.Fprintf(w, "%v: %v\n", name, v)
		}
	}
}

func timeHandler(w http.ResponseWriter, r *http.Request) {

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	currentTime := time.Now().Format("3:04:05 PM")

	fmt.Fprintf(w, "<span>%s</span>", currentTime)
}

//go:embed templates
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

func main() {
	addr := flag.String("addr", ":8090", "address to listen on")
	flag.Parse()

	// Parse once at startup.
	tmpl, err := template.ParseFS(templatesFS, "templates/*.html")
	if err != nil {
		log.Fatalf("parse templates: %v", err)
	}
	s := &server{tmpl: tmpl}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleIndex) // {$} = exactly "/", nothing below it
	mux.HandleFunc("GET /hello", hello)
	mux.HandleFunc("GET /headers", headers)
	mux.Handle("GET /static/", http.FileServerFS(staticFS))

	mux.HandleFunc("GET /time", timeHandler)

	log.Printf("listening on %s", *addr)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatalf("server stopped: %v", err)
	}
}
