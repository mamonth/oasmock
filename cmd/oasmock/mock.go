package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/loader"
	"github.com/mamonth/oasmock/internal/server"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const (
	defaultPort    = 19191
	defaultTLSPort = 8443
	defaultDelay   = 0 // milliseconds
	minPort        = 1
	maxPort        = 65535
)

type tlsOptions struct {
	cert    string
	key     string
	port    int
	portSet bool
}

func (t tlsOptions) enabled() bool {
	return t.cert != "" && t.key != ""
}

type mockConfig struct {
	sources      []string
	prefixes     []string
	port         int
	delay        int
	verbose      bool
	noCORS       bool
	historySize  int
	noControlAPI bool
	tls          tlsOptions
	wsKeepalive  *asyncapi.WSKeepalive
}

func validationError(format string, args ...any) error {
	return &cliError{
		code:    2,
		message: fmt.Sprintf(format, args...),
	}
}

func schemaError(format string, args ...any) error {
	return &cliError{
		code:    3,
		message: fmt.Sprintf(format, args...),
	}
}

func portError(format string, args ...any) error {
	return &cliError{
		code:    4,
		message: fmt.Sprintf(format, args...),
	}
}

func certificateError(format string, args ...any) error {
	return &cliError{
		code:    5,
		message: fmt.Sprintf(format, args...),
	}
}

// validatePort validates the --port flag value. Port 0 selects an OS-assigned
// (ephemeral) port and is always valid (RS.CLI.32).
func validatePort(port int) error {
	if port != 0 && (port < minPort || port > maxPort) {
		return validationError("port must be between 1 and 65535")
	}
	return nil
}

// tlsPortExplicit reports whether the TLS port came from a CLI flag, an
// environment variable, or the configuration file. viper.IsSet cannot be used
// because the bound flag default makes every key appear set.
func tlsPortExplicit(cmd *cobra.Command) bool {
	if cmd != nil {
		if flag := cmd.Flags().Lookup("tls-port"); flag != nil && flag.Changed {
			return true
		}
	}
	if _, ok := os.LookupEnv("OASMOCK_TLS_PORT"); ok {
		return true
	}
	return viper.InConfig("tls_port")
}

func resolveTLSOptions(cmd *cobra.Command) tlsOptions {
	return tlsOptions{
		cert:    viper.GetString("tls_cert"),
		key:     viper.GetString("tls_key"),
		port:    viper.GetInt("tls_port"),
		portSet: tlsPortExplicit(cmd),
	}
}

// validateTLSOptions rejects incomplete TLS configuration before any listener
// is bound. Port 0 selects an OS-assigned (ephemeral) TLS port (RS.CLI.36).
func validateTLSOptions(t tlsOptions, httpPort int) error {
	hasCert, hasKey := t.cert != "", t.key != ""
	if hasCert != hasKey {
		return validationError("--tls-cert and --tls-key must be provided together")
	}
	if t.portSet && !t.enabled() {
		return validationError("--tls-port requires both --tls-cert and --tls-key")
	}
	if !t.enabled() {
		return nil
	}
	if t.port != 0 && (t.port < minPort || t.port > maxPort) {
		return validationError("TLS port must be between 1 and 65535")
	}
	if t.port != 0 && t.port == httpPort {
		return validationError("TLS port must differ from the HTTP port")
	}
	return nil
}

func parseSchemaConfig(cmd *cobra.Command) error {
	// If --from flag was provided, ignore YAML schema configuration
	if cmd != nil && cmd.Flags().Changed("from") {
		return nil
	}

	schemasVal := viper.Get("schemas")

	// Handle schemas list
	if schemasVal != nil {
		schemas, ok := schemasVal.([]any)
		if !ok {
			return validationError("'schemas' must be a list")
		}

		var sources []string
		var prefixes []string

		for i, item := range schemas {
			switch v := item.(type) {
			case string:
				sources = append(sources, v)
				prefixes = append(prefixes, "")
			case map[string]any:
				src, ok := v["src"].(string)
				if !ok {
					return validationError("schemas[%d] must have a string 'src' field", i)
				}
				sources = append(sources, src)

				prefix, _ := v["prefix"].(string)
				prefixes = append(prefixes, prefix)
			default:
				return validationError("schemas[%d] must be a string or object with 'src' field", i)
			}
		}

		config.sources = sources
		config.prefixes = prefixes
	}

	return nil
}

