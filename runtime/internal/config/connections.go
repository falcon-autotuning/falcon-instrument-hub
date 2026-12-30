package config

import (
	"fmt"
	"path/filepath"

	"github.com/falcon-autotuning/falcon-core-libs/go/falcon-core/instrument-interfaces/names/access"
	"github.com/falcon-autotuning/falcon-core-libs/go/falcon-core/instrument-interfaces/names/instrument"
	"github.com/falcon-autotuning/falcon-core-libs/go/falcon-core/instrument-interfaces/names/instrumentcharacteristic"
	"github.com/falcon-autotuning/falcon-core-libs/go/falcon-core/instrument-interfaces/names/instrumentport"
	"github.com/falcon-autotuning/falcon-core-libs/go/falcon-core/instrument-interfaces/names/porttype"
	"github.com/falcon-autotuning/falcon-core-libs/go/falcon-core/instrument-interfaces/names/scope"

	"github.com/falcon-autotuning/instrument-server/runtime/internal/falconcore"
)

// PortEntry describes a single port type defined in an instrument API.
type PortEntry struct {
	InstrumentName string
	ChannelGroup   string
	Channel        int
	InstrumentType instrument.Instrument
	Role           porttype.PortType
	Access         access.Access
	Scope          scope.Scope
	Characteristic instrumentcharacteristic.InstrumentCharacteristic
	Unit           falconcore.Unit
	Description    string
}

// IsKnob reports whether this port is an output (controllable by falcon).
func (p PortEntry) IsKnob() bool { return p.Role == porttype.PortTypeKnob }

// IsMeter reports whether this port is an input (measured by falcon).
func (p PortEntry) IsMeter() bool { return p.Role == porttype.PortTypeMeter }

// IsSetting reports whether this port is an input (measured by falcon).
func (p PortEntry) IsSetting() bool { return p.Role == porttype.PortTypeSetting }

// PortLibrary maps port names to their definitions.
type PortLibrary map[PortName]PortEntry

func addIOPort(
	library PortLibrary,
	instrumentName string,
	instrumentType instrument.Instrument,
	portName PortName,
	channelGroup string,
	channel int,
	io IoType,
	ioConfig IoConfig,
	context string,
) error {
	if channelGroup != "" {
		// Channel-group IOs use suffixes.
		if io.Suffix == "" {
			return fmt.Errorf(
				"%s has a channel IO type with no suffix",
				context,
			)
		}
	} else {
		// Global IOs use names.
		if io.Name == "" {
			return fmt.Errorf(
				"%s has a global IO type with no name",
				context,
			)
		}
	}

	role, err := ParseIORole(io.Role)
	if err != nil {
		id := io.Name
		if id == "" {
			id = io.Suffix
		}

		return fmt.Errorf("%s IO %q: %w", context, id, err)
	}

	portType, portAccess, err := portAttributesFromRole(role)
	if err != nil {
		id := io.Name
		if id == "" {
			id = io.Suffix
		}

		return fmt.Errorf("%s IO %q: %w", context, id, err)
	}
	transformedUnit := ioConfig.TransformedUnit
	if transformedUnit == "" {
		transformedUnit = io.Unit
	}

	unit, err := falconcore.SymbolToUnit(transformedUnit)
	if err != nil {
		return fmt.Errorf(
			"IO %q unit %q: %w",
			io.Name,
			transformedUnit,
			err,
		)
	}

	return addPort(
		library,
		portName,
		PortEntry{
			InstrumentName: instrumentName,
			ChannelGroup:   channelGroup,
			Channel:        channel,
			InstrumentType: instrumentType,
			Role:           portType,
			Access:         portAccess,
			Characteristic: instrumentcharacteristic.InstrumentCharacteristicNone,
			Unit:           unit,
			Description:    io.Description,
		},
	)
}

