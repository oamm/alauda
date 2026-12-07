package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/buildinfo"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/server"
	"github.com/company/service-registry/internal/storage"
	"github.com/company/service-registry/internal/telemetry"
	"github.com/company/service-registry/internal/webstatic"
	"github.com/spf13/cobra"
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "registry",
		Short: "Service Registry - Lightweight service registry and health management",
		Long:  `A modern, self-hosted service registry and service health administration platform.`,
		RunE:  runServer,
	}

	// Global flags
	rootCmd.PersistentFlags().StringP("config", "c", "", "Config file path")
	rootCmd.PersistentFlags().StringP("log-level", "l", "info", "Log level (debug, info, warn, error)")
	rootCmd.PersistentFlags().BoolP("dev", "d", false, "Development mode")

	// Server command
	serverCmd := &cobra.Command{
		Use:   "server",
		Short: "Start the registry server",
		RunE:  runServer,
	}
	rootCmd.AddCommand(serverCmd)
	var printProbeURL bool
	probeCmd := &cobra.Command{
		Use: "probe", Short: "Verify local Core readiness and configured transport", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadCommandConfiguration(cmd)
			if err != nil {
				return err
			}
			origin, err := server.Probe(cmd.Context(), cfg)
			if err == nil && printProbeURL {
				fmt.Fprintln(cmd.OutOrStdout(), origin)
			}
			return err
		},
	}
	probeCmd.Flags().BoolVar(&printProbeURL, "print-url", false, "Print the verified local listener URL")
	rootCmd.AddCommand(probeCmd)

	// Version command
	versionCmd := &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Run: func(cmd *cobra.Command, args []string) {
			info := buildinfo.Current()
			fmt.Printf("registry version %s (commit: %s, date: %s)\n", info.Version, info.Commit, info.BuildDate)
		},
	}
	rootCmd.AddCommand(versionCmd)

	// Migrate command (placeholder for now)
	migrateCmd := &cobra.Command{
		Use:   "migrate",
		Short: "Database migrations",
	}
	migrateUpCmd := &cobra.Command{
		Use:   "up",
		Short: "Run migrations",
		RunE: func(cmd *cobra.Command, args []string) error {
			slog.Info("Running migrations...")
			cfg, err := loadCommandConfiguration(cmd)
			if err != nil {
				return err
			}
			db, err := storage.Open(context.Background(), cfg.Storage)
			if err != nil {
				return fmt.Errorf("%s database initialization failed; verify connectivity, identity and storage configuration", cfg.Storage.Provider)
			}
			defer db.Close()
			err = storage.RunMigrations(context.Background(), db)
			if err != nil {
				return err
			}
			slog.Info("Migrations completed")
			return nil
		},
	}
	migrateCmd.AddCommand(migrateUpCmd)
	rootCmd.AddCommand(migrateCmd)
	rootCmd.AddCommand(categoryCommand())

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func loadCommandConfiguration(cmd *cobra.Command) (*config.Config, error) {
	path, _ := cmd.Flags().GetString("config")
	if path != "" {
		if err := os.Setenv("REGISTRY_CONFIG", path); err != nil {
			return nil, err
		}
	}
	return loadRuntimeConfig()
}

func categoryCommand() *cobra.Command {
	categories := &cobra.Command{Use: "categories", Short: "Manage service category classification"}
	var apply bool
	classify := &cobra.Command{
		Use: "classify", Short: "Preview category assignments for Uncategorized services", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadCommandConfiguration(cmd)
			if err != nil {
				return err
			}
			db, err := storage.Open(cmd.Context(), cfg.Storage)
			if err != nil {
				return fmt.Errorf("%s database initialization failed; verify connectivity, identity and storage configuration", cfg.Storage.Provider)
			}
			defer db.Close()
			report, err := storage.NewServiceRepository(db).ClassifyUncategorized(cmd.Context(), apply)
			if err != nil {
				return err
			}
			output := json.NewEncoder(cmd.OutOrStdout())
			output.SetIndent("", "  ")
			return output.Encode(struct {
				Mode string `json:"mode"`
				storage.ClassificationReport
			}{map[bool]string{false: "dry-run", true: "apply"}[apply], report})
		},
	}
	classify.Flags().BoolVar(&apply, "apply", false, "Persist the proposed category assignments")
	categories.AddCommand(classify)
	return categories
}