var config mockConfig

var mockCmd = &cobra.Command{
	Use:           "mock",
	Short:         "Start the mock server",
	Long:          `Start an HTTP server that mocks endpoints defined in OpenAPI schema(s).`,
	RunE:          runMock,
	SilenceErrors: true,
	SilenceUsage:  true,
}

func mockArgValidator(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return validationError("unexpected arguments for %q: %s", cmd.CommandPath(), strings.Join(args, " "))
	}
	return nil
}

func init() {
	rootCmd.AddCommand(mockCmd)
	// Set mock as default command when no subcommand given.
	rootCmd.RunE = mockCmd.RunE
	mockCmd.Args = mockArgValidator

	// Ensure errors and usage are handled by our custom logic
	mockCmd.SilenceErrors = true
	mockCmd.SilenceUsage = true

	// Define flags
	mockCmd.Flags().StringArrayVar(&config.sources, "from", []string{"src/openapi.yaml"}, "Source OpenAPI schema(s). Can be specified multiple times.")
	mockCmd.Flags().StringArrayVar(&config.prefixes, "prefix", []string{}, "URI prefix for each schema. Should be specified for each --from parameter.")
	mockCmd.Flags().IntVar(&config.port, "port", defaultPort, "Port to listen on.")
	mockCmd.Flags().IntVar(&config.delay, "delay", defaultDelay, "Delay between request and response in milliseconds.")
	mockCmd.Flags().BoolVar(&config.verbose, "verbose", false, "Enable verbose logging.")
	mockCmd.Flags().BoolVar(&config.noCORS, "nocors", false, "Disable automatic CORS compliance.")
	mockCmd.Flags().IntVar(&config.historySize, "history-size", server.DefaultHistorySize, "Maximum number of requests to keep in history.")
	mockCmd.Flags().BoolVar(&config.noControlAPI, "no-control-api", false, "Disable the management control API.")
	mockCmd.Flags().StringVar(&config.tls.cert, "tls-cert", "", "Path to the PEM TLS certificate. Requires --tls-key.")
	mockCmd.Flags().StringVar(&config.tls.key, "tls-key", "", "Path to the PEM TLS private key. Requires --tls-cert.")
	mockCmd.Flags().IntVar(&config.tls.port, "tls-port", defaultTLSPort, "Port for the additional HTTPS listener. Use 0 to bind an OS-assigned port.")
	mockCmd.Flags().String("ws-read-idle", asyncapi.DefaultWSReadIdle.String(), "Idle read deadline for raw WebSocket channels. Use 0s to disable reaping.")
	mockCmd.Flags().String("ws-read-idle-extension", "0s", "Extra grace added to the raw WebSocket idle deadline.")
	mockCmd.Flags().String("ws-ping-interval", "0s", "Server-initiated WebSocket ping interval. Use 0s to disable.")
	mockCmd.Flags().Bool("ws-write-extends-read", false, "Refresh the raw WebSocket read deadline on every server write.")

	// Bind environment variables
	viper.SetEnvPrefix("OASMOCK")
	viper.AutomaticEnv()

	// Configure config file
	viper.SetConfigName(".oasmock")
	viper.AddConfigPath(".")
	viper.AddConfigPath("$HOME")
	viper.SetConfigType("yaml")
	_ = viper.BindPFlag("port", mockCmd.Flags().Lookup("port"))
	_ = viper.BindPFlag("delay", mockCmd.Flags().Lookup("delay"))
	_ = viper.BindPFlag("verbose", mockCmd.Flags().Lookup("verbose"))
	_ = viper.BindPFlag("nocors", mockCmd.Flags().Lookup("nocors"))
	_ = viper.BindPFlag("history_size", mockCmd.Flags().Lookup("history-size"))
	_ = viper.BindPFlag("no_control_api", mockCmd.Flags().Lookup("no-control-api"))
	_ = viper.BindPFlag("tls_cert", mockCmd.Flags().Lookup("tls-cert"))
	_ = viper.BindPFlag("tls_key", mockCmd.Flags().Lookup("tls-key"))
	_ = viper.BindPFlag("tls_port", mockCmd.Flags().Lookup("tls-port"))
	_ = viper.BindPFlag("ws_read_idle", mockCmd.Flags().Lookup("ws-read-idle"))
	_ = viper.BindPFlag("ws_read_idle_extension", mockCmd.Flags().Lookup("ws-read-idle-extension"))
	_ = viper.BindPFlag("ws_ping_interval", mockCmd.Flags().Lookup("ws-ping-interval"))
	_ = viper.BindPFlag("ws_write_extends_read", mockCmd.Flags().Lookup("ws-write-extends-read"))
}