func addPort(
	library PortLibrary,
	name PortName,
	entry PortEntry,
) error {
	if _, exists := library[name]; exists {
		return fmt.Errorf("duplicate port definition %q", name)
	}

	library[name] = entry
	return nil
}

type (
	PortName string
	IORole   string
)

func ParseIORole(s string) (IORole, error) {
	switch IORole(s) {
	case IORoleInput,
		IORoleOutput,
		IORoleInOut,
		IORoleTriggerIn,
		IORoleTriggerOut,
		IORoleClockIn,
		IORoleClockOut,
		IORoleSetting:
		return IORole(s), nil

	default:
		return "", fmt.Errorf("unknown IO role %q", s)
	}
}

const (
	IORoleInput      IORole = "input"
	IORoleOutput     IORole = "output"
	IORoleInOut      IORole = "inout"
	IORoleTriggerIn  IORole = "trigger-in"
	IORoleTriggerOut IORole = "trigger-out"
	IORoleClockIn    IORole = "clock-in"
	IORoleClockOut   IORole = "clock-out"
	IORoleSetting    IORole = "setting"
)

func portAttributesFromRole(role IORole) (
	porttype.PortType,
	access.Access,
	error,
) {
	switch role {
	case IORoleOutput:
		return porttype.PortTypeKnob, access.Write, nil

	case IORoleInput:
		return porttype.PortTypeMeter, access.Read, nil

	case IORoleInOut:
		return porttype.PortTypeKnob, access.Readwrite, nil

	case IORoleTriggerIn:
		return porttype.PortTypeMeter, access.Read, nil

	case IORoleTriggerOut:
		return porttype.PortTypeKnob, access.Write, nil

	case IORoleClockIn:
		return porttype.PortTypeMeter, access.Read, nil

	case IORoleClockOut:
		return porttype.PortTypeKnob, access.Write, nil

	case IORoleSetting:
		return porttype.PortTypeSetting, access.Readwrite, nil

	default:
		return 0, 0, fmt.Errorf("unsupported IO role %q", role)
	}
}

func buildExpandedIONames(
	api *InstrumentAPI,
) map[string]struct{} {
	names := make(map[string]struct{})

	for _, group := range api.ChannelGroups {
		for channel := group.ChannelParameter.Min; channel <= group.ChannelParameter.Max; channel++ {
			for _, io := range group.IoTypes {
				names[fmt.Sprintf(
					"%s%d_%s",
					group.Name,
					channel,
					io.Suffix,
				)] = struct{}{}
			}
		}
	}

	return names
}

func channelParameters(
	api *InstrumentAPI,
) map[string]struct{} {
	result := make(map[string]struct{})

	for _, group := range api.ChannelGroups {
		result[group.ChannelParameter.Name] = struct{}{}
	}

	return result
}

func parameterLocation(
	api *InstrumentAPI,
	name string,
) (
	scope.Scope,
	string,
	error,
) {
	for _, group := range api.ChannelGroups {
		if group.ChannelParameter.Name == name {
			return scope.Local, group.Name, nil
		}
	}

	return scope.Global, "", nil
}

func commandLocation(
	api *InstrumentAPI,
	commandName string,
) (
	scope.Scope,
	string,
	error,
) {
	cmd, ok := api.Commands[CommandName(commandName)]
	if !ok {
		return 0, "", fmt.Errorf(
			"command %q not found",
			commandName,
		)
	}

	if cmd.ChannelGroup != "" {
		return scope.Local, cmd.ChannelGroup, nil
	}

	return scope.Global, "", nil
}

func characteristicAccess(
	c InstrumentCharacteristic,
) access.Access {
	hasRead :=
		c.ReadCommand.Command != "" ||
			c.ReadCommand.ParameterName != ""

	hasWrite :=
		c.WriteCommand.Command != "" ||
			c.WriteCommand.ParameterName != ""

	switch {
	case hasRead && hasWrite:
		return access.Readwrite
	case hasRead:
		return access.Read
	case hasWrite:
		return access.Write
	default:
		return access.Readwrite // should never happen after validation
	}
}

