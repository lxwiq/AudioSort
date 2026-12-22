package cli

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAnnounceRelay_WarnsWhenReachableFromOutside(t *testing.T) {
	tests := map[string]bool{ // whether a warning is expected
		"127.0.0.1": false,
		"127.0.0.2": false,
		"::1":       false,
		"0.0.0.0":   true,
		"::":        true,
		"192.0.2.7": true,
	}
	for ip, want := range tests {
		var out, errOut bytes.Buffer
		newConsole(&out, &errOut).announceRelay(&net.TCPAddr{IP: net.ParseIP(ip), Port: 9697}, "https://indexers.example.com")
		if got := strings.Contains(errOut.String(), "no authentication of its own"); got != want {
			t.Errorf("%s: warned = %v, want %v:\n%s", ip, got, want, errOut.String())
		}
		if !strings.Contains(errOut.String(), "relay listening on http://") || out.Len() != 0 {
			t.Errorf("%s: stderr = %q, stdout = %q", ip, errOut.String(), out.String())
		}
	}
}

func listenLocally(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// A search in progress when the relay is stopped still gets its answer.
func TestServe_FinishesRequestsInProgress(t *testing.T) {
	ln := listenLocally(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		stop()
		time.Sleep(50 * time.Millisecond)
		_, _ = io.WriteString(w, "results")
	})
	served := make(chan error, 1)
	go func() { served <- newConsole(io.Discard, io.Discard).serve(ctx, ln, handler) }()

	resp, err := http.Get("http://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "results" {
		t.Errorf("answer = %q, %v", body, err)
	}
	if err := <-served; err != nil {
		t.Errorf("serve() = %v, want nil after a normal stop", err)
	}
}

func TestServe_ReportsAListenerFailure(t *testing.T) {
	ln := listenLocally(t)
	_ = ln.Close()
	err := newConsole(io.Discard, io.Discard).serve(t.Context(), ln, http.NotFoundHandler())
	if err == nil || !strings.Contains(err.Error(), "the relay stopped") {
		t.Errorf("serve() = %v, want an error", err)
	}
}

// startRelay runs the relay command until stop is called. It returns the address
// of the relay and what the command wrote to stderr, complete once stopped.
func startRelay(t *testing.T, args ...string) (address string, stop func() (stderr string, err error)) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	r, w := io.Pipe()
	cmd := newRelayCmd()
	cmd.SetArgs(append([]string{"--listen", "127.0.0.1:0"}, args...))
	cmd.SetOut(io.Discard)
	cmd.SetErr(w)
	done := make(chan error, 1)
	go func() {
		err := cmd.ExecuteContext(ctx)
		_ = w.Close()
		done <- err
	}()

	var log bytes.Buffer
	lines := bufio.NewReader(io.TeeReader(r, &log))
	for address == "" {
		line, err := lines.ReadString('\n')
		if err != nil {
			t.Fatalf("the relay did not start: %v\n%s", <-done, log.String())
		}
		if _, rest, ok := strings.Cut(line, "listening on http://"); ok {
			address, _, _ = strings.Cut(rest, " ")
		}
	}
	drained := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, lines); close(drained) }()
	return address, func() (string, error) {
		cancel()
		<-drained
		return log.String(), <-done
	}
}

func TestRelay_StopsCleanly(t *testing.T) {
	home := isolate(t)
	clearCredentials(t)
	cfgFile = writeFile(t, home+"/c.yaml", "acquire: {prowlarr_url: https://indexers.example.com}\n")

	_, stop := startRelay(t)
	stderr, err := stop()
	if err != nil || !strings.Contains(stderr, "stopping the relay") {
		t.Errorf("stopping gave %v:\n%s", err, stderr)
	}
}

// The API key goes from the client to Prowlarr and nowhere else.
func TestRelay_ForwardsTheKeyWithoutPrintingIt(t *testing.T) {
	const key = "sentinel-client-key"
	home := isolate(t)
	clearCredentials(t)
	verbose = true
	var refused atomic.Bool
	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != key && r.URL.Query().Get("apikey") != key {
			refused.Store(true)
		}
		if !strings.HasPrefix(r.URL.Path, "/api/v1/search") {
			http.Error(w, "echo "+r.URL.String(), http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, `[{"guid":"g1","title":"Ada Example - Silent Gears [M4B]","protocol":"torrent","seeders":0,"categories":[{"id":3030}]}]`)
	}))
	defer prowlarr.Close()
	cfgFile = writeFile(t, home+"/c.yaml", "acquire: {prowlarr_url: "+prowlarr.URL+"}\n")

	for minSeeders, found := range map[string]bool{"0": true, "2": false} {
		address, stop := startRelay(t, "--min-seeders", minSeeders)
		for _, path := range []string{"/api/v1/search?categories=3030&query=Silent+Gears&apikey=" + key, "/api/v1/indexer"} {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(path, key) {
				req.Header.Set("X-Api-Key", key)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if strings.Contains(path, "search") && strings.Contains(string(body), "Silent Gears") != found {
				t.Errorf("--min-seeders %s: answer = %s, release without seeders expected: %v", minSeeders, body, found)
			}
		}
		stderr, err := stop()
		if err != nil {
			t.Errorf("stopping the relay gave %v", err)
		}
		if strings.Contains(stderr, key) {
			t.Errorf("the API key was printed:\n%s", stderr)
		}
	}
	if refused.Load() {
		t.Error("the API key did not reach Prowlarr")
	}
}

func TestRelay_AddressInUse(t *testing.T) {
	home := isolate(t)
	cfgFile = writeFile(t, home+"/c.yaml", "acquire: {prowlarr_url: https://indexers.example.com}\n")
	ln := listenLocally(t)
	defer ln.Close()

	_, _, err := runCommand(t, newRelayCmd(), "--listen", ln.Addr().String())
	if err == nil || !strings.Contains(err.Error(), "cannot start the relay") {
		t.Errorf("error = %v, want it to say that the relay cannot start", err)
	}
}
