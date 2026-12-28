package deye

import "strconv"

// Profile is the register map of one inverter family.
type Profile struct {
	Name string
	Fast Group // measurements
	Slow Group // settings and limits
}

// unitRegister holds the step of the AC power registers in W, 1 or 10; 0 means 1.
// A firmware update can change it, so it is read together with the values it scales.
const unitRegister = 54

const (
	maxWatts          = 20_000
	maxDayKWh         = 1_000
	maxTotalKWh       = 10_000_000
	temperatureOffset = 1000 // temperatures are stored as (t + 100 °C) * 10
)

// singlePhase covers low-voltage single-phase hybrids below 12 kW (SUN-*-SG0xLP1).
var singlePhase = Profile{
	Name: "single-phase",
	Fast: Group{
		Blocks: []Block{{Start: 54, Count: 61}, {Start: 150, Count: 45}},
		Fields: singlePhaseFast(),
		Scaled: true,
	},
	Slow: Group{
		Blocks: []Block{{Start: 200, Count: 87}, {Start: 312, Count: 15}},
		Fields: singlePhaseSlow(),
	},
}

func singlePhaseFast() []Field {
	gauge := func(name, help string, register uint16, scale, low, high float64) Field {
		return Field{Name: name, Help: help, Regs: []uint16{register}, Scale: scale, Min: low, Max: high}
	}
	signed := func(name, help string, register uint16, scale, limit float64) Field {
		f := gauge(name, help, register, scale, -limit, limit)
		f.Signed = true
		return f
	}
	stepped := func(f Field, scaleUnit10 float64) Field {
		f.ScaleUnit10 = scaleUnit10
		return f
	}
	temperature := func(name, help string, register uint16) Field {
		f := gauge(name, help, register, 0.1, -50, 150)
		f.Offset = temperatureOffset
		return f
	}
	energy := func(name, help string, low, high uint16) Field {
		return Field{Name: name, Help: help, Counter: true, Regs: []uint16{low, high}, Scale: 0.1, Max: maxTotalKWh}
	}

	externalPower := stepped(label(signed("deye_grid_ct_power_watts", "Grid power by current transformer; positive is import.", 170, 1, maxWatts), "ct", "external"), 10)
	// Warning W04: the external meter does not answer. The register then reads a
	// constant 0 that looks like a measurement.
	externalPower.AbsentWhen = Bits{Register: 101, Mask: 1 << 3}

	fields := []Field{
		gauge("deye_grid_connected", "Whether the inverter's grid relay is closed; 0 during an outage and until the inverter reconnects.", 194, 1, 0, 1),
		gauge("deye_grid_voltage_volts", "Grid voltage; 0 during an outage.", 150, 0.1, 0, 500),
		gauge("deye_grid_frequency_hertz", "Grid frequency; 0 during an outage.", 79, 0.01, 0, 100),
		signed("deye_grid_current_amperes", "Grid current.", 160, 0.01, 300),
		stepped(signed("deye_grid_power_watts", "Grid power; positive is import.", 169, 1, maxWatts), 10),
		stepped(label(signed("deye_grid_ct_power_watts", "Grid power by current transformer; positive is import.", 167, 1, maxWatts), "ct", "internal"), 10),
		externalPower,

		gauge("deye_load_voltage_volts", "Load output voltage.", 157, 0.1, 0, 500),
		gauge("deye_load_frequency_hertz", "Load output frequency.", 192, 0.01, 0, 100),
		stepped(signed("deye_load_power_watts", "House load power.", 178, 1, maxWatts), 10),

		signed("deye_inverter_current_amperes", "Inverter output current.", 164, 0.01, 300),
		signed("deye_inverter_power_watts", "Inverter output power.", 175, 1, maxWatts),
		gauge("deye_generator_port_power_watts", "Power at the generator port; deye_setting_info says whether it is an input or feeds a smart load.", 166, 1, 0, maxWatts),
		temperature("deye_ac_temperature_celsius", "Temperature of the AC side heatsink.", 91),

		gauge("deye_battery_voltage_volts", "Battery voltage.", 183, 0.01, 0, 100),
		stepped(signed("deye_battery_current_amperes", "Battery current; negative is charging.", 191, 0.01, 500), 0.1),
		signed("deye_battery_power_watts", "Battery power; negative is charging.", 190, 1, maxWatts),
		gauge("deye_battery_soc_percent", "Battery state of charge.", 184, 1, 0, 100),
		temperature("deye_battery_temperature_celsius", "Battery temperature.", 182),

		energy("deye_pv_kwh_total", "Lifetime solar energy.", 96, 97),
		energy("deye_load_kwh_total", "Lifetime energy used by the load.", 85, 86),
		// The grid frequency in register 79 sits between the two halves.
		energy("deye_grid_import_kwh_total", "Lifetime energy imported from the grid.", 78, 80),
		energy("deye_grid_export_kwh_total", "Lifetime energy exported to the grid.", 81, 82),
		energy("deye_battery_charge_kwh_total", "Lifetime energy charged into the battery.", 72, 73),
		energy("deye_battery_discharge_kwh_total", "Lifetime energy discharged from the battery.", 74, 75),

		gauge("deye_pv_today_kwh", "Solar energy since midnight.", 108, 0.1, 0, maxDayKWh),
		gauge("deye_load_today_kwh", "Energy used by the load since midnight.", 84, 0.1, 0, maxDayKWh),
		gauge("deye_grid_import_today_kwh", "Energy imported from the grid since midnight.", 76, 0.1, 0, maxDayKWh),
		gauge("deye_grid_export_today_kwh", "Energy exported to the grid since midnight.", 77, 0.1, 0, maxDayKWh),
		gauge("deye_battery_charge_today_kwh", "Energy charged into the battery since midnight.", 70, 0.1, 0, maxDayKWh),
		gauge("deye_battery_discharge_today_kwh", "Energy discharged from the battery since midnight.", 71, 0.1, 0, maxDayKWh),
	}
	for i := range uint16(3) {
		input := strconv.Itoa(int(i) + 1)
		fields = append(fields,
			label(gauge("deye_pv_voltage_volts", "Voltage of a PV input.", 109+2*i, 0.1, 0, 1000), "string", input),
			label(gauge("deye_pv_current_amperes", "Current of a PV input.", 110+2*i, 0.1, 0, 100), "string", input),
			label(gauge("deye_pv_power_watts", "Power of a PV input.", 186+i, 1, 0, maxWatts), "string", input),
		)
	}
	for r := uint16(101); r <= 106; r++ {
		fields = append(fields, label(
			gauge("deye_alarm_bits", "Raw bits of an alarm (101, 102) or fault (103 to 106) register; 0 is no alarm.", r, 1, 0, 0xFFFF),
			"register", strconv.Itoa(int(r))))
	}
	return fields
}

