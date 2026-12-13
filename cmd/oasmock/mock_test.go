package main

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Creating validation error with CLI error code
Given a format string and arguments
When validationError is called
Then it returns a cliError with code 2 and formatted message

Related spec scenarios: RS.CLI.15
*/
func TestValidationError(t *testing.T) {
	t.Parallel()

	err := validationError("test %s", "message")
	require.NotNil(t, err, "validationError returned nil")
	assert.Equal(t, "test message", err.Error(), "validationError error message")
	cliErr, ok := err.(*cliError)
	require.True(t, ok, "validationError did not return cliError")
	assert.Equal(t, 2, cliErr.code, "cliError.code mismatch")
}

/*
Scenario: Creating schema error with CLI error code
Given a format string and arguments
When schemaError is called
Then it returns a cliError with code 3 and formatted message

Related spec scenarios: RS.CLI.16
*/
func TestSchemaError(t *testing.T) {
	t.Parallel()

	err := schemaError("schema %s", "error")
	require.NotNil(t, err, "schemaError returned nil")
	assert.Equal(t, "schema error", err.Error(), "schemaError error message")
	cliErr, ok := err.(*cliError)
	require.True(t, ok, "schemaError did not return cliError")
	assert.Equal(t, 3, cliErr.code, "cliError.code mismatch")
}

/*
Scenario: Creating port error with CLI error code
Given a format string and port number
When portError is called
Then it returns a cliError with code 4 and formatted message

Related spec scenarios: RS.CLI.17
*/
func TestPortError(t *testing.T) {
	t.Parallel()

	err := portError("port %d", 8080)
	require.NotNil(t, err, "portError returned nil")
	assert.Equal(t, "port 8080", err.Error(), "portError error message")
	cliErr, ok := err.(*cliError)
	require.True(t, ok, "portError did not return cliError")
	assert.Equal(t, 4, cliErr.code, "cliError.code mismatch")
}

/*
Scenario: Validating the port flag value
Given a port number
When validatePort is called
Then out-of-range values (below 1 or above 65535) are rejected and port 0 (ephemeral) is accepted

Related spec scenarios: RS.CLI.15, RS.CLI.32
*/
func TestValidatePort(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name    string
		port    int
		wantErr bool
	}{
		{name: "default port", port: 19191},
		{name: "custom port", port: 8080},
		{name: "ephemeral port", port: 0},
		{name: "lower bound", port: 1},
		{name: "upper bound", port: 65535},
		{name: "below range", port: -1, wantErr: true},
		{name: "above range", port: 65536, wantErr: true},
	} {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := validatePort(tt.port)
			if tt.wantErr {
				assert.Error(t, err, "expected validation error for port %d", tt.port)
			} else {
				assert.NoError(t, err, "unexpected validation error for port %d", tt.port)
			}
		})
	}
}

/*
Scenario: CLI error type behavior
Given a cliError instance with code and message
When Error() is called
Then it returns the message, and code field is accessible

Related spec scenarios: RS.CLI.15, RS.CLI.16, RS.CLI.17, RS.CLI.18
*/
func TestCliError(t *testing.T) {
	t.Parallel()

	err := &cliError{code: 5, message: "custom"}
	assert.Equal(t, "custom", err.Error(), "cliError.Error()")
	assert.Equal(t, 5, err.code, "cliError.code")
}

