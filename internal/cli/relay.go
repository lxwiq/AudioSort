package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"audiosort/internal/relay"

	"github.com/spf13/cobra"
)

// relayGrace is how long a stopping relay waits for the searches in progress. It
// is shorter than the ten seconds container runtimes allow before killing.
const relayGrace = 8 * time.Second

type relayOptions struct {
	listen     string
	minSeeders int
}

func newRelayCmd() *cobra.Command {
	var opts relayOptions
	cmd := &cobra.Command{
		Use:   "relay",
		Short: "Improve the tracker searches of other apps, in front of Prowlarr",
		Long: `Run an HTTP relay in front of Prowlarr that improves audiobook searches: it adds
better worded queries, also looks under plain books, and leaves out packs and
torrents without enough seeders. Point ReadMeABook at the address of the relay
instead of the one of Prowlarr, and keep the same API key. The relay runs until
it is stopped, and answers "ok" on /health.

The relay has no authentication of its own: it forwards the API key sent by the
client, and Prowlarr checks it. It listens on this machine only by default. Use
another address only on a network you trust.

Needs acquire.prowlarr_url in the config file, and nothing in the environment.`,
		Example: `  audiosort relay
  audiosort relay --listen 127.0.0.1:9800 --min-seeders 1`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, _, err := net.SplitHostPort(opts.listen); err != nil {
				return fmt.Errorf("invalid --listen %q: expected HOST:PORT, such as 127.0.0.1:9697", opts.listen)
			}
			if opts.minSeeders < 0 {
				return fmt.Errorf("invalid --min-seeders %d: must not be negative", opts.minSeeders)
			}
			return runRelay(cmd, opts)
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.listen, "listen", "127.0.0.1:9697", "address to listen on, as `HOST:PORT`")
	f.IntVar(&opts.minSeeders, "min-seeders", 2, "leave out the torrents with fewer seeders, 0 to keep them all")
	return cmd
}

func runRelay(cmd *cobra.Command, opts relayOptions) error {
	s, err := startSession(cmd, prowlarrUpstream)
	if err != nil {
		return err
	}
	minSeeders := opts.minSeeders
	if minSeeders == 0 {
		minSeeders = -1 // zero is the default of the relay package, not "no limit"
	}
	handler, err := relay.New(s.cfg.Acquire.ProwlarrURL, relay.Options{MinSeeders: minSeeders, Log: s.logf})
	if err != nil {
		return s.safeError(err)
	}
	return withSignals(cmd.Context(), func(ctx context.Context) error {
		var lc net.ListenConfig
		ln, err := lc.Listen(ctx, "tcp", opts.listen)
		if err != nil {
			return fmt.Errorf("cannot start the relay: %w", err)
		}
		s.announceRelay(ln.Addr(), s.cfg.Acquire.ProwlarrURL)
		return s.serve(ctx, ln, handler)
	})
}

func (c *console) announceRelay(addr net.Addr, upstream string) {
	if !isLoopback(addr) {
		c.warnf("other machines can reach the relay on %s, and it has no authentication of its own", addr)
	}
	c.logf("relay listening on http://%s for %s", addr, upstream)
}

// isLoopback reports whether only this machine can connect to addr. It is asked
// about the address really bound: a host name says nothing by itself.
func isLoopback(addr net.Addr) bool {
	tcp, ok := addr.(*net.TCPAddr)
	return ok && tcp.IP.IsLoopback()
}

// serve answers requests until ctx is cancelled, then lets those in progress
// finish for a moment. Being stopped is the normal end of a relay, not an error.
func (c *console) serve(ctx context.Context, ln net.Listener, handler http.Handler) error {
	srv := &http.Server{
		Handler: handler,
		// No limit on the whole exchange: a search waits for slow trackers.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()

	select {
	case err := <-failed:
		return fmt.Errorf("the relay stopped: %w", err)
	case <-ctx.Done():
	}

	c.logf("stopping the relay")
	grace, cancel := context.WithTimeout(context.WithoutCancel(ctx), relayGrace)
	defer cancel()
	err := srv.Shutdown(grace)
	if errors.Is(err, context.DeadlineExceeded) {
		c.warnf("searches still in progress were cut")
		return srv.Close()
	}
	return err
}
