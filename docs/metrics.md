# Metrics

Readings come from one poll and are published together. They disappear when they are older than
`DEYE_STALE_AFTER` (30 s by default); settings disappear after 15 minutes without a successful read.

**Signs.** Grid power is positive for import and negative for export. Battery power and current are
positive for discharge and negative for charging.

## Solar

| Metric | |
|---|---|
| `deye_pv_power_watts{string}` | power of solar input 1, 2 or 3 |
| `deye_pv_voltage_volts{string}` | voltage of the input |
| `deye_pv_current_amperes{string}` | current of the input |
| `deye_pv_kwh_total` | lifetime energy, counter |
| `deye_pv_today_kwh` | energy since midnight |

An input without panels reads 0 W.

## Grid

| Metric | |
|---|---|
| `deye_grid_voltage_volts`, `deye_grid_frequency_hertz` | 0 during an outage |
| `deye_grid_connected` | grid relay: 1 closed, 0 open |
| `deye_grid_power_watts` | grid power |
| `deye_grid_current_amperes` | grid current |
| `deye_grid_ct_power_watts{ct}` | power by current transformer, `internal` or `external` |
| `deye_grid_import_kwh_total`, `deye_grid_export_kwh_total` | lifetime energy, counters |
| `deye_grid_import_today_kwh`, `deye_grid_export_today_kwh` | energy since midnight |

Voltage and relay together tell the state of the grid:

| Voltage | Relay | |
|---|---|---|
| present | 1 | normal operation |
| 0 | 0 | outage |
| present | 0 | the grid is back, the inverter has not reconnected yet |

`ct="external"` is absent while the inverter warns that its external meter does not answer (W04,
bit 3 of alarm register 101). The register reads 0 then, which is not a measurement.

## House load and inverter

| Metric | |
|---|---|
| `deye_load_power_watts` | power used by the house |
| `deye_load_voltage_volts`, `deye_load_frequency_hertz` | load output |
| `deye_load_kwh_total`, `deye_load_today_kwh` | energy: lifetime counter, since midnight |
| `deye_inverter_power_watts`, `deye_inverter_current_amperes` | inverter output |
| `deye_generator_port_power_watts` | power at the generator port; `deye_setting_info` tells whether it is an input or feeds a smart load |
| `deye_ac_temperature_celsius` | heatsink on the AC side |

## Battery

| Metric | |
|---|---|
| `deye_battery_soc_percent` | state of charge |
| `deye_battery_power_watts`, `deye_battery_current_amperes`, `deye_battery_voltage_volts` | |
| `deye_battery_temperature_celsius` | |
| `deye_battery_charge_kwh_total`, `deye_battery_discharge_kwh_total` | lifetime energy, counters |
| `deye_battery_charge_today_kwh`, `deye_battery_discharge_today_kwh` | energy since midnight |

## Settings

Read every 5 minutes, never written.

| Metric | |
|---|---|
| `deye_setting_info{setting,value}` | always 1; the mode is in `value` |
| `deye_battery_capacity_ampere_hours` | configured capacity |
| `deye_battery_max_charge_current_amperes`, `deye_battery_max_discharge_current_amperes` | configured limits |
| `deye_battery_soc_threshold_percent{threshold}` | charge for `shutdown`, `restart` and `low` |
| `deye_bms_charge_voltage_limit_volts`, `deye_bms_discharge_voltage_limit_volts` | limits from the BMS; absent when it reports none |
| `deye_bms_charge_current_limit_amperes`, `deye_bms_discharge_current_limit_amperes` | limits from the BMS |
| `deye_tou_enabled` | whether the Time of Use schedule is on |
| `deye_tou_slot_start_seconds{slot}` | start of the slot, in seconds after midnight; it lasts until the next one starts |
| `deye_tou_slot_soc_percent{slot}` | battery charge the slot aims for |
| `deye_tou_slot_power_watts{slot}` | battery power limit of the slot |
| `deye_tou_slot_grid_charge{slot}` | 1 if the slot may charge from the grid |

Values of `deye_setting_info`. A mode without a known name is given as its number.

| `setting` | `value` |
|---|---|
| `battery_type` | `lead_acid`, `lithium` |
| `battery_control` | `voltage`, `percentage`, `no_battery` |
| `generator_port` | `generator`, `smart_load`, `micro_inverter` |
| `work_mode` | `selling_first`, `zero_export_to_load`, `zero_export_to_ct` |
| `solar_sell`, `external_meter` | `off`, `on` |
| `grid_type` | `single_phase`, `split_phase`, `three_phase_120_208`, `single_phase_120` |

## Alarms and identity

| Metric | |
|---|---|
| `deye_alarm_bits{register}` | raw bits of the alarm (101, 102) and fault (103 to 106) registers; 0 is no alarm |
| `deye_device_info{type,rated_power_watts}` | always 1 |
| `deye_firmware_info{component,version}` | always 1; a changed version is also logged |

## The exporter itself

| Metric | |
|---|---|
| `deye_up` | 1 while fresh inverter data is available |
| `deye_last_success_timestamp_seconds` | time of the last successful poll |
| `deye_polls_total{result}` | polls, `success` or `error` |
| `deye_poll_duration_seconds` | histogram of the time one poll takes |
| `deye_invalid_values_total{field}` | readings dropped as implausible |
| `deye_exporter_build_info{version,goversion}` | always 1 |

The usual `go_*` and `process_*` metrics are there too.

## Useful queries

```promql
# Solar power of all inputs
sum(deye_pv_power_watts)

# Energy imported during the last 24 hours
increase(deye_grid_import_kwh_total[24h])

# Share of the time without grid during the last 30 days
1 - avg_over_time((deye_grid_voltage_volts > bool 100)[30d:1m])

# Inverter losses during the last 24 hours, as a share of all incoming energy
1 - (increase(deye_load_kwh_total[24h]) + increase(deye_grid_export_kwh_total[24h]) + increase(deye_battery_charge_kwh_total[24h])) / (increase(deye_pv_kwh_total[24h]) + increase(deye_grid_import_kwh_total[24h]) + increase(deye_battery_discharge_kwh_total[24h]))

# The work mode changed during the last hour
count(last_over_time(deye_setting_info{setting="work_mode"}[1h])) > 1
```

Prefer `increase()` over the `*_total` counters to the `*_today_kwh` gauges: the latter restart at
midnight on the inverter's own clock.

## Values that are left out

- A reading outside its plausible range is dropped and counted in `deye_invalid_values_total`.
- A lifetime counter that drops, starts at 0 or rises faster than 50 kW is held back until it has
  lasted 5 minutes. After it has counted, it never returns to 0. An inverter that restarts reports
  such values, and Prometheus would take them for thousands of kilowatt-hours.
- The DC temperature register is not published: it read a constant -24.5 °C on the tested unit.