func characteristicLocation(
	api *InstrumentAPI,
	c InstrumentCharacteristic,
) (
	scope.Scope,
	string, // channel group
	error,
) {
	if c.ReadCommand.Command != "" {
		return commandLocation(
			api,
			c.ReadCommand.Command,
		)
	}

	if c.WriteCommand.Command != "" {
		return commandLocation(
			api,
			c.WriteCommand.Command,
		)
	}

	if c.ReadCommand.ParameterName != "" {
		return parameterLocation(
			api,
			c.ReadCommand.ParameterName,
		)
	}

	if c.WriteCommand.ParameterName != "" {
		return parameterLocation(
			api,
			c.WriteCommand.ParameterName,
		)
	}

	return 0, "", fmt.Errorf(
		"unable to determine scope",
	)
}

func findChannelGroup(
	api *InstrumentAPI,
	name string,
) (*ChannelGroup, error) {
	for i := range api.ChannelGroups {
		if api.ChannelGroups[i].Name == name {
			return &api.ChannelGroups[i], nil
		}
	}

	return nil, fmt.Errorf(
		"unknown channel group %q",
		name,
	)
}

var characteristicTypes = map[instrumentcharacteristic.InstrumentCharacteristic]falconcore.Unit{
	instrumentcharacteristic.InstrumentCharacteristicSampleRate:       falconcore.Hertz,
	instrumentcharacteristic.InstrumentCharacteristicSourceVoltage:    falconcore.Volt,
	instrumentcharacteristic.InstrumentCharacteristicVoltageRampSlope: falconcore.VoltsPerSecond,
	instrumentcharacteristic.InstrumentCharacteristicSourceCurrent:    falconcore.Ampere,
	// instrumentcharacteristic.InstrumentCharacteristicCurrentRampSlope:
	// falconcore.AmperesPerSec,  NOTE: We don't currently support this unit
	instrumentcharacteristic.InstrumentCharacteristicSourceFrequency: falconcore.Hertz,
	instrumentcharacteristic.InstrumentCharacteristicSinkFrequency:   falconcore.Hertz,
	instrumentcharacteristic.InstrumentCharacteristicAcAmplitude:     falconcore.Volt,
	instrumentcharacteristic.InstrumentCharacteristicNumberOfSamples: falconcore.Dimensionless,
	instrumentcharacteristic.InstrumentCharacteristicTemperature:     falconcore.Kelvin,
	instrumentcharacteristic.InstrumentCharacteristicMagnetStrength:  falconcore.Tesla,
}

func getUnitMatchingCharacteristic(
	char InstrumentCharacteristic,
	api *InstrumentAPI,
) (falconcore.Unit, error) {
	// Directly supported base characteristics.
	if unit, ok := characteristicTypes[char.Characteristic]; ok {
		return unit, nil
	}

	// Current ramp slope is intentionally unsupported.
	switch char.Characteristic {
	case instrumentcharacteristic.InstrumentCharacteristicCurrentRampSlope,
		instrumentcharacteristic.InstrumentCharacteristicMaxCurrentRampSlope,
		instrumentcharacteristic.InstrumentCharacteristicMinCurrentRampSlope:
		return falconcore.Dimensionless, fmt.Errorf(
			"characteristic %q uses current ramp slope units which are not currently supported",
			char.Identifier,
		)
	}

	// For min/max characteristics, derive the unit from the backing API
	// parameter.
	parameterName := char.ReadCommand.ParameterName
	if parameterName == "" {
		parameterName = char.WriteCommand.ParameterName
	}

	if parameterName == "" {
		return falconcore.Dimensionless, fmt.Errorf(
			"characteristic %q does not reference an API parameter",
			char.Identifier,
		)
	}

	param, ok := findParameter(api, parameterName)
	if !ok {
		return falconcore.Dimensionless, fmt.Errorf(
			"unable to find API parameter %q for characteristic %q",
			parameterName,
			char.Identifier,
		)
	}

	unit, err := falconcore.SymbolToUnit(param.Unit)
	if err != nil {
		return falconcore.Dimensionless, fmt.Errorf(
			"parameter %q unit %q: %w",
			parameterName,
			param.Unit,
			err,
		)
	}

	return unit, nil
}