func singlePhaseSlow() []Field {
	setting := func(name, help string, register uint16, high float64) Field {
		return Field{Name: name, Help: help, Regs: []uint16{register}, Scale: 1, Max: high}
	}
	flag := func(name, help string, register uint16) Field {
		f := setting(name, help, register, 1)
		f.Mask = 1
		return f
	}
	voltageLimit := func(name, help string, register uint16) Field {
		f := setting(name, help, register, 100)
		f.Scale, f.ZeroAbsent = 0.01, true
		return f
	}
	info := func(name string, register uint16, names ...string) Field {
		f := label(setting("deye_setting_info", "Inverter setting by name; always 1.", register, 0xFFFF), "setting", name)
		f.Names = make(map[int64]string)
		for i, n := range names {
			f.Names[int64(i)] = n
		}
		return f
	}
	externalMeter := info("external_meter", 326, "off", "on")
	externalMeter.Mask = 1
	const thresholdHelp = "Battery charge at which the inverter shuts down, restarts, or treats the battery as low."

	fields := []Field{
		setting("deye_battery_capacity_ampere_hours", "Battery capacity.", 204, 20_000),
		setting("deye_battery_max_charge_current_amperes", "Configured charge current limit.", 210, 500),
		setting("deye_battery_max_discharge_current_amperes", "Configured discharge current limit.", 211, 500),
		label(setting("deye_battery_soc_threshold_percent", thresholdHelp, 217, 100), "threshold", "shutdown"),
		label(setting("deye_battery_soc_threshold_percent", thresholdHelp, 218, 100), "threshold", "restart"),
		label(setting("deye_battery_soc_threshold_percent", thresholdHelp, 219, 100), "threshold", "low"),
		voltageLimit("deye_bms_charge_voltage_limit_volts", "Charge voltage limit from the BMS.", 312),
		voltageLimit("deye_bms_discharge_voltage_limit_volts", "Discharge voltage limit from the BMS.", 313),
		setting("deye_bms_charge_current_limit_amperes", "Charge current limit from the BMS.", 314, 5_000),
		setting("deye_bms_discharge_current_limit_amperes", "Discharge current limit from the BMS.", 315, 5_000),
		flag("deye_tou_enabled", "Whether the Time of Use schedule is on.", 248),
		info("battery_type", 200, "lead_acid", "lithium"),
		info("battery_control", 213, "voltage", "percentage", "no_battery"),
		info("generator_port", 235, "generator", "smart_load", "micro_inverter"),
		info("work_mode", 244, "selling_first", "zero_export_to_load", "zero_export_to_ct"),
		info("solar_sell", 247, "off", "on"),
		info("grid_type", 286, "single_phase", "split_phase", "three_phase_120_208", "single_phase_120"),
		externalMeter,
	}
	for i := range uint16(6) {
		slot := strconv.Itoa(int(i) + 1)
		start := setting("deye_tou_slot_start_seconds", "Start of a Time of Use slot, in seconds after midnight.", 250+i, 86_400)
		start.HHMM = true
		soc := setting("deye_tou_slot_soc_percent", "Battery charge a Time of Use slot aims for.", 268+i, 100)
		soc.Mask = 0xFF // newer firmware keeps something else in the high byte
		fields = append(fields,
			label(start, "slot", slot),
			label(setting("deye_tou_slot_power_watts", "Battery power limit of a Time of Use slot.", 256+i, maxWatts), "slot", slot),
			label(soc, "slot", slot),
			label(flag("deye_tou_slot_grid_charge", "Whether a Time of Use slot may charge from the grid.", 274+i), "slot", slot),
		)
	}
	return fields
}

func label(f Field, name, value string) Field {
	f.Labels = []Label{{Name: name, Value: value}}
	return f
}