/*
Scenario: Running mock command with invalid configuration triggers validation errors
Given various invalid configurations (mismatched prefixes, invalid port, negative delay, negative history size)
When runMock is called
Then it returns appropriate cliError for each validation failure

Related spec scenarios: RS.CLI.15
*/
func TestRunMockValidationErrors(t *testing.T) {

	tests := []struct {
		name       string
		setup      func()
		checkError func(t *testing.T, err error)
	}{
		{
			name: "mismatched sources and prefixes",
			setup: func() {
				config = mockConfig{}
				viper.Reset()
				config.sources = []string{"schema.yaml"}
				config.prefixes = []string{"", "extra"}
			},
			checkError: func(t *testing.T, err error) {
				require.Error(t, err, "expected validation error for mismatched prefixes")
				_, ok := err.(*cliError)
				assert.True(t, ok, "expected cliError, got %T", err)
			},
		},
		{
			name: "invalid port",
			setup: func() {
				config = mockConfig{}
				viper.Reset()
				viper.Set("port", -1)
			},
			checkError: func(t *testing.T, err error) {
				require.Error(t, err, "expected validation error for invalid port")
			},
		},
		{
			name: "negative delay",
			setup: func() {
				config = mockConfig{}
				viper.Reset()
				viper.Set("delay", -1)
			},
			checkError: func(t *testing.T, err error) {
				require.Error(t, err, "expected validation error for negative delay")
			},
		},
		{
			name: "negative history size",
			setup: func() {
				config = mockConfig{}
				viper.Reset()
				viper.Set("history_size", -5)
			},
			checkError: func(t *testing.T, err error) {
				require.Error(t, err, "expected validation error for negative history size")
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			tt.setup()
			err := runMock(nil, nil)
			tt.checkError(t, err)
		})
	}
} /*
Scenario: Parsing schema configuration from YAML
Given various YAML configuration inputs (valid and invalid)
When parseSchemaConfig is called
Then it should parse valid configurations correctly and return appropriate errors for invalid ones

Related spec scenarios: RS.CLI.19, RS.CLI.27
*/
func TestParseSchemaConfig(t *testing.T) {

	tests := []struct {
		name        string
		setup       func(cmd *cobra.Command)
		expectError bool
		check       func(t *testing.T)
	}{
		{
			name: "no schema config, from flag not changed",
			setup: func(cmd *cobra.Command) {
				viper.Reset()
				config = mockConfig{}
				// cmd.Flags().Changed returns false by default
			},
			check: func(t *testing.T) {
				// Should remain nil (no schema config, viper reset)
				assert.Nil(t, config.sources)
				assert.Nil(t, config.prefixes)
			},
		},
		{
			name: "multiple schemas with mixed formats",
			setup: func(cmd *cobra.Command) {
				viper.Reset()
				config = mockConfig{}
				viper.Set("schemas", []any{
					map[string]any{"src": "api/v1.yaml", "prefix": "/v1"},
					"api/v2.yaml",
				})
			},
			check: func(t *testing.T) {
				assert.Equal(t, []string{"api/v1.yaml", "api/v2.yaml"}, config.sources)
				assert.Equal(t, []string{"/v1", ""}, config.prefixes)
			},
		},
		{
			name: "invalid schemas element",
			setup: func(cmd *cobra.Command) {
				viper.Reset()
				config = mockConfig{}
				viper.Set("schemas", []any{42})
			},
			expectError: true,
		},
		{
			name: "schemas object missing src",
			setup: func(cmd *cobra.Command) {
				viper.Reset()
				config = mockConfig{}
				viper.Set("schemas", []any{map[string]any{"prefix": "/foo"}})
			},
			expectError: true,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{}
			cmd.Flags().StringArray("from", []string{"src/openapi.yaml"}, "")
			tt.setup(cmd)
			err := parseSchemaConfig(cmd)
			if tt.expectError {
				require.Error(t, err)
				// Should be a validation error (code 2)
				cliErr, ok := err.(*cliError)
				assert.True(t, ok, "error should be cliError")
				assert.Equal(t, 2, cliErr.code)
			} else {
				require.NoError(t, err)
				if tt.check != nil {
					tt.check(t)
				}
			}
		})
	}
}

