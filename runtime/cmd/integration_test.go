package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/falcon-autotuning/instrument-server/runtime/internal/config"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/devicestate"
	measure "github.com/falcon-autotuning/instrument-server/runtime/internal/handlers/measure"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/instrumentserver"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/logging"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/settingrouter"
)

type DependencySpy struct {
	natsConfig config.NatsConfig

	measurementBaseDir string
	measurementDBPath  string

	loggerOutputPath string

	handlerStarted bool
	statusStarted  bool

	callOrder []string
}

type fakeConfigProvider struct{}

func (fakeConfigProvider) LoadConfig(
	path string,
) (*config.HubConfig, error) {
	return nil, nil
}

func (fakeConfigProvider) Validate(
	cfg *config.HubConfig,
) error {
	return nil
}

func (fakeConfigProvider) LoadDeviceConfig(
	path string,
) (string, error) {
	return "{}", nil
}

func (fakeConfigProvider) NewConnectedPorts(
	[]config.InstrumentConfig,
	config.WireMap,
) (*config.ConnectedPorts, error) {
	return &config.ConnectedPorts{}, nil
}

func TestRuntime_PassesCorrectMeasurementPaths(t *testing.T) {
	spy := &DependencySpy{}

	cfg := &config.HubConfig{
		QuantumDotConfig: "tmp/config.yaml",
		Database: config.DatabaseConfig{
			LocalDatabase: "/tmp/measurements",
			OwnerName:     "Bob",
		},
		RuntimePaths: config.RuntimePaths{
			DataCache: "/tmp/cache",
		},
		InstrumentServer: config.InstrumentServerConfig{
			AutoStart: true,
		},
	}

	deps := RuntimeDependencies{
		newNATSManager: func(conf *config.NatsConfig) (NATSManager, error) {
			return &FakeNATSManager{}, nil
		},

		newLogger: func(
			string,
		) (*logging.Logger, error) {
			return logging.NewLogger(t.TempDir())
		},

		configProvider: fakeConfigProvider{},

		newHandlerManager: func(
			deviceConfigJSON string,
			wiremap config.WireMap,
			ports *config.ConnectedPorts,
			measurementScriptsPath string,
			logger *logging.Logger,
			nc *nats.Conn,
			dispatcher measure.MeasurementClient,
			instrumentMetadata map[settingrouter.InstrumentName]settingrouter.InstrumentMetadata,
		) HandlerManager {
			spy.measurementBaseDir = measurementScriptsPath

			return &FakeHandlerManager{}
		},
	}

	_, _ = deps.NewRuntime(cfg)

	assert.Equal(
		t,
		cfg.UserMeasurementLuasDir,
		spy.measurementBaseDir,
	)
}

func TestRuntime_PassesCorrectNATSURL(t *testing.T) {
	spy := &DependencySpy{}

	cfg := &config.HubConfig{
		Nats: config.NatsConfig{
			Host: "127.0.0.1",
			Port: 4222,
		},

		InstrumentServer: config.InstrumentServerConfig{
			AutoStart: true,
		},
	}

	deps := RuntimeDependencies{
		newNATSManager: func(
			conf *config.NatsConfig,
		) (NATSManager, error) {
			spy.natsConfig = *conf

			return nil, fmt.Errorf("stop here")
		},
	}

	_, _ = deps.NewRuntime(cfg)

	assert.Equal(
		t,
		"127.0.0.1",
		spy.natsConfig.Host,
	)
}

func TestRuntime_PassesCorrectLoggerPath(t *testing.T) {
	spy := &DependencySpy{}

	cfg := &config.HubConfig{
		RuntimePaths: config.RuntimePaths{
			Logs: "/tmp/log",
		},

		InstrumentServer: config.InstrumentServerConfig{
			AutoStart: true,
		},
	}

	deps := RuntimeDependencies{
		newNATSManager: func(
			*config.NatsConfig,
		) (NATSManager, error) {
			return &FakeNATSManager{}, nil
		},

		newLogger: func(
			outputPath string,
		) (*logging.Logger, error) {
			spy.loggerOutputPath = outputPath

			return nil, fmt.Errorf("stop here")
		},
	}

	_, _ = deps.NewRuntime(cfg)

	assert.Equal(
		t,
		"/tmp/log",
		spy.loggerOutputPath,
	)
}

type validationFailureProvider struct{}

func (validationFailureProvider) LoadConfig(
	path string,
) (*config.HubConfig, error) {
	return &config.HubConfig{}, nil
}

func (validationFailureProvider) Validate(
	*config.HubConfig,
) error {
	return fmt.Errorf(
		"at least one instrument is required",
	)
}