func resolveChannelIOConfig(
	configs map[string]IoConfig,
	groupName string,
	channel int,
	io IoType,
) IoConfig {
	expandedName := fmt.Sprintf(
		"%s%d_%s",
		groupName,
		channel,
		io.Suffix,
	)

	if cfg, ok := configs[expandedName]; ok {
		return cfg
	}

	if cfg, ok := configs[io.Name]; ok {
		return cfg
	}

	return IoConfig{}
}

// BuildPortLibrary expands each channel-group IO definition in the parsed
// instrument APIs into one PortEntry per channel.
func BuildPortLibrary(instruments []InstrumentConfig) (PortLibrary, error) {
	library := make(PortLibrary)

	for _, instrument := range instruments {
		config, err := ParseInstrumentConfig(instrument.ConfigPath)
		if err != nil {
			return nil, fmt.Errorf(
				"failed to parse instrument config %q: %w",
				instrument.ConfigPath,
				err,
			)
		}
		api, err := ParseInstrumentAPI(
			filepath.Join(
				filepath.Dir(instrument.ConfigPath),
				config.APIref,
			),
		)
		if err != nil {
			return nil, fmt.Errorf(
				"failed to parse instrument API %q: %w",
				instrument.ConfigPath,
				err,
			)
		}
		expandedNames := buildExpandedIONames(api)
		seenExpandedNames := make(map[string]struct{})

		for _, group := range api.ChannelGroups {
			if group.Name == "" {
				return nil, fmt.Errorf(
					"instrument %q has a channel group with no name",
					config.Name,
				)
			}
			if group.ChannelParameter.Min > group.ChannelParameter.Max {
				return nil, fmt.Errorf(
					"instrument %q channel group %q has min channel %d greater than max channel %d",
					config.Name,
					group.Name,
					group.ChannelParameter.Min,
					group.ChannelParameter.Max,
				)
			}

			for channel := group.ChannelParameter.Min; channel <= group.ChannelParameter.Max; channel++ {
				for _, io := range group.IoTypes {

					name := PortName(fmt.Sprintf(
						"%s.%s.%d.%s",
						config.Name,
						group.Name,
						channel,
						io.Suffix,
					))

					if err := addIOPort(
						library,
						config.Name,
						instrument.InstrumentType,
						name,
						group.Name,
						channel,
						io,
						resolveChannelIOConfig(
							config.IOconfig,
							group.Name,
							channel,
							io,
						),
						fmt.Sprintf(
							"instrument %q channel group %q",
							config.Name,
							group.Name,
						),
					); err != nil {
						return nil, err
					}
				}
			}
		}
		for _, io := range api.IO {
			if _, ok := expandedNames[io.Name]; ok {
				seenExpandedNames[io.Name] = struct{}{}
				continue
			}

			// real global
			name := PortName(fmt.Sprintf(
				"%s.%s",
				config.Name,
				io.Name,
			))

			// Skip if a channel-generated port already exists.
			if _, exists := library[name]; exists {
				continue
			}

			if err := addIOPort(
				library,
				config.Name,
				instrument.InstrumentType,
				name,
				"",
				0,
				io,
				config.IOconfig[io.Name],
				fmt.Sprintf(
					"instrument %q global IO",
					config.Name,
				),
			); err != nil {
				return nil, err
			}
		}
		for name := range expandedNames {
			if _, ok := seenExpandedNames[name]; !ok {
				return nil, fmt.Errorf(
					"instrument %q API expansion mismatch: expected IO %q to exist",
					config.Name,
					name,
				)
			}
		}
		for _, characteristic := range instrument.Characteristics {
			scopeType, channelGroup, err := characteristicLocation(
				api,
				characteristic,
			)
			if err != nil {
				return nil, err
			}

			portAccess := characteristicAccess(
				characteristic,
			)
			// Begin defining the parts to build up characteristic
			// ports
			instrumentName := config.Name
			instrumentType := instrument.InstrumentType
			role := porttype.PortTypeSetting
			access := portAccess
			characteristicType := characteristic.Characteristic
			unit, err := getUnitMatchingCharacteristic(
				characteristic,
				api,
			)
			if err != nil {
				return nil, err
			}

			if scopeType == scope.Global {
				name := PortName(fmt.Sprintf(
					"%s.characteristic.%s",
					config.Name,
					characteristic.Identifier,
				))

				err = addPort(
					library,
					name,
					PortEntry{
						InstrumentName: instrumentName,
						InstrumentType: instrumentType,
						Role:           role,
						Access:         access,
						Scope:          scope.Global,
						Characteristic: characteristicType,
						Unit:           unit,
					},
				)
				if err != nil {
					return nil, err
				}

				continue
			}

			group, err := findChannelGroup(
				api,
				channelGroup,
			)
			if err != nil {
				return nil, err
			}

			for channel := group.ChannelParameter.Min; channel <= group.ChannelParameter.Max; channel++ {

				name := PortName(fmt.Sprintf(
					"%s.characteristic.%s.%d.%s",
					config.Name,
					channelGroup,
					channel,
					characteristic.Identifier,
				))

				err = addPort(
					library,
					name,
					PortEntry{
						InstrumentName: instrumentName,
						InstrumentType: instrumentType,
						ChannelGroup:   channelGroup,
						Channel:        channel,
						Role:           role,
						Access:         portAccess,
						Scope:          scope.Local,
						Characteristic: characteristicType,
						Unit:           unit,
					},
				)
				if err != nil {
					return nil, err
				}
			}
		}
	}

	return library, nil
}

