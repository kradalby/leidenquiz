// Command leidenquiz serves the Leiden Pub Quiz website.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/kradalby/kra/tsauth"
	"github.com/kradalby/kra/web"
	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffhelp"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn/ipnstate"

	"github.com/kradalby/leidenquiz/admin"
	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/server"
	"github.com/kradalby/leidenquiz/static"
	"github.com/kradalby/leidenquiz/ui"
)

var version = "dev"

func main() { os.Exit(run()) }

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	root := newRootCmd()
	if err := root.ParseAndRun(ctx, os.Args[1:], ff.WithEnvVarPrefix("LEIDENQUIZ")); err != nil {
		if errors.Is(err, ff.ErrHelp) {
			fmt.Fprint(os.Stderr, ffhelp.Command(root.GetSelected()))

			return 0
		}

		fmt.Fprintf(os.Stderr, "leidenquiz: %v\n", err)

		return 1
	}

	return 0
}

func newRootCmd() *ff.Command {
	fs := ff.NewFlagSet("leidenquiz")

	return &ff.Command{
		Name:        "leidenquiz",
		Usage:       "leidenquiz <command> [flags]",
		ShortHelp:   "the Leiden Pub Quiz website (" + version + ")",
		Flags:       fs,
		Subcommands: []*ff.Command{newServeCmd(fs)},
	}
}

type serveConfig struct {
	hostname    string
	listenAddr  string
	tsKeyPath   string
	dataDir     string
	baseURL     string
	dev         bool
	umamiSiteID string
	umamiURL    string
	logLevel    string
}

func newServeCmd(parent *ff.FlagSet) *ff.Command {
	var c serveConfig

	fs := ff.NewFlagSet("serve").SetParent(parent)
	fs.StringVar(&c.hostname, 0, "hostname", "leidenquiz", "tailnet node name")
	fs.StringVar(&c.listenAddr, 0, "listen-addr", "localhost:56670", "local listener for the public site")
	fs.StringVar(&c.tsKeyPath, 0, "ts-key-path", "", "file holding the Tailscale auth key")
	fs.StringVar(&c.dataDir, 0, "data-dir", ".", "directory for the database and tailnet state")
	fs.StringVar(&c.baseURL, 0, "base-url", "", "public origin, e.g. https://leidenpubquiz.nl")
	fs.BoolVar(&c.dev, 0, "dev", "no tailnet; admin on loopback; base URL from listen-addr")
	fs.StringVar(&c.umamiSiteID, 0, "umami-site-id", "", "umami website id; empty turns analytics off")
	fs.StringVar(&c.umamiURL, 0, "umami-url", "", "umami origin, e.g. https://umami.example.com")
	fs.StringVar(&c.logLevel, 0, "log-level", "info", "debug, info, warn or error")

	return &ff.Command{
		Name:      "serve",
		ShortHelp: "serve the site",
		Flags:     fs,
		Exec: func(ctx context.Context, _ []string) error {
			return serve(ctx, c)
		},
	}
}

// Seeded on first run only; admin edits them after.
var seed = dbsqlc.SeedSettingsParams{
	Weekday:      2, // Tuesday
	StartTime:    "20:00",
	FeeCents:     350,
	ArriveNote:   "Please arrive 15 minutes before.",
	VenueName:    "Grand Café De Burcht",
	VenueAddress: "Burgsteeg 14, Leiden",
	MapUrl:       "https://www.google.com/maps/search/?api=1&query=Grand+Caf%C3%A9+De+Burcht%2C+Burgsteeg+14%2C+Leiden",
	BookingUrl:   "",
	DefaultRoom:  "upstairs, in the Grand Café",
	UploadPrompt: db.DefaultPrompt,
}

// origin parses an origin and rebuilds it from its scheme and host, so
// nothing else typed (userinfo, query, fragment) reaches a page.
func origin(flag, s string, schemes ...string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || !slices.Contains(schemes, u.Scheme) || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || strings.ContainsAny(s, "?#") || u.Opaque != "" {
		return "", fmt.Errorf("%s %q: want an origin like https://example.com", flag, s)
	}

	return u.Scheme + "://" + u.Host, nil
}

