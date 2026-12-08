// The ingress gate pauses forwarding to a running MyAPI without signaling it.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const statusFormat = "instance=%s generation=%d accepting=%t active=%d uncertain=%d\n"

type gateStatus struct {
	Instance   string
	Generation uint64
	Accepting  bool
	Active     uint64
	Uncertain  uint64
}

func (s gateStatus) writeTo(w io.Writer) error {
	_, err := fmt.Fprintf(w, statusFormat, s.Instance, s.Generation, s.Accepting, s.Active, s.Uncertain)
	return err
}

type gate struct {
	mu     sync.Mutex
	status gateStatus
}

type outcomeKey struct{}

type trackedResponse struct {
	http.ResponseWriter
	uncertain *atomic.Bool
}

func (w trackedResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w trackedResponse) FlushError() error {
	err := http.NewResponseController(w.ResponseWriter).Flush()
	if err != nil {
		w.uncertain.Store(true)
	}
	return err
}

func (g *gate) forward(upstream *url.URL) http.HandlerFunc {
	proxy := &httputil.ReverseProxy{
		Transport: &http.Transport{
			// A fresh upstream connection per request prevents Transport from replaying it.
			DialContext:        (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			DisableKeepAlives:  true,
			DisableCompression: true,
		},
		FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(upstream)
			p.Out.Host = p.In.Host
			p.Out.URL.RawQuery = p.In.URL.RawQuery
			// The private ingress listener accepts requests only from proxies
			// that replace these headers with values they have verified.
			for _, key := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
				if values := p.In.Header.Values(key); len(values) != 0 {
					p.Out.Header[key] = values
				}
			}
		},
		ModifyResponse: func(response *http.Response) error {
			if response.StatusCode == http.StatusSwitchingProtocols ||
				(response.Close && response.ContentLength < 0 && len(response.TransferEncoding) == 0) {
				// A socket EOF alone cannot establish completion of either an
				// upgraded protocol or a response framed by connection close.
				response.Request.Context().Value(outcomeKey{}).(*atomic.Bool).Store(true)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
			r.Context().Value(outcomeKey{}).(*atomic.Bool).Store(true)
			http.Error(w, "MyAPI upstream unavailable", http.StatusBadGateway)
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	return func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		if !g.status.Accepting {
			g.mu.Unlock()
			w.Header().Set("Retry-After", "1")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Connection", "close")
			http.Error(w, "MyAPI maintenance", http.StatusServiceUnavailable)
			return
		}
		g.status.Active++
		g.mu.Unlock()

		var uncertain atomic.Bool
		finished := false
		defer func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.status.Active--
			if !finished || uncertain.Load() || r.Context().Err() != nil {
				g.status.Uncertain++
			}
		}()
		proxy.ServeHTTP(trackedResponse{w, &uncertain}, r.WithContext(context.WithValue(r.Context(), outcomeKey{}, &uncertain)))
		finished = true
	}
}

func (g *gate) control(w http.ResponseWriter, r *http.Request) {
	if !(r.Method == http.MethodGet && r.URL.Path == "/status") &&
		!(r.Method == http.MethodPost && (r.URL.Path == "/open" || r.URL.Path == "/close")) {
		http.NotFound(w, r)
		return
	}

	code := http.StatusOK
	g.mu.Lock()
	if r.Method == http.MethodPost {
		generation, err := strconv.ParseUint(r.Header.Get("X-Gate-Generation"), 10, 64)
		if err != nil || generation != g.status.Generation || r.Header.Get("X-Gate-Instance") != g.status.Instance {
			code = http.StatusConflict
		} else if accepting := r.URL.Path == "/open"; accepting != g.status.Accepting {
			g.status.Accepting = accepting
			g.status.Generation++
		}
	}
	status := g.status
	g.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = status.writeTo(w)
}

func main() {
	log.SetFlags(0)
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		log.Print("usage: myapi-ingress-gate {serve|status|open|close|wait} [flags]")
		return 1
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	controlSocket := flags.String("control-socket", "", "absolute path to the private administration socket")
	if command == "serve" {
		listen := flags.String("listen", "", "private loopback address, defaults to 127.0.0.1:13000")
		dataSocket := flags.String("data-socket", "", "absolute path to an ingress-only UNIX socket instead of TCP")
		upstream := flags.String("upstream", "http://127.0.0.1:3000", "HTTP origin on loopback")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
			return 1
		}
		if err := serve(*listen, *dataSocket, *upstream, *controlSocket); err != nil {
			log.Print(err)
			return 1
		}
		return 0
	}
	if command != "status" && command != "open" && command != "close" && command != "wait" {
		log.Printf("unknown command %q", command)
		return 1
	}

	expected := gateStatus{}
	if command != "status" {
		flags.StringVar(&expected.Instance, "instance", "", "gate instance from the preceding status or close")
		flags.Uint64Var(&expected.Generation, "generation", 0, "gate generation from the preceding status or close")
	}
	var timeout time.Duration
	if command == "wait" {
		flags.DurationVar(&timeout, "timeout", 2*time.Minute, "maximum time to wait for the same closed gate")
	}
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return 1
	}
	hasGeneration := false
	flags.Visit(func(f *flag.Flag) { hasGeneration = hasGeneration || f.Name == "generation" })
	if !filepath.IsAbs(*controlSocket) || (command != "status" && (expected.Instance == "" || !hasGeneration)) {
		log.Print("specify an absolute -control-socket and, for open, close or wait, both -instance and -generation")
		return 1
	}
	if command == "wait" && timeout <= 0 {
		log.Print("wait timeout must be positive")
		return 1
	}
	return operate(command, *controlSocket, expected, timeout)
}

