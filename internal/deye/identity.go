package deye

import (
	"context"
	"errors"
	"fmt"
)

// ErrNotReady means the inverter answered, but not with a usable identity. It does
// so while it restarts, for example during a firmware update; try again later.
var ErrNotReady = errors.New("the inverter does not identify itself")

// UnsupportedError means the inverter identified itself as a model this exporter
// cannot decode. Its registers would read fine and yield plausible nonsense.
type UnsupportedError struct{ Identity Identity }

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf("unsupported inverter: %s, %.0f W; supported are single-phase hybrids below %d W",
		deviceTypes[e.Identity.DeviceType], e.Identity.RatedWatts, maxRatedWatts)
}

// Identity is what the inverter says about itself.
type Identity struct {
	DeviceType uint16
	RatedWatts float64
	Firmware   map[string]string // version by component, as the raw register in hex
}

// IdentityBlock covers the registers behind Identity. It includes the inverter
// serial number in registers 3 to 7.
var IdentityBlock = Block{Start: 0, Count: 24}

const maxRatedWatts = 12000

var deviceTypes = map[uint16]string{
	0x0002: "string inverter", 0x0200: "string inverter",
	0x0003: "single-phase hybrid", 0x0300: "single-phase hybrid",
	0x0004: "microinverter", 0x0400: "microinverter",
	0x0005: "low-voltage three-phase hybrid", 0x0500: "low-voltage three-phase hybrid",
	0x0006: "high-voltage three-phase hybrid",
	0x0007: "high-voltage three-phase inverter", 0x0600: "high-voltage three-phase inverter",
	0x0008: "high-voltage three-phase inverter", 0x0601: "high-voltage three-phase inverter",
	0x0103: "off-grid inverter",
	0x0104: "energy storage system",
}

var firmwareRegisters = map[string]uint16{
	"control_board":   13,
	"control_board_2": 12,
	"control_board_3": 11,
	"comm_board":      14,
	"comm_board_2":    10,
}

// ReadIdentity reads the identity block.
func ReadIdentity(ctx context.Context, r RegisterReader) (Identity, error) {
	regs := make(Registers)
	if err := readBlock(ctx, r, IdentityBlock, regs); err != nil {
		return Identity{}, err
	}
	id := Identity{
		DeviceType: regs[0],
		RatedWatts: float64(uint32(regs[16])|uint32(regs[17])<<16) / 10,
		Firmware:   make(map[string]string),
	}
	for component, register := range firmwareRegisters {
		if v := regs[register]; v != 0 && v != 0xFFFF {
			id.Firmware[component] = fmt.Sprintf("0x%04X", v)
		}
	}
	return id, nil
}

// SelectProfile returns the register map for an inverter. The error is ErrNotReady
// when the identity makes no sense, and an UnsupportedError for other known models.
func SelectProfile(id Identity) (*Profile, error) {
	if _, known := deviceTypes[id.DeviceType]; !known {
		return nil, fmt.Errorf("%w: device type 0x%04X", ErrNotReady, id.DeviceType)
	}
	if id.RatedWatts < 500 || id.RatedWatts > 200_000 {
		return nil, fmt.Errorf("%w: rated power %.0f W", ErrNotReady, id.RatedWatts)
	}
	if (id.DeviceType != 0x0003 && id.DeviceType != 0x0300) || id.RatedWatts >= maxRatedWatts {
		return nil, &UnsupportedError{Identity: id}
	}
	return &singlePhase, nil
}