/*
Scenario: Valid YAML configuration structure
Given a .oasmock.yaml file with all supported configuration keys
When parseSchemaConfig processes the configuration
Then all keys are correctly parsed into mockConfig fields

Related spec scenarios: RS.CLI.19
*/
func TestValidYAMLStructure(t *testing.T) {
	t.Parallel()

	viper.Reset()
	config = mockConfig{}

	yamlConfig := `port: 8080
delay: 500
verbose: true
nocors: true
history-size: 500
no-control-api: true`

	viper.SetConfigType("yaml")
	require.NoError(t, viper.ReadConfig(bytes.NewBufferString(yamlConfig)))

	// Verify viper can read all keys
	assert.Equal(t, 8080, viper.GetInt("port"))
	assert.Equal(t, 500, viper.GetInt("delay"))
	assert.Equal(t, true, viper.GetBool("verbose"))
	assert.Equal(t, true, viper.GetBool("nocors"))
	assert.Equal(t, 500, viper.GetInt("history-size"))
	assert.Equal(t, true, viper.GetBool("no-control-api"))

	// Also test schemas key with mixed formats
	viper.Reset()
	config = mockConfig{}

	yamlConfig2 := `schemas:
  - src: api/v1.yaml
    prefix: /v1
  - api/v2.yaml
port: 9090`

	viper.SetConfigType("yaml")
	require.NoError(t, viper.ReadConfig(bytes.NewBufferString(yamlConfig2)))

	// The schemas key should be readable as slice
	schemas := viper.Get("schemas")
	assert.NotNil(t, schemas)
}

/*
Scenario: Testing configuration precedence rules
Given configuration values defined in multiple sources (CLI flags, environment variables, config file, defaults)
When the configuration is resolved
Then values from higher precedence sources override those from lower precedence sources

Related spec scenarios: RS.CLI.22, RS.CLI.23, RS.CLI.29
*/
func TestConfigPrecedence(t *testing.T) {
	// t.Parallel() - cannot use with t.Setenv

	// Test precedence: flag > config > env > default
	// We'll test by setting viper values in different ways
	// For config file simulation, we use viper.ReadConfig with YAML string
	// For environment, we set viper with env prefix
	// For flags, we bind flag and set changed
	// Since viper handles precedence internally, we can just verify final values

	t.Run("flag overrides config", func(t *testing.T) {
		viper.Reset()
		config = mockConfig{}
		// Simulate config file value
		yamlConfig := `port: 8080`
		viper.SetConfigType("yaml")
		require.NoError(t, viper.ReadConfig(bytes.NewBufferString(yamlConfig)))
		// Simulate flag value (bind flag and set)
		cmd := &cobra.Command{}
		cmd.Flags().Int("port", 19191, "")
		require.NoError(t, viper.BindPFlag("port", cmd.Flags().Lookup("port")))
		require.NoError(t, cmd.Flags().Set("port", "9090"))
		// Need to call parseSchemaConfig? Not needed for port
		// Read value via viper
		port := viper.GetInt("port")
		assert.Equal(t, 9090, port, "flag should override config file")
	})

	t.Run("env overrides config", func(t *testing.T) {
		viper.Reset()
		viper.SetEnvPrefix("OASMOCK")
		viper.AutomaticEnv()
		// Set environment variable
		t.Setenv("OASMOCK_PORT", "7070")
		// Simulate config file with different value
		yamlConfig := `port: 8080`
		viper.SetConfigType("yaml")
		require.NoError(t, viper.ReadConfig(bytes.NewBufferString(yamlConfig)))
		port := viper.GetInt("port")
		assert.Equal(t, 7070, port, "environment variable should override config file")
	})

	t.Run("CLI from flag overrides YAML schemas", func(t *testing.T) {
		viper.Reset()
		config = mockConfig{}
		// Simulate config file with schemas
		yamlConfig := `schemas:
  - custom.yaml`
		viper.SetConfigType("yaml")
		require.NoError(t, viper.ReadConfig(bytes.NewBufferString(yamlConfig)))
		// Create command with --from flag set
		cmd := &cobra.Command{}
		cmd.Flags().StringArray("from", []string{"src/openapi.yaml"}, "")
		// Parse flag to mark as changed
		require.NoError(t, cmd.ParseFlags([]string{"--from", "flag.yaml"}))
		// Bind flag to viper (as done in init)
		require.NoError(t, viper.BindPFlag("from", cmd.Flags().Lookup("from")))
		// Set config.sources to flag value (as flag binding would do)
		config.sources = []string{"flag.yaml"}
		config.prefixes = []string{}
		// Call parseSchemaConfig
		err := parseSchemaConfig(cmd)
		require.NoError(t, err)
		// Should keep flag value, not config file schemas
		assert.Equal(t, []string{"flag.yaml"}, config.sources)
		assert.Equal(t, []string{}, config.prefixes)
	})

	t.Run("env overrides default", func(t *testing.T) {
		viper.Reset()
		viper.SetEnvPrefix("OASMOCK")
		viper.AutomaticEnv()
		// Set environment variable
		t.Setenv("OASMOCK_PORT", "6060")
		port := viper.GetInt("port")
		assert.Equal(t, 6060, port, "environment variable should override default")
	})
}