func (validationFailureProvider) LoadDeviceConfig(
	string,
) (string, error) {
	return "{}", nil
}

func (validationFailureProvider) NewConnectedPorts(
	[]config.InstrumentConfig,
	config.WireMap,
) (*config.ConnectedPorts, error) {
	return &config.ConnectedPorts{}, nil
}

func TestNewRunHub_ValidationFailure(t *testing.T) {
	cfgFile := filepath.Join(
		t.TempDir(),
		"config.yaml",
	)

	err := os.WriteFile(
		cfgFile,
		[]byte(`
instrument-server:
  instruments: []
`),
		0o644,
	)
	require.NoError(t, err)

	cli := &CLIOptions{
		Config: cfgFile,
	}

	run := NewRunHub(
		RuntimeDependencies{
			configProvider: validationFailureProvider{},
		},
		cli,
	)

	err = run(nil, nil)

	require.Error(t, err)

	assert.Contains(
		t,
		err.Error(),
		"at least one instrument",
	)
}

type passingConfigProvider struct {
	cfg *config.HubConfig
}

func (p passingConfigProvider) LoadConfig(
	path string,
) (*config.HubConfig, error) {
	return p.cfg, nil
}

func (passingConfigProvider) Validate(
	*config.HubConfig,
) error {
	return nil
}

func (passingConfigProvider) LoadDeviceConfig(
	string,
) (string, error) {
	return "{}", nil
}

func (passingConfigProvider) NewConnectedPorts(
	[]config.InstrumentConfig,
	config.WireMap,
) (*config.ConnectedPorts, error) {
	return &config.ConnectedPorts{}, nil
}

func TestNewRunHub_CheckEnvironmentFailure(
	t *testing.T,
) {
	t.Setenv("PATH", "")

	cli := &CLIOptions{
		Config: "ignored.yaml",
	}

	run := NewRunHub(
		RuntimeDependencies{
			configProvider: passingConfigProvider{
				cfg: &config.HubConfig{
					WorkingDirectory: t.TempDir(),
					InstrumentServer: config.InstrumentServerConfig{
						AutoStart: true,
					},
				},
			},
		},
		cli,
	)

	err := run(nil, nil)

	require.Error(t, err)

	assert.Contains(
		t,
		err.Error(),
		"instrument-script-server binary not found",
	)
}

func TestRunServer(t *testing.T) {
	r := Runtime{
		cfg: &config.HubConfig{},
		natsManager: &FakeNATSManager{
			conn: &nats.Conn{},
		},
	}

	go func() {
		time.Sleep(100 * time.Millisecond)

		_ = syscall.Kill(
			os.Getpid(),
			syscall.SIGTERM,
		)
	}()

	err := r.runServer()

	require.NoError(t, err)
}

type RuntimeCallTracker struct {
	callOrder []string

	handler *FakeHandlerManager
}

func TestNewRuntime_HappyPath(t *testing.T) {
	devicestate.Close()
	t.Cleanup(devicestate.Close)
	tracker := []string{}

	handler := &FakeHandlerManager{}

	cfg := &config.HubConfig{
		Nats: config.NatsConfig{
			Host: "127.0.0.1",
			Port: 4222,
		},

		Database: config.DatabaseConfig{
			LocalDatabase: t.TempDir(),
			OwnerName:     "Bob",
		},

		RuntimePaths: config.RuntimePaths{
			Logs:      t.TempDir(),
			DataCache: t.TempDir(),
		},

		InstrumentServer: config.InstrumentServerConfig{
			AutoStart: true,
		},
	}

	deps := RuntimeDependencies{
		newNATSManager: func(
			conf *config.NatsConfig,
		) (NATSManager, error) {
			tracker = append(tracker, "nats")
			return &FakeNATSManager{}, nil
		},

		newLogger: func(
			path string,
		) (*logging.Logger, error) {
			tracker = append(tracker, "logger")

			return logging.NewLogger(
				t.TempDir(),
			)
		},

		configProvider: fakeConfigProvider{},

		newHandlerManager: func(
			deviceConfigJSON string,
			wiremap config.WireMap,
			ports *config.ConnectedPorts,
			measurementScriptsPath string,
			logger *logging.Logger,
			nc *nats.Conn,
			dispatcher measure.MeasurementClient,
			instrumentMetadata map[settingrouter.InstrumentName]settingrouter.InstrumentMetadata,
		) HandlerManager {
			tracker = append(tracker, "handlers")

			return handler
		},
	}

	runtime, err := deps.NewRuntime(cfg)

	require.NoError(t, err)
	require.NotNil(t, runtime)

	assert.True(t, handler.coreStarted)
	assert.True(t, handler.statusStarted)

	assert.Equal(
		t,
		[]string{
			"nats",
			"logger",
			"handlers",
		},
		tracker,
	)

	runtime.Close()
}