// ConnectedPort is a PortEntry merged with the contents of the WireMap for
// falcon indexing
type ConnectedPort struct {
	PortEntry
	// PortName is the fully qualified port name, e.g.
	// "Mock.Source1.analog.voltage".
	PortName PortName
	// DeviceName is the logical device name, e.g. "P1".
	DeviceName falconcore.ConnectionName
	Handle     falconcore.Connection
}

// ConnectWireMap resolves wiremap entries against the port library, returning
// a ConnectedPort for each (wiremap entry, io type) pair that matches.
//
// wireMap keys must have the form "InstrumentIdentifier.ChannelName.Index"
// (e.g. "Source1.analog.4"); values are device gate names (e.g. "P1").
//
// For each wiremap entry, every port library entry whose Identifier and
// ChannelName match produces a ConnectedPort with that device gate.
func ConnectWireMap(
	wiremap WireMap,
	lib PortLibrary,
) ([]ConnectedPort, error) {
	var connected []ConnectedPort

	added := make(map[PortName]struct{}) // PortName is unique

	for _, wEntry := range wiremap {
		instrumentName := wEntry.Instrument.Name
		channelGroup := wEntry.Instrument.ChannelGroup
		channel := wEntry.Instrument.Channel

		for portName, entry := range lib {
			if entry.InstrumentName == instrumentName &&
				entry.ChannelGroup == channelGroup &&
				entry.Channel == channel {

				connected = append(connected, ConnectedPort{
					PortEntry:  entry,
					PortName:   portName,
					DeviceName: wEntry.PhysicalDeviceName,
					Handle:     wEntry.Gate,
				})

				added[portName] = struct{}{}
			}
		}
	}

	// Add any ports that were not associated with a wiremap entry.
	for portName, entry := range lib {
		if _, ok := added[portName]; ok {
			continue
		}

		connected = append(connected, ConnectedPort{
			PortEntry: entry,
			PortName:  portName,
		})
	}

	return connected, nil
}