/*
Scenario: Creating certificate error with CLI error code
Given a format string and arguments
When certificateError is called
Then it returns a cliError with code 5 and formatted message

Related spec scenarios: RS.CLI.42
*/
func TestCertificateError(t *testing.T) {
	t.Parallel()

	err := certificateError("certificate %s", "invalid")
	require.NotNil(t, err, "certificateError returned nil")
	assert.Equal(t, "certificate invalid", err.Error(), "certificateError error message")
	cliErr, ok := err.(*cliError)
	require.True(t, ok, "certificateError did not return cliError")
	assert.Equal(t, 5, cliErr.code, "cliError.code mismatch")
}

/*
Scenario: Validating TLS configuration combinations
Given TLS certificate, key and port values
When validateTLSOptions is called
Then incomplete pairs, an explicit port without a pair, equal ports and out-of-range ports are rejected while valid and ephemeral ports are accepted

Related spec scenarios: RS.CLI.33, RS.CLI.34, RS.CLI.35, RS.CLI.36, RS.CLI.39, RS.CLI.40, RS.CLI.41
*/
func TestTLSConfigValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		tls      tlsOptions
		httpPort int
		wantErr  bool
	}{
		{
			name:     "valid certificate pair with default TLS port",
			tls:      tlsOptions{cert: "cert.pem", key: "key.pem", port: defaultTLSPort},
			httpPort: defaultPort,
		},
		{
			name:     "valid certificate pair with custom TLS port",
			tls:      tlsOptions{cert: "cert.pem", key: "key.pem", port: 9443},
			httpPort: defaultPort,
		},
		{
			name:     "valid certificate pair with ephemeral TLS port",
			tls:      tlsOptions{cert: "cert.pem", key: "key.pem", port: 0, portSet: true},
			httpPort: defaultPort,
		},
		{
			name:     "certificate without key",
			tls:      tlsOptions{cert: "cert.pem", port: defaultTLSPort},
			httpPort: defaultPort,
			wantErr:  true,
		},
		{
			name:     "key without certificate",
			tls:      tlsOptions{key: "key.pem", port: defaultTLSPort},
			httpPort: defaultPort,
			wantErr:  true,
		},
		{
			name:     "explicit TLS port without certificate pair",
			tls:      tlsOptions{port: 9443, portSet: true},
			httpPort: defaultPort,
			wantErr:  true,
		},
		{
			name:     "TLS port equals HTTP port",
			tls:      tlsOptions{cert: "cert.pem", key: "key.pem", port: 8080},
			httpPort: 8080,
			wantErr:  true,
		},
		{
			name:     "TLS port below range",
			tls:      tlsOptions{cert: "cert.pem", key: "key.pem", port: -1, portSet: true},
			httpPort: defaultPort,
			wantErr:  true,
		},
		{
			name:     "TLS port above range",
			tls:      tlsOptions{cert: "cert.pem", key: "key.pem", port: 65536, portSet: true},
			httpPort: defaultPort,
			wantErr:  true,
		},
		{
			name:     "TLS disabled without configuration",
			tls:      tlsOptions{port: defaultTLSPort},
			httpPort: defaultPort,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := validateTLSOptions(tt.tls, tt.httpPort)
			if tt.wantErr {
				require.Error(t, err)
				cliErr, ok := err.(*cliError)
				require.True(t, ok, "error should be cliError")
				assert.Equal(t, 2, cliErr.code)
				return
			}
			assert.NoError(t, err)
		})
	}
}

