package main

import (
	"context"
	"embed"
	"flag"
	"log"
	"net/http"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

//go:embed templates
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

func main() {
	addr := flag.String("addr", ":8090", "address to listen on")
	dataPath := flag.String("data", "data/stand.json", "where config, counters and fault history are saved")
	picoA := flag.String("pico-a", "", "serial port of Pico A (stations 1–6), e.g. /dev/serial/by-id/usb-...")
	picoB := flag.String("pico-b", "", "serial port of Pico B (stations 7–12)")
	sim := flag.Bool("sim", false, "use two virtual Picos instead of real ones (bench/demo only)")
	usbRoots := flag.String("usb", "/media/,/run/media/", "comma-separated mount prefixes searched for USB sticks")
	flag.Parse()

	// No silent fallback to simulation: on the stand, a typo in a Pico path
	// must not produce a screen full of "running" motors that don't exist.
	switch {
	case *sim && (*picoA != "" || *picoB != ""):
		log.Fatal("-sim can't be combined with -pico-a/-pico-b")
	case !*sim && *picoA == "" && *picoB == "":
		log.Fatal("no Picos given: pass -pico-a and/or -pico-b (see deploy/README.md), or -sim for a simulation")
	}

	pages, err := parsePages(templatesFS)
	if err != nil {
		log.Fatalf("parse templates: %v", err)
	}

	c, err := newCore(&store{path: *dataPath}, *sim)
	if err != nil {
		log.Fatalf("load %s: %v", *dataPath, err)
	}
	if *sim {
		// Virtual Picos live as long as the program; their "USB cable" is an
		// in-memory pipe that the link dials like a serial port.
		c.addLink(0, "virtual", virtualDialer(newVPico(0, 1)))
		c.addLink(1, "virtual", virtualDialer(newVPico(6, 1)))
	} else {
		if *picoA != "" {
			c.addLink(0, *picoA, serialDialer(*picoA))
		}
		if *picoB != "" {
			c.addLink(1, *picoB, serialDialer(*picoB))
		}
	}

	// ctx is cancelled on Ctrl-C or `systemctl stop` (SIGTERM), so the core
	// can save one last time before the program exits.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	coreDone := make(chan struct{})
	go func() { c.run(ctx); close(coreDone) }()

	s := &server{pages: pages, stand: c,
		usb: usbFinder{mounts: "/proc/mounts", prefixes: strings.Split(*usbRoots, ",")}}

	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.FileServerFS(staticFS))

	mux.HandleFunc("GET /{$}", s.handleOverview) // {$} = exactly "/"
	mux.HandleFunc("GET /board", s.handleBoard)
	mux.HandleFunc("POST /stations/start", s.handleStartSelected)
	mux.HandleFunc("POST /stations/stop", s.handleStopAll)

	mux.HandleFunc("GET /station/{id}", s.handleStation)
	mux.HandleFunc("GET /station/{id}/status", s.handleStatus)
	mux.HandleFunc("POST /station/{id}/config", s.handleConfig)
	mux.HandleFunc("POST /station/{id}/do/{action}", s.handleAction)

	mux.HandleFunc("GET /profiles", s.handleProfiles)
	mux.HandleFunc("POST /profiles", s.handleSaveProfile)

	mux.HandleFunc("GET /export", s.handleExport)
	mux.HandleFunc("GET /export/drives", s.handleDrives)
	mux.HandleFunc("GET /export/{file}", s.handleDownload)
	mux.HandleFunc("POST /export/usb", s.handleSaveUSB)

	mux.HandleFunc("GET /links", s.handleLinks)

	srv := &http.Server{Addr: *addr, Handler: mux}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(shutCtx)
	}()

	mode := "real Picos"
	if *sim {
		mode = "SIMULATION (virtual Picos)"
	}
	log.Printf("listening on %s, %s, data in %s", *addr, mode, *dataPath)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatalf("server stopped: %v", err)
	}
	<-coreDone // wait for the final save
	log.Printf("saved, bye")
}
