package main

// One connection to one Pico (real over USB serial, or virtual over an
// in-memory pipe). Replaces the read-only pico.go from Session 03.
//
// The link knows nothing about stations: it delivers each line it reads to
// a callback, sends commands, pings every second, and reconnects forever.

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"go.bug.st/serial"
)

type picoLink struct {
	name   string // "A" or "B"
	offset int    // 0 for A (stations 1–6), 6 for B (7–12)
	where  string // serial path, or "virtual"
	dial   func(ctx context.Context) (io.ReadWriteCloser, error)

	onConnect func(*picoLink)         // after HELLO is sent
	onLine    func(*picoLink, string) // every line received

	mu        sync.Mutex
	conn      io.ReadWriteCloser // nil while disconnected
	out       chan string        // outgoing lines; nil while disconnected
	hello     string             // last HELLO line
	lastRx    time.Time
	lastError string
}

// serialDialer opens a real Pico. For USB CDC the baud rate is ignored, but
// the library needs one. Opening asserts DTR, which the firmware waits for.
func serialDialer(path string) func(context.Context) (io.ReadWriteCloser, error) {
	return func(context.Context) (io.ReadWriteCloser, error) {
		return serial.Open(path, &serial.Mode{BaudRate: 115200})
	}
}

// virtualDialer connects to a virtual Pico through net.Pipe: two connected
// in-memory ends, one for us and one for the virtual Pico's serve loop.
func virtualDialer(v *vpico) func(context.Context) (io.ReadWriteCloser, error) {
	return func(ctx context.Context) (io.ReadWriteCloser, error) {
		ours, theirs := net.Pipe()
		go v.serve(ctx, theirs)
		return ours, nil
	}
}

// run keeps the link up until ctx ends: dial, talk until it fails, retry.
func (l *picoLink) run(ctx context.Context) {
	for ctx.Err() == nil {
		err := l.session(ctx)
		l.mu.Lock()
		l.lastError = err.Error()
		l.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		log.Printf("pico %s (%s): %v (retrying in 2 s)", l.name, l.where, err)
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

// session handles one connection. It always returns a non-nil error.
func (l *picoLink) session(ctx context.Context) error {
	conn, err := l.dial(ctx)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer conn.Close()

	sessCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Outgoing queue + its own writer goroutine. send() only enqueues, so a
	// caller never blocks on the wire. That matters: onLine runs on the
	// reader goroutine, and if it wrote to the connection directly while
	// the Pico was blocked writing to us, each side would wait for the
	// other to read: a deadlock (easy to hit with an unbuffered net.Pipe).
	out := make(chan string, 64)
	go func() {
		for {
			select {
			case <-sessCtx.Done():
				return
			case line := <-out:
				if _, err := io.WriteString(conn, line); err != nil {
					conn.Close() // unblocks the reader below
					return
				}
			}
		}
	}()

	l.mu.Lock()
	l.conn, l.out = conn, out
	l.lastRx = time.Time{}
	l.hello = ""
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.conn, l.out = nil, nil
		l.mu.Unlock()
	}()
	log.Printf("pico %s (%s): connected", l.name, l.where)

	if err := l.send(command{Name: "HELLO"}); err != nil {
		return err
	}
	if l.onConnect != nil {
		l.onConnect(l)
	}

	// Ping every second so the Pico's comms watchdog stays happy. The
	// goroutine ends when this session returns (sessCtx is cancelled).
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-sessCtx.Done():
				return
			case <-t.C:
				l.send(command{Name: "PING"}) // a full queue shows up as a stalled link

			}
		}
	}()
	// Closing the connection also unblocks the reader when ctx ends.
	go func() { <-sessCtx.Done(); conn.Close() }()

	// bufio.Scanner splits the byte stream into lines. USB delivers bytes in
	// packets, not lines; the scanner hides that (and drops a trailing \r).
	sc := bufio.NewScanner(conn)
	for sc.Scan() {
		line := sc.Text()
		l.mu.Lock()
		l.lastRx = time.Now()
		if len(line) > 6 && line[:6] == "HELLO " {
			l.hello = line
		}
		l.mu.Unlock()
		if l.onLine != nil {
			l.onLine(l, line)
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read: %w", err)
	}
	return fmt.Errorf("port closed")
}

// send queues one command line. Safe to call from any goroutine, never
// blocks. One writer goroutine means lines never interleave on the wire.
func (l *picoLink) send(c command) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.out == nil {
		return fmt.Errorf("pico %s not connected", l.name)
	}
	select {
	case l.out <- c.String() + "\n":
		return nil
	default:
		return fmt.Errorf("pico %s: send queue full", l.name)
	}
}

// LinkInfo is the link's state for the top bar.
type LinkInfo struct {
	Name      string
	Stations  string // "1–6"
	Where     string
	Connected bool
	Fresh     bool   // a line arrived in the last 2 s
	Hello     string // e.g. "HELLO 1 0.2.0 6 power"
	LastError string
}

func (l *picoLink) info() LinkInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	return LinkInfo{
		Name: l.name, Stations: fmt.Sprintf("%d–%d", l.offset+1, l.offset+stationsPerPico),
		Where: l.where, Connected: l.conn != nil,
		Fresh: !l.lastRx.IsZero() && time.Since(l.lastRx) < 2*time.Second,
		Hello: l.hello, LastError: l.lastError,
	}
}
