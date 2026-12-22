package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"audiosort/internal/acquire"

	"github.com/spf13/cobra"
)

// clearCredentials empties the credentials the developer running the tests may
// have in the environment.
func clearCredentials(t *testing.T) {
	t.Helper()
	for _, name := range []string{envAudiobookshelfToken, envReadMeABookUser, envReadMeABookPassword, envProwlarrKey} {
		t.Setenv(name, "")
	}
}

// runCommand executes one of the plain-text commands, built afresh because
// cobra keeps flag values between two executions of the same command.
func runCommand(t *testing.T, cmd *cobra.Command, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := &cobra.Command{Use: "audiosort", SilenceUsage: true, SilenceErrors: true}
	root.SetFlagErrorFunc(flagError)
	root.AddCommand(cmd)
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(append([]string{cmd.Name()}, args...))
	err = root.ExecuteContext(t.Context())
	return out.String(), errOut.String(), err
}

func TestPlainCommands_RejectBadFlags(t *testing.T) {
	isolate(t)
	clearCredentials(t)
	tests := []struct {
		name string
		cmd  func() *cobra.Command
		args []string
		want string
	}{
		{"unknown source", newCompleteCmd, []string{"--sources", "library,bestsellers"}, `invalid --sources "bestsellers": valid sources are library, popular, new, categories`},
		{"no source", newCompleteCmd, []string{"--sources", ""}, "--sources must not be empty"},
		{"zero max", newCompleteCmd, []string{"--search", "--max", "0"}, "invalid --max 0"},
		{"negative pages", newCompleteCmd, []string{"--pages", "-1"}, "invalid --pages -1"},
		{"complete takes no argument", newCompleteCmd, []string{"extra"}, "unknown command"},
		{"latest has no --search", newLatestCmd, []string{"--search"}, "run 'audiosort latest --help' for usage"},
		{"latest takes no argument", newLatestCmd, []string{"extra"}, "unknown command"},
		{"send and remove", newQueueCmd, []string{"--send", "--remove", "B0EXAMPLE1"}, "--send and --remove cannot be used together"},
		{"remove without an ASIN", newQueueCmd, []string{"--remove", "The Brass Lantern"}, "expected an ASIN"},
		{"empty remove", newQueueCmd, []string{"--remove", ""}, "expected an ASIN"},
		{"two items", newChaptersCmd, []string{"one", "two"}, "at most 1 arg"},
		{"empty item", newChaptersCmd, []string{" "}, "ITEM_ID must not be empty"},
		{"empty restore", newChaptersCmd, []string{"--restore", ""}, "--restore must not be empty"},
		{"restore and item", newChaptersCmd, []string{"item-1", "--restore", "all"}, "do not also give ITEM_ID"},
		{"restore and repair", newChaptersCmd, []string{"--repair", "--restore", "all"}, "do not also give --rename-files or --repair"},
		{"address without a port", newRelayCmd, []string{"--listen", "localhost"}, "expected HOST:PORT"},
		{"negative seeders", newRelayCmd, []string{"--min-seeders", "-1"}, "invalid --min-seeders -1"},
		{"restore and apply", newChaptersCmd, []string{"--apply", "--restore", "all"}, "do not also give --apply"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := runCommand(t, tt.cmd(), tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestPlainCommands_NameEveryMissingSetting(t *testing.T) {
	const (
		absKeys      = "acquire.audiobookshelf_url"
		rmabKeys     = "acquire.readmeabook_url"
		prowlarrKeys = "acquire.prowlarr_url, acquire.feed_indexers"
		rmabVars     = envReadMeABookUser + ", " + envReadMeABookPassword
	)
	const libraryKey = "acquire.library_path (only needed by --rename-files and --repair)"
	tests := []struct {
		name       string
		cmd        func() *cobra.Command
		args       []string
		keys, vars string
	}{
		{"complete", newCompleteCmd, nil, absKeys + ", " + rmabKeys, envAudiobookshelfToken + ", " + rmabVars},
		{"complete --search", newCompleteCmd, []string{"--search"}, absKeys + ", " + rmabKeys, envAudiobookshelfToken + ", " + rmabVars},
		{"latest", newLatestCmd, nil, absKeys + ", " + rmabKeys + ", " + prowlarrKeys, envAudiobookshelfToken + ", " + rmabVars + ", " + envProwlarrKey},
		{"queue --send", newQueueCmd, []string{"--send"}, absKeys + ", " + rmabKeys, envAudiobookshelfToken + ", " + rmabVars},
		{"chapters", newChaptersCmd, nil, absKeys, envAudiobookshelfToken},
		{"chapters --restore", newChaptersCmd, []string{"--restore", "all"}, absKeys, envAudiobookshelfToken},
		{"chapters --rename-files", newChaptersCmd, []string{"--rename-files"}, absKeys + ", " + libraryKey, envAudiobookshelfToken},
		{"chapters --repair", newChaptersCmd, []string{"--repair"}, absKeys + ", " + libraryKey, envAudiobookshelfToken},
		{"relay", newRelayCmd, nil, "acquire.prowlarr_url", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := isolate(t)
			clearCredentials(t)
			_, _, err := runCommand(t, tt.cmd(), tt.args...)
			want := "audiosort " + tt.cmd().Name() + " needs settings that are missing:" +
				"\n  in " + filepath.Join(home, ".config", "audiosort", "config.yaml") + ": " + tt.keys
			if tt.vars != "" {
				want += "\n  in the environment: " + tt.vars
			}
			if err == nil || err.Error() != want {
				t.Errorf("error = %v\nwant    %s", err, want)
			}
		})
	}
}

func TestCheckSettings_NamesOnlyWhatIsMissing(t *testing.T) {
	home := isolate(t)
	clearCredentials(t)
	t.Setenv(envAudiobookshelfToken, "token")
	t.Setenv(envReadMeABookUser, "reader")
	t.Setenv(envReadMeABookPassword, " \n") // blank is not a password
	cfgFile = writeFile(t, filepath.Join(home, "c.yaml"), "acquire: {audiobookshelf_url: https://books.example.com, readmeabook_url: https://requests.example.com}\n")

	_, _, err := runCommand(t, newCompleteCmd())
	want := "audiosort complete needs settings that are missing:\n  in the environment: " + envReadMeABookPassword
	if err == nil || err.Error() != want {
		t.Errorf("error = %v\nwant    %s", err, want)
	}
}

func TestQueue_NeedsNoConfiguration(t *testing.T) {
	isolate(t)
	clearCredentials(t)

	stdout, stderr, err := runCommand(t, newQueueCmd())
	if err != nil {
		t.Fatalf("queue error = %v", err)
	}
	if !strings.Contains(stdout, "The queue is empty.") || stderr != "" {
		t.Errorf("stdout = %q, stderr = %q", stdout, stderr)
	}

	_, _, err = runCommand(t, newQueueCmd(), "--remove", " b0example1 ")
	if err == nil || !strings.Contains(err.Error(), "B0EXAMPLE1 is not in the queue") {
		t.Errorf("queue --remove error = %v", err)
	}
}

// A search can hold the state for hours: the queue must stay readable, but not
// be changed under it.
func TestQueue_WhileAnotherRunHoldsTheState(t *testing.T) {
	home := isolate(t)
	state, err := acquire.OpenState(filepath.Join(home, ".local", "state", "audiosort"))
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()

	if stdout, _, err := runCommand(t, newQueueCmd()); err != nil || !strings.Contains(stdout, "The queue is empty.") {
		t.Errorf("queue = %q, %v", stdout, err)
	}
	_, _, err = runCommand(t, newQueueCmd(), "--remove", "B0EXAMPLE1")
	if err == nil || !strings.Contains(err.Error(), "try again when it has finished") {
		t.Errorf("queue --remove error = %v, want advice to try again", err)
	}
}

const (
	absToken     = "sentinel-abs-token"
	rmabPassword = "sentinel-rmab-password"
	rmabSession  = "sentinel-rmab-session"
	prowlarrKey  = "sentinel-prowlarr-key"
)

// carelessServer plays the three servers at once, for an empty library. From
// the path echoAt it answers with the request it received, credentials
// included, as a careless proxy or a debug page would. It records what it got.
type carelessServer struct {
	echoAt string
	status int

	mu       sync.Mutex
	received strings.Builder
}

func (s *carelessServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	dump, err := httputil.DumpRequest(r, true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.received.Write(dump)
	s.mu.Unlock()

	answers := map[string]string{
		"/api/libraries":          `{"libraries":[{"id":"l1","mediaType":"book"}]}`,
		"/api/libraries/l1/items": `{"results":[]}`,
		"/api/auth/local/login":   `{"accessToken":"` + rmabSession + `"}`,
		"/api/requests":           `{"requests":[]}`,
		// A valid answer can hold a credential too, here in a title.
		"/api/v1/search": `[{"guid":"g1","title":"Lonely ` + prowlarrKey + `","seeders":0}]`,
	}
	if answer, ok := answers[r.URL.Path]; ok && r.URL.Path != s.echoAt {
		_, _ = io.WriteString(w, answer)
		return
	}
	w.WriteHeader(s.status)
	_, _ = w.Write(dump)
}

func TestPlainCommands_NeverPrintSecrets(t *testing.T) {
	tests := []struct {
		name   string
		cmd    func() *cobra.Command
		args   []string
		echoAt string
		sent   string // the credential that must have reached the server
	}{
		{"complete, library", newCompleteCmd, []string{"--search"}, "/api/libraries", absToken},
		{"chapters, library", newChaptersCmd, nil, "/api/libraries", absToken},
		{"queue, login", newQueueCmd, []string{"--send"}, "/api/auth/local/login", rmabPassword},
		{"queue, requests", newQueueCmd, []string{"--send"}, "/api/requests", rmabSession},
		{"latest, feed", newLatestCmd, nil, "/api/v1/search", prowlarrKey},
		{"latest, no failure", newLatestCmd, nil, "", prowlarrKey},
	}
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized, http.StatusInternalServerError} {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("%s %d", tt.name, status), func(t *testing.T) {
				home := isolate(t)
				verbose = true
				t.Setenv(envAudiobookshelfToken, absToken)
				t.Setenv(envReadMeABookUser, "reader")
				t.Setenv(envReadMeABookPassword, rmabPassword)
				t.Setenv(envProwlarrKey, prowlarrKey)
				careless := &carelessServer{echoAt: tt.echoAt, status: status}
				srv := httptest.NewServer(careless)
				defer srv.Close()
				cfgFile = writeFile(t, filepath.Join(home, "c.yaml"), "acquire:\n  audiobookshelf_url: "+srv.URL+
					"\n  readmeabook_url: "+srv.URL+"\n  prowlarr_url: "+srv.URL+"\n  feed_indexers: [1]\n")

				stdout, stderr, err := runCommand(t, tt.cmd(), tt.args...)
				if (err != nil) != (tt.echoAt != "") {
					t.Errorf("error = %v", err)
				}
				if !strings.Contains(careless.received.String(), tt.sent) {
					t.Fatalf("%s never reached the server, the test proves nothing", tt.sent)
				}
				text := fmt.Sprint(stdout, stderr, err)
				for _, secret := range []string{absToken, rmabPassword, rmabSession, prowlarrKey} {
					if strings.Contains(text, secret) {
						t.Errorf("%s was printed:\n%s", secret, text)
					}
				}
				if !strings.Contains(stderr, envAudiobookshelfToken+" set") {
					t.Errorf("--verbose should say that the token is set:\n%s", stderr)
				}
			})
		}
	}
}

func TestConsole_CleansExternalText(t *testing.T) {
	var out, errOut bytes.Buffer
	c := newConsole(&out, &errOut, "", "hunter2")
	c.now = func() time.Time { return time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC) }

	c.printf("title \x1b[31mred\x07 with hunter2\nsecond line")
	c.logf("%s", "100%\r\u202egnp.exe")
	c.warnf("%s", "a\tb")
	if got, want := out.String(), "title  [31mred  with [hidden]\nsecond line\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if got, want := errOut.String(), "03:04:05 100% gnp.exe\nwarning: a b\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}

	cause := errors.New("refused hunter2 \x1b[2J")
	err := c.safeError(cause)
	if err.Error() != "refused [hidden]  [2J" || !errors.Is(err, cause) {
		t.Errorf("safeError() = %q, want the cleaned text and the cause kept", err)
	}
	if c.safeError(nil) != nil {
		t.Error("safeError(nil) should be nil")
	}
}

func TestConsole_TableAlignsAndCuts(t *testing.T) {
	var out bytes.Buffer
	c := newConsole(&out, &out)
	cols := []column{{"BOOK", 12}, {"VOL", 0}, {"NOTE", 0}}

	c.table(cols, nil)
	if out.Len() != 0 {
		t.Errorf("a table without rows should print nothing, got %q", out.String())
	}

	c.table(cols, [][]string{
		{"L'Été brûlé à l'est", "3", "accents count for one"},
		{"Short", "", "line\nbreak"},
		{"Exactly 12 c", "10", ""},
	})
	want := `BOOK          VOL  NOTE
L'Été brûlé…  3    accents count for one
Short              line break
Exactly 12 c  10
`
	if out.String() != want {
		t.Errorf("table =\n%s\nwant\n%s", out.String(), want)
	}
}

func TestWithSignals_CancelsOnInterrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process cannot interrupt itself on Windows")
	}
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	err = withSignals(t.Context(), func(ctx context.Context) error {
		if err := self.Signal(os.Interrupt); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return errors.New("the context was not cancelled")
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}
