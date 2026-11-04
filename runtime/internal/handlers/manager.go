package handlers

import (
	"fmt"
	"slices"

	"github.com/nats-io/nats.go"

	"github.com/falcon-autotuning/instrument-server/runtime/internal/config"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/databuffer"
	dispatcherpkg "github.com/falcon-autotuning/instrument-server/runtime/internal/dispatcher"
	deviceconfighandlers "github.com/falcon-autotuning/instrument-server/runtime/internal/handlers/device_config"
	devicestatehandlers "github.com/falcon-autotuning/instrument-server/runtime/internal/handlers/devicestate"
	measure "github.com/falcon-autotuning/instrument-server/runtime/internal/handlers/measure"
	setting "github.com/falcon-autotuning/instrument-server/runtime/internal/handlers/setting"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/handlers/settingguard"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/logging"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/settingrouter"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/settings"
)

const (
	HandlerManagerName = "HANDLER_MANAGER"
)

// handlerOperation represents a handler operation for startup or shutdown
type handlerOperation struct {
	name    string
	startOp func() error
	stopOp  func() error
}

// Manager manages all message handlers
type Manager struct {
	logger                *logging.Logger
	nc                    *nats.Conn
	deviceConfigHandler   *deviceconfighandlers.Handler
	deviceStateHandler    *devicestatehandlers.Handler
	measureCommandHandler *measure.Handler
	settingCommandHandler *setting.Handler
	statusHandler         *StatusHandler
	portRequestHandler    *PortRequestHandler
	isBusy                bool
	instrumentError       error
}

// NewManager creates a new handler manager
func NewManager(
	deviceConfigJSON string,
	wiremap config.WireMap,
	ports *config.ConnectedPorts,
	measurementScriptsPath string,
	logger *logging.Logger,
	nc *nats.Conn,
	dispatcher measure.MeasurementClient,
	instrumentMetadata map[settingrouter.InstrumentName]settingrouter.InstrumentMetadata,
) *Manager {
	manager := &Manager{
		logger: logger,
		nc:     nc,
		deviceConfigHandler: deviceconfighandlers.NewDeviceConfigHandler(
			deviceConfigJSON,
			logger,
		),
		portRequestHandler: NewPortRequestHandler(
			logger,
			ports,
		),
		statusHandler:      NewStatusHandler(logger),
		deviceStateHandler: devicestatehandlers.NewHandler(logger),
	}
	// NOTE: This settingguard is used to block writes when measurements are
	// occuring. This is to allow measurements to query settings without
	// fear of overwriting
	// If falcon became multi process this would need to change.
	// A multiprocess falcon would need to safeguard any nearby gates that
	// could affect the measurement. This would update the
	// measurementRequest to not assume all unmentioned gates are fixed. You
	// would need to mutex lock gates, and extend this settingguard to
	// operate on the individual gate basis
	guard := settingguard.Guard{}
	bufferManager := databuffer.NewDataBufferManager(
		dispatcher,
	)

	measurementDispatcher := dispatcherpkg.NewMeasurementDispatcher(
		dispatcher,
		bufferManager,
		measurementScriptsPath,
	)

	settingRouter := settingrouter.NewRouter(
		measurementDispatcher,
		ports,
		instrumentMetadata,
		&guard,
	)

	settingRouter.
		RegisterGetter(
			settings.NewMinCharacteristicGetter(),
		).
		RegisterGetter(
			settings.NewMaxCharacteristicGetter(),
		).
		RegisterGetter(
			settings.NewMeasurementCharacteristicGetter(),
		).
		RegisterSetter(
			settings.NewMeasurementCharacteristicSetter(),
		)
	manager.measureCommandHandler = measure.NewMeasureCommandHandler(
		logger,
		manager,
		measurementDispatcher,
		ports,
		&guard,
		settingRouter,
	)
	manager.settingCommandHandler = setting.NewSettingCommandHandler(
		logger,
		manager,
		settingRouter,
	)

	return manager
}