func TestNewRuntime_AttachedDaemon_StartsMissingInstrument(
	t *testing.T,
) {
	devicestate.Close()
	t.Cleanup(devicestate.Close)
	client := &FakeISSClient{
		// ISS daemon already exists.
		status: true,

		// No instruments currently running.
		instrumentStatuses: map[string]*instrumentserver.InstrumentStats{},
	}

	handler := &FakeHandlerManager{}

	cfg := &config.HubConfig{
		RuntimePaths: config.RuntimePaths{
			Logs:      t.TempDir(),
			DataCache: t.TempDir(),
		},

		InstrumentServer: config.InstrumentServerConfig{
			AutoStart: false,

			Instruments: []config.InstrumentConfig{
				{
					ConfigPath: "dmm",
					PluginPath: "dmm.so",
					ConfigFile: &config.InstrumentConfigFile{
						Name: "dmm",
					},
				},
			},
		},
	}

	deps := RuntimeDependencies{
		newISSClient: func(
			host string,
			port int,
			binary string,
		) ISSClient {
			return client
		},

		newNATSManager: func(
			*config.NatsConfig,
		) (NATSManager, error) {
			return &FakeNATSManager{}, nil
		},

		newLogger: func(
			string,
		) (*logging.Logger, error) {
			return logging.NewLogger(
				t.TempDir(),
			)
		},

		configProvider: fakeConfigProvider{},

		newHandlerManager: func(
			deviceConfigJSON string,
			wiremap config.WireMap,
			ports *config.ConnectedPorts,
			measurementScriptsPath string,
			logger *logging.Logger,
			nc *nats.Conn,
			dispatcher measure.MeasurementClient,
			instrumentMetadata map[settingrouter.InstrumentName]settingrouter.InstrumentMetadata,
		) HandlerManager {
			return handler
		},
	}

	runtime, err := deps.NewRuntime(cfg)

	require.NoError(t, err)
	require.NotNil(t, runtime)

	assert.False(t, runtime.ownsISS)

	assert.Equal(
		t,
		[]string{
			"dmm:dmm.so",
		},
		client.started,
	)

	assert.True(t, handler.coreStarted)
	assert.True(t, handler.statusStarted)

	runtime.Close()
}

func TestNewRuntime_AttachedDaemon_DoesNotRestartRunningInstrument(
	t *testing.T,
) {
	devicestate.Close()
	t.Cleanup(devicestate.Close)
	client := &FakeISSClient{
		// Existing ISS daemon is already alive.
		status: true,

		// Instrument is already running.
		instrumentStatuses: map[string]*instrumentserver.InstrumentStats{
			"dmm": {},
		},
	}

	handler := &FakeHandlerManager{}

	cfg := &config.HubConfig{
		RuntimePaths: config.RuntimePaths{
			Logs:      t.TempDir(),
			DataCache: t.TempDir(),
		},

		InstrumentServer: config.InstrumentServerConfig{
			AutoStart: false,

			Instruments: []config.InstrumentConfig{
				{
					ConfigPath: "dmm",
					PluginPath: "dmm.so",
					ConfigFile: &config.InstrumentConfigFile{
						Name: "dmm",
					},
				},
			},
		},
	}

	deps := RuntimeDependencies{
		newISSClient: func(
			host string,
			port int,
			binary string,
		) ISSClient {
			return client
		},

		newNATSManager: func(
			*config.NatsConfig,
		) (NATSManager, error) {
			return &FakeNATSManager{}, nil
		},

		newLogger: func(
			string,
		) (*logging.Logger, error) {
			return logging.NewLogger(
				t.TempDir(),
			)
		},

		configProvider: fakeConfigProvider{},

		newHandlerManager: func(
			deviceConfigJSON string,
			wiremap config.WireMap,
			ports *config.ConnectedPorts,
			measurementScriptsPath string,
			logger *logging.Logger,
			nc *nats.Conn,
			dispatcher measure.MeasurementClient,
			instrumentMetadata map[settingrouter.InstrumentName]settingrouter.InstrumentMetadata,
		) HandlerManager {
			return handler
		},
	}

	runtime, err := deps.NewRuntime(cfg)

	require.NoError(t, err)
	require.NotNil(t, runtime)

	// We attached to an existing daemon.
	assert.False(t, runtime.ownsISS)

	// Instrument was already running, so no start should occur.
	assert.Empty(t, client.started)

	assert.True(t, handler.coreStarted)
	assert.True(t, handler.statusStarted)

	runtime.Close()
}
