package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"audiosort/internal/abs"
	"audiosort/internal/acquire"
	"audiosort/internal/config"
	"audiosort/internal/prowlarr"
	"audiosort/internal/readmeabook"

	"github.com/spf13/cobra"
)

// Environment variables holding the credentials. They are never read from, nor
// written to, the config file.
const (
	envAudiobookshelfToken = "AUDIOSORT_ABS_TOKEN"
	envReadMeABookUser     = "AUDIOSORT_RMAB_USER"
	envReadMeABookPassword = "AUDIOSORT_RMAB_PASSWORD"
	envProwlarrKey         = "AUDIOSORT_PROWLARR_KEY"
)

// requirement is something a command cannot work without: usually a server, with
// the settings that give access to it.
type requirement struct {
	name  string
	key   string // config key of its address or path
	value func(config.Acquire) string
	note  string // when it is needed, if that depends on the flags
	// unset names the other config keys that must not be empty but are. It is
	// nil when there are none.
	unset func(config.Acquire) []string
	env   []string
}

var (
	audiobookshelf = requirement{
		name:  "audiobookshelf",
		key:   "acquire.audiobookshelf_url",
		value: func(a config.Acquire) string { return a.AudiobookshelfURL },
		env:   []string{envAudiobookshelfToken},
	}
	libraryFolder = requirement{
		name:  "library folder",
		key:   "acquire.library_path",
		value: func(a config.Acquire) string { return a.LibraryPath },
		note:  "only needed by --rename-files and --repair",
	}
	// readMeABook is both the catalogue and the downloader.
	readMeABook = requirement{
		name:  "readmeabook",
		key:   "acquire.readmeabook_url",
		value: func(a config.Acquire) string { return a.ReadMeABookURL },
		env:   []string{envReadMeABookUser, envReadMeABookPassword},
	}
	prowlarrFeed = requirement{
		name:  "prowlarr",
		key:   "acquire.prowlarr_url",
		value: func(a config.Acquire) string { return a.ProwlarrURL },
		unset: func(a config.Acquire) []string {
			if len(a.FeedIndexers) == 0 {
				return []string{"acquire.feed_indexers"}
			}
			return nil
		},
		env: []string{envProwlarrKey},
	}
	// prowlarrUpstream needs no key: the clients of the relay send theirs.
	prowlarrUpstream = requirement{
		name:  "prowlarr",
		key:   "acquire.prowlarr_url",
		value: func(a config.Acquire) string { return a.ProwlarrURL },
	}
)

// envSet reports whether an environment variable has a usable value.
func envSet(name string) bool {
	return strings.TrimSpace(os.Getenv(name)) != ""
}