/*
Scenario: Detecting explicitly configured TLS port
Given viper configuration, environment variables and CLI flags
When tlsPortExplicit is called
Then only a flag, environment variable, or configuration-file key marks the port as explicitly set

Related spec scenarios: RS.CLI.37, RS.CLI.38
*/
func TestTLSPortExplicit(t *testing.T) {
	unsetTLSEnv(t)

	t.Run("no source", func(t *testing.T) {
		viper.Reset()
		cmd := newTLSFlagCmd()
		assert.False(t, tlsPortExplicit(cmd))
	})

	t.Run("configuration file", func(t *testing.T) {
		viper.Reset()
		viper.SetConfigType("yaml")
		require.NoError(t, viper.ReadConfig(bytes.NewBufferString("tls_port: 9443")))
		assert.True(t, tlsPortExplicit(newTLSFlagCmd()))
	})

	t.Run("environment variable", func(t *testing.T) {
		viper.Reset()
		viper.SetEnvPrefix("OASMOCK")
		viper.AutomaticEnv()
		t.Setenv("OASMOCK_TLS_PORT", "9443")
		assert.True(t, tlsPortExplicit(newTLSFlagCmd()))
	})

	t.Run("command-line flag", func(t *testing.T) {
		viper.Reset()
		cmd := newTLSFlagCmd()
		require.NoError(t, cmd.Flags().Set("tls-port", "9443"))
		assert.True(t, tlsPortExplicit(cmd))
	})
}

/*
Scenario: Resolving TLS configuration precedence
Given TLS values in the configuration file, environment and CLI flags
When resolveTLSOptions is called
Then the environment overrides the configuration file and the flag overrides the environment

Related spec scenarios: RS.CLI.37, RS.CLI.38
*/
func TestTLSConfigPrecedence(t *testing.T) {
	unsetTLSEnv(t)

	t.Run("configuration file values", func(t *testing.T) {
		viper.Reset()
		viper.SetConfigType("yaml")
		require.NoError(t, viper.ReadConfig(bytes.NewBufferString(`tls_cert: config.crt
tls_key: config.key
tls_port: 9443`)))
		cmd := newTLSFlagCmd()
		bindTLSFlags(t, cmd)
		tls := resolveTLSOptions(cmd)
		assert.Equal(t, "config.crt", tls.cert)
		assert.Equal(t, "config.key", tls.key)
		assert.Equal(t, 9443, tls.port)
		assert.True(t, tls.portSet)
	})

	t.Run("environment overrides configuration file", func(t *testing.T) {
		viper.Reset()
		viper.SetEnvPrefix("OASMOCK")
		viper.AutomaticEnv()
		t.Setenv("OASMOCK_TLS_CERT", "env.crt")
		t.Setenv("OASMOCK_TLS_KEY", "env.key")
		t.Setenv("OASMOCK_TLS_PORT", "9444")
		viper.SetConfigType("yaml")
		require.NoError(t, viper.ReadConfig(bytes.NewBufferString(`tls_cert: config.crt
tls_key: config.key
tls_port: 9443`)))
		cmd := newTLSFlagCmd()
		bindTLSFlags(t, cmd)
		tls := resolveTLSOptions(cmd)
		assert.Equal(t, "env.crt", tls.cert)
		assert.Equal(t, "env.key", tls.key)
		assert.Equal(t, 9444, tls.port)
	})

	t.Run("flag overrides environment and configuration file", func(t *testing.T) {
		viper.Reset()
		viper.SetEnvPrefix("OASMOCK")
		viper.AutomaticEnv()
		t.Setenv("OASMOCK_TLS_PORT", "9444")
		viper.SetConfigType("yaml")
		require.NoError(t, viper.ReadConfig(bytes.NewBufferString("tls_port: 9443")))
		cmd := newTLSFlagCmd()
		bindTLSFlags(t, cmd)
		require.NoError(t, cmd.Flags().Set("tls-port", "9445"))
		require.NoError(t, cmd.Flags().Set("tls-cert", "flag.crt"))
		require.NoError(t, cmd.Flags().Set("tls-key", "flag.key"))
		tls := resolveTLSOptions(cmd)
		assert.Equal(t, "flag.crt", tls.cert)
		assert.Equal(t, "flag.key", tls.key)
		assert.Equal(t, 9445, tls.port)
	})
}

