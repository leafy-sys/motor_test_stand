package main

// A basic one-way link: read text lines from a Pico over USB serial (CDC ACM)
// and keep the most recent one for the web handlers.
//
// Deliberately minimal. Not here yet (yours to add): parsing the line into
// fields, sending commands down to the Pico, more than one Pico.

import (
	"bufio"
	"fmt"
	"log"
	"sync"
	"time"

	"go.bug.st/serial"
)

// picoLink owns one serial connection. One goroutine (run) writes the fields
// below; HTTP handlers read them through latest(). The mutex keeps the two
// from touching the fields at the same time.
type picoLink struct {
	path string // e.g. /dev/serial/by-id/usb-...  (stable across replugs)

	mu        sync.Mutex
	connected bool
	lastLine  string
	lastAt    time.Time // when lastLine arrived (Pi's clock)
}

func newPicoLink(path string) *picoLink {
	return &picoLink{path: path}
}

// run keeps the link up forever: open, read until something fails, wait,
// try again. A Pico that is unplugged, reset or reflashed comes back on its
// own without restarting the server. Start it with `go link.run()`.
func (p *picoLink) run() {
	for {
		err := p.readUntilError()
		p.setConnected(false)
		log.Printf("pico %s: %v (retrying in 2 s)", p.path, err)
		time.Sleep(2 * time.Second)
	}
}

// readUntilError opens the port and reads lines until an error. It always
// returns a non-nil error, because a healthy link never ends.
func (p *picoLink) readUntilError() error {
	// For USB CDC the baud rate is ignored (it's USB, not a real UART), but
	// the library needs a value. Opening the port also asserts DTR, which is
	// how the Pico side can tell "a host has the port open".
	port, err := serial.Open(p.path, &serial.Mode{BaudRate: 115200})
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer port.Close() // runs on every return below, including errors

	p.setConnected(true)
	log.Printf("pico %s: connected", p.path)

	// bufio.Scanner splits the byte stream into lines at '\n'. USB delivers
	// bytes in packets, not lines: one Read can hold half a line or three
	// lines. The scanner hides that. (It also drops a trailing '\r'.)
	sc := bufio.NewScanner(port)
	for sc.Scan() {
		p.store(sc.Text())
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read: %w", err)
	}
	return fmt.Errorf("port closed") // Scan returned false with no error (EOF)
}

func (p *picoLink) store(line string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastLine = line
	p.lastAt = time.Now()
}

func (p *picoLink) setConnected(c bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.connected = c
}

// latest returns a copy of the current state. Copies, not pointers: once the
// lock is released the caller can't race with the reader goroutine.
func (p *picoLink) latest() (line string, at time.Time, connected bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastLine, p.lastAt, p.connected
}