func runServer(cmd *cobra.Command, args []string) error {
	configPath, _ := cmd.Flags().GetString("config")
	if configPath != "" {
		_ = os.Setenv("REGISTRY_CONFIG", configPath)
	}

	devMode, _ := cmd.Flags().GetBool("dev")
	if devMode {
		_ = os.Setenv("REGISTRY_DEV_MODE", "true")
	}

	// Load configuration
	cfg, err := loadRuntimeConfig()
	if err != nil {
		slog.Error("Failed to load config", slog.Any("error", err))
		return err
	}
	if cmd.Flags().Changed("log-level") {
		cfg.Server.LogLevel, _ = cmd.Flags().GetString("log-level")
		cfg.OperationalOrigins[config.LogLevelProperty] = "Command line"
	}
	level, err := config.ParseLogLevel(cfg.Server.LogLevel)
	if err != nil {
		return err
	}
	var logLevel slog.LevelVar
	logLevel.Set(level)
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: &logLevel})))

	// Initialize telemetry
	tp, err := telemetry.NewTracerProvider(cfg.Telemetry)
	if err != nil {
		slog.Error("Failed to initialize tracer", slog.Any("error", err))
		return err
	}
	defer tp.Shutdown(context.Background())

	// Initialize database
	db, err := storage.Open(context.Background(), cfg.Storage)
	if err != nil {
		return fmt.Errorf("%s database initialization failed; verify connectivity, identity and storage configuration", cfg.Storage.Provider)
	}
	defer db.Close()
	if cfg.Storage.Provider == "postgres" {
		slog.Info("Storage provider: PostgreSQL")
	} else {
		slog.Info("Storage provider: SQLite")
	}

	// Run migrations
	if err := storage.RunMigrations(context.Background(), db); err != nil {
		slog.Error("Failed to run migrations", slog.Any("error", err))
		return err
	}
	if cfg.Auth.Enabled {
		result, err := auth.NewRepository(db).Bootstrap(context.Background(), cfg.Auth.BootstrapAdminUsername, cfg.Auth.BootstrapAdminEmail, cfg.Auth.BootstrapCredentialPath)
		if err != nil {
			return fmt.Errorf("security bootstrap failed closed: %w", err)
		}
		if result.Created {
			slog.Info("Alauda first-time initialization completed", slog.String("username", result.Username), slog.String("credentialPath", result.CredentialPath))
		}
		if cfg.Server.DevMode && os.Getenv("REGISTRY_RESET_DEV_BOOTSTRAP") == "true" {
			result, err := auth.NewRepository(db).ResetDevelopmentBootstrap(context.Background(), cfg.Auth.BootstrapAdminUsername, cfg.Auth.BootstrapCredentialPath)
			if err != nil {
				return fmt.Errorf("development bootstrap reset failed: %w", err)
			}
			slog.Info("Development bootstrap credential reset", slog.String("username", result.Username), slog.String("credentialPath", result.CredentialPath))
		}
	}

	// Create server
	srv := server.New(db, cfg, webstatic.FileSystem())
	srv.SetLogLevel(&logLevel)

	// Start server
	errChan := make(chan error, 1)
	go func() {
		slog.Info("Starting registry server",
			slog.String("address", cfg.Server.Address),
			slog.Int("port", cfg.Server.Port),
		)
		errChan <- srv.Start()
	}()

	// Handle graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errChan:
		if err != nil {
			slog.Error("Server error", slog.Any("error", err))
			return err
		}
	case sig := <-sigChan:
		slog.Info("Received signal", slog.String("signal", sig.String()))
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			slog.Error("Shutdown error", slog.Any("error", err))
			return err
		}
	}

	return nil
}

func loadRuntimeConfig() (*config.Config, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	if err = cfg.ValidateStorageTransport(); err != nil {
		return nil, err
	}
	return cfg, nil
}