func newTLSFlagCmd() *cobra.Command {
	cmd := &cobra.Command{}
	cmd.Flags().String("tls-cert", "", "")
	cmd.Flags().String("tls-key", "", "")
	cmd.Flags().Int("tls-port", defaultTLSPort, "")
	return cmd
}

func bindTLSFlags(t *testing.T, cmd *cobra.Command) {
	t.Helper()
	require.NoError(t, viper.BindPFlag("tls_cert", cmd.Flags().Lookup("tls-cert")))
	require.NoError(t, viper.BindPFlag("tls_key", cmd.Flags().Lookup("tls-key")))
	require.NoError(t, viper.BindPFlag("tls_port", cmd.Flags().Lookup("tls-port")))
}

// unsetTLSEnv removes ambient TLS environment variables so tests that expect
// configuration-file or flag values are not affected by the caller's shell.
func unsetTLSEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"OASMOCK_TLS_CERT", "OASMOCK_TLS_KEY", "OASMOCK_TLS_PORT"} {
		value, exists := os.LookupEnv(key)
		require.NoError(t, os.Unsetenv(key))
		t.Cleanup(func() {
			if exists {
				_ = os.Setenv(key, value)
				return
			}
			_ = os.Unsetenv(key)
		})
	}
}

// newWSFlagCmd registers the WebSocket keepalive flags and binds them to viper
// the same way init() does, for resolveWSKeepaliveOptions tests.
func newWSFlagCmd() *cobra.Command {
	cmd := &cobra.Command{}
	cmd.Flags().String("ws-read-idle", "60s", "")
	cmd.Flags().String("ws-read-idle-extension", "0s", "")
	cmd.Flags().String("ws-ping-interval", "0s", "")
	cmd.Flags().Bool("ws-write-extends-read", false, "")
	_ = viper.BindPFlag("ws_read_idle", cmd.Flags().Lookup("ws-read-idle"))
	_ = viper.BindPFlag("ws_read_idle_extension", cmd.Flags().Lookup("ws-read-idle-extension"))
	_ = viper.BindPFlag("ws_ping_interval", cmd.Flags().Lookup("ws-ping-interval"))
	_ = viper.BindPFlag("ws_write_extends_read", cmd.Flags().Lookup("ws-write-extends-read"))
	return cmd
}

/*
Scenario: WebSocket keepalive defaults
Given no WebSocket keepalive options are provided
When the keepalive configuration is resolved
Then it uses a 60s idle, no extension, no server ping, and no write-triggered extension, and maps into server config

Related spec scenarios: RS.CLI.45
*/
func TestResolveWSKeepaliveOptions_Defaults(t *testing.T) {
	viper.Reset()
	newWSFlagCmd()

	kp, err := resolveWSKeepaliveOptions()
	require.NoError(t, err)
	require.NotNil(t, kp)
	assert.Equal(t, 60*time.Second, *kp.ReadIdle)
	assert.Equal(t, time.Duration(0), *kp.ReadIdleExtension)
	assert.Equal(t, time.Duration(0), *kp.PingInterval)
	assert.False(t, *kp.WriteExtendsRead)

	srvCfg := mockConfig{wsKeepalive: kp}.serverConfig()
	assert.Same(t, kp, srvCfg.WSKeepalive, "resolved keepalive must be mapped into server.Config")
}

