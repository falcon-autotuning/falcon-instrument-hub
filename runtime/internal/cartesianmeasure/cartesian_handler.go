package cartesianmeasure

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"github.com/falcon-autotuning/instrument-server/runtime/internal/config"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/falconcore"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/interpreter"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/logging"
	"github.com/falcon-autotuning/instrument-server/runtime/internal/settingrouter"
)

type (
	MeasurementRequest  = interpreter.MeasurementRequest
	MeasurementResponse = interpreter.MeasurementResponse
	MeasurementRunner   = interpreter.MeasurementRunner
	MeasurementRecorder = interpreter.MeasurementRecorder
	StateUpdater        = interpreter.StateUpdater
)

type CartesianMeasurementHandler struct {
	settings SettingsReader
	logger   *logging.Logger
}

func NewCartesianMeasurementHandler(
	settings SettingsReader,
	logger *logging.Logger,
) *CartesianMeasurementHandler {
	return &CartesianMeasurementHandler{
		settings: settings,
		logger:   logger,
	}
}

func (h *CartesianMeasurementHandler) Name() string {
	return "CartCartesianMeasurementHandler"
}

func (h *CartesianMeasurementHandler) CanHandle(
	req MeasurementRequest,
	ports *config.ConnectedPorts,
	scriptDir string,
) (bool, error) {
	if len(req.Waveforms) < 1 {
		return false, nil
	}
	// check that the ports in the req	are in the ports
	for _, getter := range req.Getters {
		if !settingrouter.PortExists(getter, ports) {
			return false, nil
		}
	}
	for _, axis := range req.Waveforms[0].Space.Axes {
		for _, domain := range axis {
			if !settingrouter.PortExists(
				domain.InstrumentPort,
				ports,
			) {
				return false, nil
			}
		}
	}
	return true, nil
}

type DeviceStateReader interface {
	ReadSourceVoltages(
		ports *config.ConnectedPorts,
	) (
		map[falconcore.InstrumentPort]falconcore.Quantity,
		error,
	)
}

type ScriptDefinition struct {
	Name           string
	Dimensionality Dimensionality
}

var scriptDefinitions = []ScriptDefinition{
	{
		Name:           "measure_get_set",
		Dimensionality: Dim0,
	},
	{
		Name:           "measure_1D_buffered",
		Dimensionality: Dim1,
	},
	{
		Name:           "measure_2D_buffered",
		Dimensionality: Dim2,
	},
}

func averageData(
	data []float64,
	points int,
) ([]float64, error) {
	if points <= 0 {
		return nil, fmt.Errorf(
			"invalid averaging count %d",
			points,
		)
	}

	if len(data)%points != 0 {
		return nil, fmt.Errorf(
			"sample count %d is not divisible by averaging count %d",
			len(data),
			points,
		)
	}

	out := make(
		[]float64,
		0,
		len(data)/points,
	)

	for i := 0; i < len(data); i += points {
		var sum float64

		for j := range points {
			sum += data[i+j]
		}

		out = append(
			out,
			sum/float64(points),
		)
	}

	return out, nil
}

type NumberOfPoints map[Target]int

func NewNumberOfPoints(set []Target) NumberOfPoints {
	out := make(map[Target]int, len(set))
	for _, target := range set {
		out[target] = 0
	}
	return out
}

