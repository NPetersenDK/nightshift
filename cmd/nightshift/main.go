package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	nightshift "nightshift"
	"nightshift/internal/api"
	"nightshift/internal/auth"
	"nightshift/internal/config"
	"nightshift/internal/crypto"
	mcpserver "nightshift/internal/mcp"
	"nightshift/internal/runner"
	"nightshift/internal/scheduler"
	"nightshift/internal/store"
	webhandler "nightshift/internal/web"
)

var version = "dev"

func main() {
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}

	var err error
	switch cmd {
	case "serve":
		err = runServe()
	case "agent-run":
		err = runner.RunAgentCLI()
	case "agent-usage":
		err = runner.RunUsageCLI()
	case "close":
		err = runner.RunCloseCLI(args)
	case "version":
		fmt.Println(version)
	default:
		err = fmt.Errorf("unknown command %q (usage: nightshift [serve|agent-run|agent-usage|close|version])", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func runServe() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	dist, err := nightshift.WebDist()
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	cipher, err := crypto.New(cfg.EncryptionKey)
	if err != nil {
		return fmt.Errorf("cipher: %w", err)
	}

	var st store.Store
	if cfg.StoreBackend == "memory" {
		slog.Warn("using in-memory store (NIGHTSHIFT_STORE_BACKEND=memory); data will not persist")
		st = store.NewMemoryStore()
	} else {
		az, err := store.NewAzureTableStore(ctx, cfg.AzureConnString, cfg.AzureTablesURL, cfg.AzureTablePrefix)
		if err != nil {
			return fmt.Errorf("azure table store: %w", err)
		}
		st = az
		slog.Info("connected to Azure Table Storage", "prefix", cfg.AzureTablePrefix)
	}

	var oidcClient *auth.OIDC
	if cfg.OIDCIssuer != "" {
		oidcClient, err = auth.NewOIDC(ctx, auth.OIDCConfig{
			Issuer:       cfg.OIDCIssuer,
			ClientID:     cfg.OIDCClientID,
			ClientSecret: cfg.OIDCClientSecret,
			RedirectURL:  cfg.OIDCRedirectURL,
			GroupsClaim:  cfg.OIDCGroupsClaim,
			Roles: auth.RoleMap{
				Claim:   cfg.OIDCRolesClaim,
				Map:     auth.ParseRoleMap(cfg.OIDCRoleMap),
				Default: auth.Role(cfg.OIDCDefaultRole),
			},
		})
		if err != nil {
			return fmt.Errorf("oidc init: %w", err)
		}
		slog.Info("OIDC configured", "issuer", cfg.OIDCIssuer, "rolesClaim", cfg.OIDCRolesClaim, "defaultRole", cfg.OIDCDefaultRole)
	} else {
		slog.Warn("NIGHTSHIFT_OIDC_ISSUER is unset; SSO login is disabled")
	}

	var rt runner.Runtime
	switch cfg.Runtime {
	case "k8s":
		k8sRT, err := runner.NewK8sRuntime(cfg)
		if err != nil {
			return fmt.Errorf("k8s runtime: %w", err)
		}
		rt = k8sRT
		slog.Info("using Kubernetes Jobs runtime", "namespace", cfg.K8sNamespace, "image", cfg.AgentImage)
	default:
		rt = runner.NewDockerRuntime(cfg)
		slog.Info("using Docker runtime", "image", cfg.AgentImage)
	}

	sessions := &auth.Manager{Key: cfg.SessionKey, Secure: !cfg.InsecureCookies}
	hub := runner.NewActivityHub()
	mgr := runner.NewManager(cfg, st, cipher, sessions, rt, hub)

	authHandler := &auth.Handler{
		OIDC:      oidcClient,
		Sessions:  sessions,
		Store:     st,
		Providers: cfg.LoginProviders,
		PublicURL: cfg.PublicURL,
		Secure:    !cfg.InsecureCookies,
	}

	mux := http.NewServeMux()
	authHandler.Register(mux)

	oauthHandler := &auth.MCPOAuthHandler{
		Sessions:  sessions,
		Store:     st,
		PublicURL: cfg.PublicURL,
		Secure:    !cfg.InsecureCookies,
	}
	oauthHandler.Register(mux)

	apiSrv := &api.Server{
		Cfg:      cfg,
		Store:    st,
		Cipher:   cipher,
		Auth:     authHandler,
		Sessions: sessions,
		Runner:   mgr,
		Hub:      hub,
		Version:  version,
	}
	apiSrv.Register(mux)

	mcpSvc := &mcpserver.Service{
		Store:     st,
		Runner:    mgr,
		Hub:       hub,
		Sessions:  sessions,
		PublicURL: cfg.PublicURL,
	}
	mux.Handle("/mcp", mcpSvc.Handler())

	// Design CSS also needs to be reachable by /auth/oidc/callback denied page.
	mux.Handle("/", webhandler.Handler(dist))

	sched := scheduler.New(st, mgr, cfg.SchedulerInterval, cfg.MaxAutoUserRuns)
	go sched.Run(ctx)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	slog.Info("nightshift server listening", "addr", cfg.HTTPAddr, "version", version)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