func (c serveConfig) validate() (serveConfig, error) {
	var err error

	if c.dev {
		if err := tsauth.CheckDevListen(c.listenAddr); err != nil {
			return c, fmt.Errorf("--dev: %w", err)
		}

		// Dev opens the admin to anyone on loopback: refuse a production
		// setup that turned it on by mistake (LEIDENQUIZ_DEV).
		if c.tsKeyPath != "" {
			return c, errors.New("--dev refuses --ts-key-path: dev mode never joins the tailnet")
		}

		if c.baseURL == "" {
			c.baseURL = "http://" + c.listenAddr
		}

		if u, err := url.Parse(c.baseURL); err != nil || !tsauth.IsLoopbackHost(u.Hostname()) {
			return c, fmt.Errorf("--dev refuses --base-url %q: it must be on loopback", c.baseURL)
		}

		// Analytics never count a developer.
		c.umamiSiteID, c.umamiURL = "", ""

		if c.baseURL, err = origin("--base-url", c.baseURL, "http", "https"); err != nil {
			return c, err
		}
	} else if c.baseURL, err = origin("--base-url", c.baseURL, "https"); err != nil {
		return c, err
	}

	if (c.umamiSiteID == "") != (c.umamiURL == "") {
		return c, errors.New("--umami-site-id and --umami-url go together")
	}

	if c.umamiURL != "" {
		if c.umamiURL, err = origin("--umami-url", c.umamiURL, "https"); err != nil {
			return c, err
		}
	}

	if !c.dev && c.tsKeyPath == "" {
		return c, errors.New("--ts-key-path is required without --dev")
	}

	return c, nil
}

func serve(ctx context.Context, c serveConfig) error {
	c, err := c.validate()
	if err != nil {
		return err
	}

	var level slog.Level
	if err := level.UnmarshalText([]byte(c.logLevel)); err != nil {
		return fmt.Errorf("--log-level: %w", err)
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	set, err := static.Load()
	if err != nil {
		return err
	}

	// The tailnet state below holds the node's keys.
	if err := os.MkdirAll(c.dataDir, 0o700); err != nil {
		return fmt.Errorf("--data-dir: %w", err)
	}

	d, err := db.Open(ctx, filepath.Join(c.dataDir, "leidenquiz.db"), seed)
	if err != nil {
		return err
	}
	defer d.Close()

	site := ui.Site{Assets: set, BaseURL: c.baseURL}
	if c.umamiURL != "" {
		site.UmamiScript, site.UmamiSiteID = c.umamiURL+"/script.js", c.umamiSiteID
	}

	srv, err := server.New(d, site, log, nil)
	if err != nil {
		return err
	}

	k, err := web.NewServer(web.ServerConfig{
		Hostname:        c.hostname,
		LocalAddr:       c.listenAddr,
		AuthKeyPath:     c.tsKeyPath,
		EnableTailscale: !c.dev,
	},
		web.WithLogger(log),
		web.WithTailscaleStateDir(filepath.Join(c.dataDir, "tailscale")),
		web.WithTailnetHostCheck(),
	)
	if err != nil {
		return err
	}

	srv.Public(localMux{k})
	srv.Shared(k)

	gate, err := tsauth.Require(tsauth.Config{
		Cap:     adminCap,
		Tailnet: tailnet{k},
		Dev:     c.dev,
		DevUser: tsauth.User{Name: "dev", Login: "dev"},
		Log:     log,
	}, admin.New(d, site, srv.Changed, log, nil).Handler())
	if err != nil {
		return err
	}

	// In dev there is no tailnet: the admin goes on the loopback listener.
	if c.dev {
		k.HandleLocal("/admin/", admin.Headers(gate))
	} else {
		k.HandleTSOnly("/admin/", admin.Headers(gate))
	}

	log.InfoContext(ctx, "serving", slog.String("version", version), slog.String("listen", c.listenAddr), slog.Bool("dev", c.dev))

	return k.ListenAndServe(ctx)
}

// adminCap is the grant that opens /admin/: {"admin": true}.
const adminCap = "kradalby.no/cap/leidenquiz"

// tailnet asks the node only when a request comes, so the node starts with
// ListenAndServe and not at setup.
//
// shortcut: kra/web has this as the private lazyTailnet; export it there and
// drop this copy.
type tailnet struct{ k *web.KraWeb }

var errNoNode = errors.New("tailnet node not running")

func (t tailnet) WhoIs(ctx context.Context, addr string) (*apitype.WhoIsResponse, error) {
	lc := t.k.TailscaleLocalClient()
	if lc == nil {
		return nil, errNoNode
	}

	return lc.WhoIs(ctx, addr)
}

func (t tailnet) StatusWithoutPeers(ctx context.Context) (*ipnstate.Status, error) {
	lc := t.k.TailscaleLocalClient()
	if lc == nil {
		return nil, errNoNode
	}

	return lc.StatusWithoutPeers(ctx)
}

// localMux mounts on the local listener only.
type localMux struct{ k *web.KraWeb }

func (m localMux) Handle(pattern string, h http.Handler) { m.k.HandleLocal(pattern, h) }