func (h *CartesianMeasurementHandler) Handle(
	req MeasurementRequest,
	dispatcher MeasurementRunner,
	ports *config.ConnectedPorts,
	tracker StateUpdater,
	recorder MeasurementRecorder,
) (MeasurementResponse, error) {
	var availableDimensions []Dimensionality
	for _, script := range scriptDefinitions {
		scriptPath := filepath.Join(
			dispatcher.ScriptsPath(),
			script.Name+".lua",
		)

		if _, err := os.Stat(scriptPath); err == nil {
			availableDimensions = append(
				availableDimensions,
				script.Dimensionality,
			)
		}
	}
	var err error
	var executor Executor
	executor, err = BuildMeasurementRegistry(
		availableDimensions,
		dispatcher,
	)
	if err != nil {
		return MeasurementResponse{}, fmt.Errorf(
			"build measurement registry: %w",
			err,
		)
	}
	_, err = req.Waveforms[0].Space.Space.Compile() // Necesary to compile the waveform once
	if err != nil {
		return MeasurementResponse{}, fmt.Errorf(
			"compilation failed: %w",
			err,
		)
	}
	plan, err := BuildPlan(req, ports, availableDimensions)
	if err != nil {
		return MeasurementResponse{}, err
	}

	getters, getterPorts, err := buildGetters(
		req.Getters,
		ports,
	)
	numberOfPoints := NewNumberOfPoints(getters)
	onlyDim0 := len(availableDimensions) > 0
	for _, dim := range availableDimensions {
		if dim != Dim0 {
			onlyDim0 = false
			break
		}
	}

	if !onlyDim0 {
		numberOfPoints, err = h.readNumberOfPoints(
			getters,
			getterPorts,
			ports,
		)
		if err != nil {
			return MeasurementResponse{}, err
		}
	}
	if err != nil {
		return MeasurementResponse{}, err
	}
	var output PrimitiveMeasurementOutput
	output, err = plan.Execute(
		executor, numberOfPoints,
	)
	if err != nil {
		return MeasurementResponse{}, err
	}
	var voltages map[falconcore.InstrumentPort]falconcore.Quantity
	voltages, err = h.readSourceVoltages(ports)
	_ = voltages
	if err != nil {
		return MeasurementResponse{}, err
	}
	for port, value := range voltages {
		if err := tracker.UpdatePort(port.PseudoName.Name, value); err != nil {
			return MeasurementResponse{}, fmt.Errorf(
				"update device state for %q: %w", port.PseudoName.Name, err,
			)
		}
	}

	for target, rawdata := range output.Getters {
		if numberOfPoints[target] == 0 {
			h.logger.Warn(
				h.Name(),
				"The numberOfPoints was not set and thus no averaging occured",
			)
		} else {
			// NOTE: This averaging is currently ignoring the
			// PortTransform which allows for proper averaging
			// specification via analytic functions
			averaged, err := averageData(
				rawdata,
				numberOfPoints[target],
			)
			if err != nil {
				return MeasurementResponse{}, fmt.Errorf(
					"failed to average getter %q: %w",
					getterPorts[target].DefaultName,
					err,
				)
			}

			output.Getters[target] = averaged
		}
	}

	// generate MeasurementID
	id := uuid.NewString()
	insertEntry, err := h.BuildInsertEntry(
		&req,
		ports,
		plan.Shape(),
		id,
	)
	if err != nil {
		h.logger.Error(
			h.Name(),
			fmt.Sprintf(
				"[MEASUREMENT %s] BuildInsertEntry FAILED: %v",
				id,
				err,
			),
		)

		return MeasurementResponse{}, fmt.Errorf(
			"build insert entry: %w",
			err,
		)
	}
	databaseEntry, err := h.BuildDatabaseEntry(
		&req,
		output,
		plan.Shape(),
		ports,
		voltages,
		id,
	)
	if err != nil {
		h.logger.Error(
			h.Name(),
			fmt.Sprintf(
				"[MEASUREMENT %s] BuildDatabaseEntry FAILED: %v",
				id,
				err,
			),
		)

		return MeasurementResponse{}, fmt.Errorf(
			"build database entry: %w",
			err,
		)
	}

	if err := recorder.Insert(insertEntry, databaseEntry); err != nil {
		h.logger.Error(
			h.Name(),
			fmt.Sprintf(
				"[MEASUREMENT %s] DATABASE INSERT FAILED: %v",
				id,
				err,
			),
		)

		return MeasurementResponse{}, fmt.Errorf(
			"insert measurement %s: %w",
			id,
			err,
		)
	}

	h.logger.Warn(
		h.Name(),
		fmt.Sprintf(
			"[MEASUREMENT %s] recorder.Insert() returned successfully",
			id,
		),
	)

	return BuildMeasurementResponse(databaseEntry.Ranges, id), nil
}