// Start initializes all handlers and their subscriptions
func (m *Manager) Start() error {
	if m.instrumentError != nil {
		return fmt.Errorf(
			"invalid instrument configuration: %w",
			m.instrumentError,
		)
	}
	m.logger.Info(HandlerManagerName, "Starting handler manager")

	// Execute each startup operation
	for _, op := range m.getHandlerOperations(true) {
		if err := op.startOp(); err != nil {
			m.logger.Error(
				HandlerManagerName,
				fmt.Sprintf("Failed to start %s", op.name),
			)
			return err
		}
	}

	m.logger.Info(HandlerManagerName, "All handlers started successfully")
	return nil
}

// StartCoreHandlers starts all handlers except status publishing. The hub uses
// this during startup so STATUS.instrument-server is only emitted after ISS
// instruments are also ready.
func (m *Manager) StartCoreHandlers() error {
	if m.instrumentError != nil {
		return fmt.Errorf(
			"invalid instrument configuration: %w",
			m.instrumentError,
		)
	}
	m.logger.Info(HandlerManagerName, "Starting core handler manager")

	for _, op := range m.getHandlerOperations(false) {
		if err := op.startOp(); err != nil {
			m.logger.Error(
				HandlerManagerName,
				fmt.Sprintf("Failed to start %s", op.name),
			)
			return err
		}
	}

	m.logger.Info(HandlerManagerName, "Core handlers started successfully")
	return nil
}

// StartStatus begins STATUS.instrument-server publication.
func (m *Manager) StartStatus() error {
	if err := m.statusHandler.Start(m.nc); err != nil {
		m.logger.Error(
			HandlerManagerName,
			"Failed to start status handler",
		)
		return err
	}
	m.logger.Info(HandlerManagerName, "All handlers started successfully")
	return nil
}

// Stop gracefully shuts down all handlers
func (m *Manager) Stop() error {
	m.logger.Info(HandlerManagerName, "Stopping handler manager")

	// Execute each shutdown operation in reverse order (continue on errors)
	ops := m.getHandlerOperations(true)
	for _, op := range slices.Backward(ops) {
		if err := op.stopOp(); err != nil {
			m.logger.Error(
				HandlerManagerName,
				fmt.Sprintf("Failed to stop %s", op.name),
			)
		}
	}

	m.logger.Info(HandlerManagerName, "Handler manager stopped")
	return nil
}

// GetDeviceConfigHandler returns the device config handler for testing purposes
func (m *Manager) GetDeviceConfigHandler() *deviceconfighandlers.Handler {
	return m.deviceConfigHandler
}

// getHandlerOperations returns the ordered list of handler operations
func (m *Manager) getHandlerOperations(includeStatus bool) []handlerOperation {
	ops := []handlerOperation{
		{
			name:    "device config handler",
			startOp: func() error { return m.deviceConfigHandler.Subscribe(m.nc) },
			stopOp:  func() error { return m.deviceConfigHandler.Unsubscribe() },
		},
		{
			name:    "device state handler",
			startOp: func() error { return m.deviceStateHandler.Subscribe(m.nc) },
			stopOp:  func() error { return m.deviceStateHandler.Unsubscribe() },
		},
		{
			name:    "measure command handler",
			startOp: func() error { return m.measureCommandHandler.Subscribe(m.nc) },
			stopOp:  func() error { return m.measureCommandHandler.Unsubscribe() },
		},
		{
			name:    "port request handler",
			startOp: func() error { return m.portRequestHandler.Subscribe(m.nc) },
			stopOp:  func() error { return m.portRequestHandler.Unsubscribe() },
		},
		{
			name:    "setting command handler",
			startOp: func() error { return m.settingCommandHandler.Subscribe(m.nc) },
			stopOp:  func() error { return m.settingCommandHandler.Unsubscribe() },
		},
	}
	if includeStatus {
		ops = append(ops, handlerOperation{
			name:    "status handler",
			startOp: func() error { return m.statusHandler.Start(m.nc) },
			stopOp:  func() error { return m.statusHandler.Stop() },
		})
	}
	return ops
}

// IsBusy checks if the system is currently busy with any operations
func (m *Manager) IsBusy() bool {
	return m.isBusy
}

// SetIsBusy sets the busy state
func (m *Manager) SetIsBusy(busy bool) {
	m.isBusy = busy
}