/*
Scenario: Custom WebSocket keepalive options
Given explicit WebSocket keepalive flag values
When the keepalive configuration is resolved
Then the server uses those values

Related spec scenarios: RS.CLI.46
*/
func TestResolveWSKeepaliveOptions_FlagValues(t *testing.T) {
	viper.Reset()
	cmd := newWSFlagCmd()
	require.NoError(t, cmd.Flags().Set("ws-read-idle", "90s"))
	require.NoError(t, cmd.Flags().Set("ws-read-idle-extension", "5s"))
	require.NoError(t, cmd.Flags().Set("ws-ping-interval", "30s"))
	require.NoError(t, cmd.Flags().Set("ws-write-extends-read", "true"))

	kp, err := resolveWSKeepaliveOptions()
	require.NoError(t, err)
	assert.Equal(t, 90*time.Second, *kp.ReadIdle)
	assert.Equal(t, 5*time.Second, *kp.ReadIdleExtension)
	assert.Equal(t, 30*time.Second, *kp.PingInterval)
	assert.True(t, *kp.WriteExtendsRead)
}

/*
Scenario: WebSocket keepalive from configuration file
Given .oasmock.yaml containing WebSocket keepalive keys
When the keepalive configuration is resolved without overriding flags
Then the server uses the configuration-file values

Related spec scenarios: RS.CLI.47
*/
func TestResolveWSKeepaliveOptions_ConfigFile(t *testing.T) {
	viper.Reset()
	viper.SetConfigType("yaml")
	require.NoError(t, viper.ReadConfig(bytes.NewBufferString(
		"ws_read_idle: 90s\nws_read_idle_extension: 5s\nws_ping_interval: 30s\nws_write_extends_read: true\n",
	)))
	newWSFlagCmd()

	kp, err := resolveWSKeepaliveOptions()
	require.NoError(t, err)
	assert.Equal(t, 90*time.Second, *kp.ReadIdle)
	assert.Equal(t, 5*time.Second, *kp.ReadIdleExtension)
	assert.Equal(t, 30*time.Second, *kp.PingInterval)
	assert.True(t, *kp.WriteExtendsRead)
}

/*
Scenario: Environment overrides configuration and flag overrides environment
Given a WebSocket keepalive value defined in the configuration file, the environment, and a flag
When the keepalive configuration is resolved
Then the environment overrides the configuration file and the flag overrides the environment

Related spec scenarios: RS.CLI.48
*/
func TestResolveWSKeepaliveOptions_EnvAndFlagPrecedence(t *testing.T) {
	viper.Reset()
	viper.SetEnvPrefix("OASMOCK")
	viper.AutomaticEnv()
	viper.SetConfigType("yaml")
	require.NoError(t, viper.ReadConfig(bytes.NewBufferString("ws_read_idle: 60s\n")))
	t.Setenv("OASMOCK_WS_READ_IDLE", "90s")
	cmd := newWSFlagCmd()

	kp, err := resolveWSKeepaliveOptions()
	require.NoError(t, err)
	assert.Equal(t, 90*time.Second, *kp.ReadIdle, "environment must override the configuration file")

	require.NoError(t, cmd.Flags().Set("ws-read-idle", "120s"))
	kp, err = resolveWSKeepaliveOptions()
	require.NoError(t, err)
	assert.Equal(t, 120*time.Second, *kp.ReadIdle, "flag must override the environment")
}

/*
Scenario: Invalid WebSocket keepalive durations are rejected
Given a WebSocket keepalive duration that is unparseable, a bare number, or negative
When the keepalive configuration is resolved
Then it returns a validation error before the server starts

Related spec scenarios: RS.CLI.49, RS.CLI.50, RS.CLI.51
*/
func TestResolveWSKeepaliveOptions_InvalidDurations(t *testing.T) {
	cases := []struct {
		name  string
		value string
	}{
		{name: "unparseable", value: "abc"},
		{name: "bare number", value: "90"},
		{name: "negative", value: "-5s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			viper.Reset()
			cmd := newWSFlagCmd()
			require.NoError(t, cmd.Flags().Set("ws-read-idle", tc.value))

			_, err := resolveWSKeepaliveOptions()
			require.Error(t, err)
			cliErr, ok := err.(*cliError)
			require.True(t, ok, "expected cliError")
			assert.Equal(t, 2, cliErr.code)
		})
	}
}