// checkSettings verifies that everything the command needs is configured, and
// otherwise names all that is missing in a single error.
func checkSettings(command string, cfg *config.Config, needs []requirement) error {
	var keys, vars []string
	for _, need := range needs {
		if need.value(cfg.Acquire) == "" {
			key := need.key
			if need.note != "" {
				key += " (" + need.note + ")"
			}
			keys = append(keys, key)
		}
		if need.unset != nil {
			keys = append(keys, need.unset(cfg.Acquire)...)
		}
		for _, name := range need.env {
			if !envSet(name) {
				vars = append(vars, name)
			}
		}
	}
	if len(keys)+len(vars) == 0 {
		return nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s needs settings that are missing:", command)
	if len(keys) > 0 {
		path, err := config.Path()
		if err != nil {
			path = "the config file"
		}
		fmt.Fprintf(&b, "\n  in %s: %s", path, strings.Join(keys, ", "))
	}
	if len(vars) > 0 {
		fmt.Fprintf(&b, "\n  in the environment: %s", strings.Join(vars, ", "))
	}
	return errors.New(b.String())
}

// reportNeeds prints the settings of the plain-text commands to stderr when
// --verbose is set. Credentials are only said to be set or missing.
func reportNeeds(c *console, cfg *config.Config, stateDir string, needs []requirement) {
	if !verbose {
		return
	}
	path, err := config.Path()
	if err != nil {
		path = "(unknown: " + err.Error() + ")"
	}
	rows := [][2]string{
		{"config file", path},
		{"state", stateDir},
		{"language", cfg.PreferredLanguage},
	}
	for _, need := range needs {
		value := need.value(cfg.Acquire)
		if value == "" {
			value = "(not set)"
		}
		rows = append(rows, [2]string{need.name, value})
		for _, name := range need.env {
			state := "missing"
			if envSet(name) {
				state = "set"
			}
			rows = append(rows, [2]string{"", name + " " + state})
		}
	}
	printSettings(c.errOut, rows)
}

// withSignals runs fn with a context cancelled by Ctrl-C or a termination
// request. A second signal kills the process as usual, in case a server does
// not let go. The TUI commands handle the keyboard and signals themselves.
func withSignals(parent context.Context, fn func(ctx context.Context) error) error {
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer context.AfterFunc(ctx, stop)()
	return fn(ctx)
}

// session is what the plain-text commands start from.
type session struct {
	*console
	cfg      *config.Config
	stateDir string
}

// startSession loads the config, reports it with --verbose and checks that
// everything the command needs is configured.
func startSession(cmd *cobra.Command, needs ...requirement) (*session, error) {
	cfg, err := loadConfig(cmd.ErrOrStderr(), false)
	if err != nil {
		return nil, err
	}
	stateDir, err := config.StateDir()
	if err != nil {
		return nil, err
	}
	c := newConsole(cmd.OutOrStdout(), cmd.ErrOrStderr(),
		credential(envAudiobookshelfToken), os.Getenv(envReadMeABookPassword), credential(envProwlarrKey))
	reportNeeds(c, cfg, stateDir, needs)
	if err := checkSettings(cmd.CommandPath(), cfg, needs); err != nil {
		return nil, err
	}
	return &session{console: c, cfg: cfg, stateDir: stateDir}, nil
}

// credential returns a token or key without the line break left by files and
// copy-paste. It does not suit passwords, where spaces may count.
func credential(name string) string {
	return strings.TrimSpace(os.Getenv(name))
}

// withState opens the state shared by complete, latest and queue, and closes it
// after fn.
func (s *session) withState(fn func(*acquire.State) error) error {
	state, err := acquire.OpenState(s.stateDir)
	if errors.Is(err, acquire.ErrBusy) {
		return fmt.Errorf("%w, try again when it has finished", acquire.ErrBusy)
	}
	if err != nil {
		return s.safeError(err)
	}
	return s.safeError(errors.Join(fn(state), state.Close()))
}

// withService runs fn with a service that talks to the library and to
// ReadMeABook, and to the feed when withFeed is set. fn is cancelled by Ctrl-C.
func (s *session) withService(ctx context.Context, withFeed bool, fn func(context.Context, *acquire.Service) error) error {
	return s.withState(func(state *acquire.State) error {
		svc, err := s.acquireService(state, withFeed)
		if err != nil {
			return err
		}
		return withSignals(ctx, func(ctx context.Context) error { return fn(ctx, svc) })
	})
}

func (s *session) acquireService(state *acquire.State, withFeed bool) (*acquire.Service, error) {
	a := s.cfg.Acquire
	library, err := abs.New(a.AudiobookshelfURL, credential(envAudiobookshelfToken), nil)
	if err != nil {
		return nil, err
	}
	rmab, err := readmeabook.New(a.ReadMeABookURL, credential(envReadMeABookUser), os.Getenv(envReadMeABookPassword), nil)
	if err != nil {
		return nil, err
	}
	svc := &acquire.Service{
		Library:    library,
		Catalog:    rmab,
		Downloader: rmab,
		State:      state,
		Options: acquire.Options{
			Language:           s.cfg.PreferredLanguage,
			MinSeeders:         a.MinSeeders,
			MinDurationMinutes: a.MinDurationMinutes,
			MaxSeriesVolumes:   a.MaxSeriesVolumes,
			MaxActive:          a.MaxActive,
			MaxActiveMP3:       a.MaxActiveMP3,
			SearchPause:        a.SearchPause,
			Exclude:            a.Exclude,
		},
		Log: s.logf,
	}
	if withFeed {
		svc.Feed, err = prowlarr.New(a.ProwlarrURL, credential(envProwlarrKey), a.FeedIndexers, a.FeedCategory, nil)
	}
	return svc, err
}