func serve(listen, dataSocket, upstream, controlSocket string) error {
	target, err := url.Parse(upstream)
	if err != nil || target.Scheme != "http" || target.User != nil || (target.Path != "" && target.Path != "/") ||
		target.RawPath != "" || target.ForceQuery || target.RawQuery != "" || target.Fragment != "" || !loopbackAddress(target.Host) {
		return errors.New("upstream must be an http:// loopback IP address and port")
	}
	if listen != "" && dataSocket != "" {
		return errors.New("choose only one of -listen and -data-socket")
	}
	control, err := listenUnix(controlSocket, 0o600, 0o077)
	if err != nil {
		return fmt.Errorf("control socket: %w", err)
	}
	defer control.Close()
	var data net.Listener
	if dataSocket != "" {
		data, err = listenUnix(dataSocket, 0o660, 0o027)
	} else {
		if listen == "" {
			listen = "127.0.0.1:13000"
		}
		if !loopbackAddress(listen) || listen == target.Host {
			return errors.New("listen must be a separate loopback IP address and port")
		}
		data, err = net.Listen("tcp", listen)
	}
	if err != nil {
		return fmt.Errorf("data listener: %w", err)
	}
	defer data.Close()
	var instance [16]byte
	if _, err := rand.Read(instance[:]); err != nil {
		return fmt.Errorf("create gate instance: %w", err)
	}
	g := &gate{status: gateStatus{Instance: hex.EncodeToString(instance[:])}}
	controlServer := &http.Server{Handler: http.HandlerFunc(g.control), ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	dataServer := &http.Server{Handler: g.forward(target), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second}
	failures := make(chan error, 2)
	go func() { failures <- controlServer.Serve(control) }()
	go func() { failures <- dataServer.Serve(data) }()
	return <-failures
}

func loopbackAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return false
	}
	number, err := strconv.ParseUint(port, 10, 16)
	return err == nil && number > 0
}

func listenUnix(path string, socketMode, forbiddenParentMode os.FileMode) (net.Listener, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("absolute socket path required")
	}
	parent, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if !parent.IsDir() || parent.Mode().Perm()&forbiddenParentMode != 0 {
		return nil, errors.New("socket parent directory permissions allow access from outside its trust boundary")
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, socketMode); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}

func operate(command, socket string, expected gateStatus, timeout time.Duration) int {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	method, path := http.MethodGet, "/status"
	if command == "close" || command == "open" {
		method, path = http.MethodPost, "/"+command
	}
	ctx := context.Background()
	if command == "wait" {
		waitContext, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		ctx = waitContext
	}
	var status gateStatus
	var exit int
	for {
		current, code, err := readStatus(ctx, client, method, path, expected)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			log.Print("drain timed out")
			exit = 2
			break
		}
		if err != nil {
			log.Print(err)
			exit = 1
			break
		}
		status = current
		if code == http.StatusConflict || (command == "wait" &&
			(status.Instance != expected.Instance || status.Generation != expected.Generation || status.Accepting)) {
			log.Print("gate instance, generation or admission state changed")
			exit = 1
			break
		}
		if command != "wait" || status.Active == 0 {
			if command == "wait" && status.Uncertain != 0 {
				log.Print("admitted requests have uncertain outcomes")
				exit = 3
			}
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
	if status.Instance != "" {
		if err := status.writeTo(os.Stdout); err != nil {
			log.Print(err)
			return 1
		}
	}
	return exit
}

func readStatus(ctx context.Context, client *http.Client, method, path string, expected gateStatus) (gateStatus, int, error) {
	r, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, nil)
	if err != nil {
		return gateStatus{}, 0, err
	}
	r.Header.Set("X-Gate-Instance", expected.Instance)
	r.Header.Set("X-Gate-Generation", strconv.FormatUint(expected.Generation, 10))
	response, err := client.Do(r)
	if err != nil {
		return gateStatus{}, 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusConflict {
		return gateStatus{}, 0, fmt.Errorf("unexpected control response: HTTP %d", response.StatusCode)
	}
	var status gateStatus
	_, err = fmt.Fscanf(io.LimitReader(response.Body, 4096), statusFormat,
		&status.Instance, &status.Generation, &status.Accepting, &status.Active, &status.Uncertain)
	if err != nil || len(status.Instance) != 32 {
		return gateStatus{}, 0, errors.New("invalid gate status response")
	}
	return status, response.StatusCode, nil
}