type ConnectedPorts struct {
	AllConnections []ConnectedPort
	Knobs          []ConnectedPort
	Meters         []ConnectedPort
	Settings       []ConnectedPort
}

// NewConnectedPortsFromConnections partitions connected ports by Falcon port
// type while retaining the complete catalog for resolution.
func newConnectedPortsFromConnections(ports []ConnectedPort) *ConnectedPorts {
	out := &ConnectedPorts{
		AllConnections: ports,
	}

	for _, cp := range ports {
		switch {
		case cp.IsKnob():
			out.Knobs = append(out.Knobs, cp)

		case cp.IsMeter():
			out.Meters = append(out.Meters, cp)

		case cp.IsSetting():
			out.Settings = append(out.Settings, cp)
		}
	}

	return out
}

func NewConnectedPorts(
	instruments []InstrumentConfig,
	wiremap WireMap,
) (*ConnectedPorts, error) {
	library, err := BuildPortLibrary(instruments)
	if err != nil {
		return nil, fmt.Errorf("failed to build port library: %w", err)
	}

	connected, err := ConnectWireMap(wiremap, library)
	if err != nil {
		return nil, fmt.Errorf("failed to connect wiremap: %w", err)
	}

	return newConnectedPortsFromConnections(connected), nil
}

// ResolveConnectedPort resolves a logical device name plus IO/capability name
// to exactly one connected instrument port.
func (h ConnectedPorts) ResolveConnectedPort(
	port *instrumentport.Handle,
) (ConnectedPort, error) {
	defaultName, err := port.DefaultName()
	if err != nil {
		return ConnectedPort{}, fmt.Errorf(
			"cannot collect a default name for port: %w",
			err,
		)
	}
	instrumentName, err := port.InstrumentName()
	if err != nil {
		return ConnectedPort{}, fmt.Errorf(
			"cannot collect an instrument name for port: %w",
			err,
		)
	}
	instrumentType, err := port.InstrumentType()
	if err != nil {
		return ConnectedPort{}, fmt.Errorf(
			"cannot collect an instrument type for port: %w",
			err,
		)
	}
	role, err := port.Type()
	if err != nil {
		return ConnectedPort{}, fmt.Errorf(
			"cannot collect a type for port: %w",
			err,
		)
	}
	access, err := port.Access()
	if err != nil {
		return ConnectedPort{}, fmt.Errorf(
			"cannot collect an access for port: %w",
			err,
		)
	}
	characteristic, err := port.Characteristic()
	if err != nil {
		return ConnectedPort{}, fmt.Errorf(
			"cannot collect a characteristic for port: %w",
			err,
		)
	}

	var matches []ConnectedPort
	for _, cp := range h.AllConnections {
		if cp.DeviceName == falconcore.ConnectionName(defaultName) &&
			cp.InstrumentName == instrumentName &&
			cp.InstrumentType == instrumentType &&
			cp.Role == role &&
			access == cp.Access &&
			characteristic == cp.Characteristic {
			matches = append(matches, cp)
		}
	}
	if len(matches) == 0 {
		return ConnectedPort{}, fmt.Errorf(
			"no connected port for device_name=%q instrument_name=%q instrument_type=%q role=%d access=%d characteristic=%d",
			defaultName,
			instrumentName,
			instrumentType,
			role,
			access,
			characteristic,
		)
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return ConnectedPort{}, fmt.Errorf(
		"ambiguous connected port for device_name=%q instrument_name=%q instrument_type=%q role=%d access=%d characteristic=%d",
		defaultName,
		instrumentName,
		instrumentType,
		role,
		access,
		characteristic,
	)
}