func runMock(cmd *cobra.Command, args []string) error {
	cfg, err := resolveMockConfig(cmd)
	if err != nil {
		return err
	}

	// Load OpenAPI schemas
	schemas, err := loader.LoadSchemas(cfg.sources, cfg.prefixes)
	if err != nil {
		return schemaError("failed to load schemas: %v", err)
	}

	// Create and start server
	srv, err := server.New(cfg.serverConfig(), schemas)
	if err != nil {
		return schemaError("failed to create server: %v", err)
	}

	// Bind the ports up front so the "started" logs are only emitted after
	// successful binds and carry the actual bound ports (--port 0/--tls-port 0
	// select OS-assigned ports, RS.CLI.11/RS.CLI.32/RS.CLI.36). A collision is
	// reported synchronously with exit code 4 (RS.CLI.17/RS.CLI.43).
	ln, boundPort, err := srv.Listen()
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return portError("port %d is already in use", cfg.port)
		}
		return portError("failed to listen on port %d: %v", cfg.port, err)
	}

	var tlsLn net.Listener
	var tlsBoundPort int
	if cfg.tls.enabled() {
		tlsLn, tlsBoundPort, err = srv.ListenTLS()
		if err != nil {
			_ = ln.Close()
			_ = srv.Shutdown(context.Background())
			if errors.Is(err, syscall.EADDRINUSE) {
				return portError("TLS port %d is already in use", cfg.tls.port)
			}
			if errors.Is(err, server.ErrTLSCertificate) {
				return certificateError("failed to load TLS certificate or key: %v", err)
			}
			return portError("failed to listen for TLS on port %d: %v", cfg.tls.port, err)
		}
	}

	// Serve in goroutines so we can handle signals
	serverErrChan := make(chan error, 2)
	serve := func(name string, serveFn func(net.Listener) error, listener net.Listener) {
		go func() {
			if err := serveFn(listener); err != nil && err != http.ErrServerClosed {
				slog.Error(name+" error", "err", err)
				serverErrChan <- err
			}
		}()
	}
	serve("Server", srv.Serve, ln)
	if tlsLn != nil {
		serve("TLS server", srv.ServeTLS, tlsLn)
	}

	slog.Info("Mock server started", "port", boundPort)
	if tlsLn != nil {
		slog.Info("TLS listener started", "port", tlsBoundPort)
	}
	slog.Info("Press Ctrl+C to stop")

	// Set up signal handling for graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	// Wait for either signal or server error
	select {
	case sig := <-sigChan:
		slog.Info("Received signal, shutting down gracefully", "signal", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			slog.Error("Graceful shutdown failed", "err", err)
			return fmt.Errorf("shutdown failed: %w", err)
		}
		slog.Info("Server stopped gracefully")
		return nil
	case err := <-serverErrChan:
		return fmt.Errorf("server error: %w", err)
	}
}

// serverConfig converts the resolved CLI configuration into the server config.
func (c mockConfig) serverConfig() server.Config {
	var tlsConfig *server.TLSConfig
	if c.tls.enabled() {
		tlsConfig = &server.TLSConfig{
			CertFile: c.tls.cert,
			KeyFile:  c.tls.key,
			Port:     c.tls.port,
		}
	}
	return server.Config{
		Port:             c.port,
		Delay:            time.Duration(c.delay) * time.Millisecond,
		Verbose:          c.verbose,
		EnableCORS:       !c.noCORS,
		HistorySize:      c.historySize,
		EnableControlAPI: !c.noControlAPI,
		TLS:              tlsConfig,
		WSKeepalive:      c.wsKeepalive,
	}
}

