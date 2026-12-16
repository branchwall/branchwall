// Command branchwall-server runs the Branchwall server.
//
//	branchwall-server [flags]          serve (see -h for flags and env vars)
//	branchwall-server token [flags]    create a person's agent token and print it once
//	branchwall-server version
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/branchwall/branchwall/deploy"
	"github.com/branchwall/branchwall/pkg/buildinfo"
	"github.com/branchwall/branchwall/pkg/github"
	"github.com/branchwall/branchwall/pkg/protocol"
	"github.com/branchwall/branchwall/pkg/server"
	"github.com/branchwall/branchwall/pkg/server/sqlitestore"
	"github.com/branchwall/branchwall/web"
)

// version is buildinfo.Version, which the Makefile and the release workflow
// set with -ldflags -X (see pkg/buildinfo).
var version = buildinfo.Version

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "branchwall-server:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "token":
			return sqlitestore.TokenCommand(args[1:], os.Getenv, os.Stdout, os.Stderr)
		case "version":
			fmt.Println(version)
			return nil
		}
	}
	cfg, err := server.ParseConfig(args, os.Getenv, os.Stderr)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(log)
	log.Info("branchwall-server", "version", version, "commit", buildinfo.CommitHash(), "build", buildinfo.Source)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := sqlitestore.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer store.Close()

	opts := server.Options{Config: cfg, Store: store, Static: web.FS, Logger: log,
		Version: version, InstallScripts: deploy.InstallScripts}

	if cfg.StateFile == "" && (cfg.GitHubAppID != 0 || cfg.GitHubToken != "") {
		src, status, health, err := startGitHub(ctx, cfg, log)
		if err != nil {
			return err
		}
		opts.Source, opts.SourceStatus, opts.SourceHealth = src, status, health
		if cfg.GitHubWebhookSecret != "" {
			opts.Webhook = src.WebhookHandler()
		}
	}

	srv, err := server.New(opts)
	if err != nil {
		return err
	}
	if cfg.StateFile != "" {
		log.Info("state-file mode: agent and GitHub endpoints are off", "file", cfg.StateFile)
	}
	if cfg.AdminPassword == "" {
		log.Warn("no admin password set: the settings page is disabled")
	}
	return srv.ListenAndServe(ctx)
}

// startGitHub builds the GitHub source and runs it in the background. The
// returned status func reports the source's last error for the settings page,
// and health its state for the TVs (down once Run has stopped with an error).
func startGitHub(ctx context.Context, cfg server.Config, log *slog.Logger) (*github.Source, func() string, func() []protocol.HealthComponent, error) {
	var key []byte
	gcfg := github.Config{
		WebhookSecret: cfg.GitHubWebhookSecret, Logger: log,
		PollEvery: cfg.GitHubPoll, ResyncEvery: cfg.GitHubResync,
	}
	if cfg.GitHubAppID != 0 {
		var err error
		if key, err = os.ReadFile(cfg.GitHubKeyFile); err != nil {
			return nil, nil, nil, fmt.Errorf("github key: %w", err)
		}
		gcfg.AppID, gcfg.PrivateKeyPEM = cfg.GitHubAppID, key
	} else {
		gcfg.Token = cfg.GitHubToken
		log.Info("GitHub source using a personal access token (BRANCHWALL_GITHUB_TOKEN)")
	}
	if cfg.GitHubWebhookSecret == "" {
		log.Info("GitHub webhooks off (no BRANCHWALL_GITHUB_WEBHOOK_SECRET): polling", "every", cfg.GitHubPoll)
	} else {
		log.Info("GitHub webhooks on at POST /github/webhook", "poll", cfg.GitHubPoll, "poll_with_webhooks", cfg.GitHubResync)
	}
	src, err := github.New(gcfg)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("github: %w", err)
	}
	var mu sync.Mutex
	var runErr error
	var stoppedAt time.Time
	go func() {
		err := src.Run(ctx)
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Error("github source stopped", "err", err)
			mu.Lock()
			runErr, stoppedAt = err, time.Now()
			mu.Unlock()
		}
	}()
	status := func() string {
		mu.Lock()
		defer mu.Unlock()
		if runErr != nil {
			return "error: " + runErr.Error()
		}
		if s, ok := any(src).(interface{ Status() string }); ok {
			return s.Status()
		}
		return "ok"
	}
	health := func() []protocol.HealthComponent {
		mu.Lock()
		stopped, at := runErr != nil, stoppedAt
		mu.Unlock()
		if stopped {
			return []protocol.HealthComponent{{ID: github.HealthGitHub, Name: "GitHub sync",
				Status: protocol.HealthDown, Since: &at, Message: "GitHub sync stopped"}}
		}
		return src.Health()
	}
	return src, status, health, nil
}