// resolveWSKeepaliveOptions parses the raw WebSocket keepalive options from
// Viper. Durations must be Go duration strings and non-negative; invalid values
// are reported as startup (validation) errors.
func resolveWSKeepaliveOptions() (*asyncapi.WSKeepalive, error) {
	idle, err := parseDurationOption("ws_read_idle", asyncapi.DefaultWSReadIdle)
	if err != nil {
		return nil, err
	}
	extension, err := parseDurationOption("ws_read_idle_extension", 0)
	if err != nil {
		return nil, err
	}
	ping, err := parseDurationOption("ws_ping_interval", 0)
	if err != nil {
		return nil, err
	}
	writeExtends, err := parseBoolOption("ws_write_extends_read", false)
	if err != nil {
		return nil, err
	}
	return &asyncapi.WSKeepalive{
		ReadIdle:          &idle,
		ReadIdleExtension: &extension,
		PingInterval:      &ping,
		WriteExtendsRead:  &writeExtends,
	}, nil
}

// parseDurationOption parses a duration option from Viper. A bare number
// (e.g. "90") is rejected because it has no unit; only Go duration strings
// (e.g. "90s", "5m") are accepted.
func parseDurationOption(key string, def time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(viper.GetString(key))
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, validationError("%s must be a duration such as 90s or 5m", key)
	}
	if d < 0 {
		return 0, validationError("%s must not be negative", key)
	}
	return d, nil
}

// parseBoolOption parses a boolean option from Viper across sources (a bound
// flag yields a bool, the environment yields a string).
func parseBoolOption(key string, def bool) (bool, error) {
	switch v := viper.Get(key).(type) {
	case nil:
		return def, nil
	case bool:
		return v, nil
	case string:
		if strings.TrimSpace(v) == "" {
			return def, nil
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			return false, validationError("%s must be a boolean", key)
		}
		return b, nil
	default:
		return false, validationError("%s must be a boolean", key)
	}
}

// resolveMockConfig reads the config file, environment and flags into a single
// resolved mockConfig and configures logging. Sources/prefixes resolve from
// flags or the config file's schemas list; scalar options resolve through viper
// (flag > env > config file). Validation covers the flag combinations with no
// server-side equivalent.
func resolveMockConfig(cmd *cobra.Command) (mockConfig, error) {
	// Read config file (if present)
	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			// Config file exists but is malformed - log warning
			slog.Warn("Failed to read config file", "err", err)
		}
		// Config file not found is not an error
	}

	// Parse schema configuration from YAML (if present)
	if err := parseSchemaConfig(cmd); err != nil {
		return mockConfig{}, err
	}

	wsKeepalive, err := resolveWSKeepaliveOptions()
	if err != nil {
		return mockConfig{}, err
	}

	cfg := mockConfig{
		sources:      config.sources,
		prefixes:     config.prefixes,
		port:         viper.GetInt("port"),
		delay:        viper.GetInt("delay"),
		verbose:      viper.GetBool("verbose"),
		noCORS:       viper.GetBool("nocors"),
		historySize:  viper.GetInt("history_size"),
		noControlAPI: viper.GetBool("no_control_api"),
		tls:          resolveTLSOptions(cmd),
		wsKeepalive:  wsKeepalive,
	}

	// Configure structured logging from the single resolved verbosity value.
	level := slog.LevelInfo
	if cfg.verbose {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	if err := validateMockConfig(cfg); err != nil {
		return mockConfig{}, err
	}
	return cfg, nil
}

// validateMockConfig validates flag combinations and option ranges.
func validateMockConfig(cfg mockConfig) error {
	if len(cfg.sources) != len(cfg.prefixes) && len(cfg.prefixes) != 0 {
		return validationError("number of --prefix flags must match number of --from flags, or no --prefix flags provided")
	}
	// port 0 selects an OS-assigned (ephemeral) port (RS.CLI.32).
	if err := validatePort(cfg.port); err != nil {
		return err
	}
	if cfg.delay < 0 {
		return validationError("delay cannot be negative")
	}
	if cfg.historySize < 0 {
		return validationError("history size cannot be negative")
	}
	if err := validateTLSOptions(cfg.tls, cfg.port); err != nil {
		return err
	}
	return nil
}
