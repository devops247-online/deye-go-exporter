# Moving from Kamikadzerr/deye-exporter

Both exporters listen on port 9105 and talk to the logger, which should have one client
at a time: stop the old one before starting this one. Settings:

| Old | New |
|---|---|
| `DEYE_INVERTER_HOST`, `DEYE_INVERTER_PORT` | `DEYE_ADDR` (`host[:port]`) |
| `DEYE_LOGGER_SERIAL` (optional) | `DEYE_LOGGER_SERIAL` (required; shown on the logger label and status page) |
| `DEYE_HTTP_USER`, `DEYE_HTTP_PASSWORD` | not needed |
| `DEYE_WEB_LISTEN_ADDRESS` | `DEYE_LISTEN_ADDR` |
| `DEYE_METRIC_EXPIRATION`, `DEYE_VALIDATION_DELAY` | `DEYE_STALE_AFTER` |

Readings are no longer averaged. For the old smoothing use
`avg_over_time(deye_load_power_watts[1m])`.

## Metrics

| Old | New |
|---|---|
| `deye_pv_power`, `deye_pv_voltage`, `deye_pv_current` | `deye_pv_power_watts`, `deye_pv_voltage_volts`, `deye_pv_current_amperes`; `string` is now 1 to 3 |
| `deye_total_production`, `deye_daily_production` | `deye_pv_kwh_total`, `deye_pv_today_kwh` |
| `deye_micro_inverter_power` | `deye_generator_port_power_watts` |
| `deye_battery_voltage`, `_current`, `_power` | `deye_battery_voltage_volts`, `_current_amperes`, `_power_watts` |
| `deye_battery_soc`, `deye_battery_temperature` | `deye_battery_soc_percent`, `deye_battery_temperature_celsius` |
| `deye_battery_capacity_ah`, `deye_battery_configured_capacity_ah` (same register) | `deye_battery_capacity_ampere_hours` |
| `deye_battery_max_charge_current`, `_max_discharge_current` | the same with `_amperes` |
| `deye_battery_shutdown_soc`, `_restart_soc`, `_low_soc` | `deye_battery_soc_threshold_percent{threshold}` |
| `deye_total_battery_charge`, `_discharge` | `deye_battery_charge_kwh_total`, `deye_battery_discharge_kwh_total` |
| `deye_daily_battery_charge`, `_discharge` | `deye_battery_charge_today_kwh`, `deye_battery_discharge_today_kwh` |
| `deye_bms_charge_voltage_limit`, `deye_bms_discharge_voltage_limit` | the same with `_volts`; absent instead of 0 when the BMS reports none |
| `deye_bms_allowed_charge_current`, `_discharge_current` | `deye_bms_charge_current_limit_amperes`, `deye_bms_discharge_current_limit_amperes` |
| `deye_total_grid_power` | `deye_grid_power_watts` |
| `deye_grid_voltage`, `deye_grid_current` (`phase="l1"`) | `deye_grid_voltage_volts`, `deye_grid_current_amperes` |
| `deye_internal_ct_power`, `deye_external_ct_power` (`phase="l1"`) | `deye_grid_ct_power_watts{ct}` |
| `deye_total_energy_bought`, `_sold` | `deye_grid_import_kwh_total`, `deye_grid_export_kwh_total` |
| `deye_daily_energy_bought`, `_sold` | `deye_grid_import_today_kwh`, `deye_grid_export_today_kwh` |
| `deye_total_load_power`, `deye_load_voltage` | `deye_load_power_watts`, `deye_load_voltage_volts` |
| `deye_total_load_consumption`, `deye_daily_load_consumption` | `deye_load_kwh_total`, `deye_load_today_kwh` |
| `deye_total_power`, `deye_current{phase="l1"}` | `deye_inverter_power_watts`, `deye_inverter_current_amperes` |
| `deye_grid_frequency`, `deye_load_frequency` | the same with `_hertz` |
| `deye_ac_temperature` | `deye_ac_temperature_celsius` |
| `deye_alert` (six registers in one mask) | `deye_alarm_bits{register}` |
| `deye_time_of_use` | `deye_tou_enabled` |
| `deye_time_of_use_time_N` (HHMM) | `deye_tou_slot_start_seconds{slot}` |
| `deye_time_of_use_power_N` | `deye_tou_slot_power_watts{slot}` |
| `deye_time_of_use_soc_N` | `deye_tou_slot_soc_percent{slot}` |
| `deye_time_of_use_enable_N` | `deye_tou_slot_grid_charge{slot}` |
| `deye_inverter_info`, `deye_inverter_firmware_info` | `deye_device_info`, `deye_firmware_info` |
| `deye_exporter_polls_total`, `_poll_duration_seconds`, `_last_success_timestamp_seconds` | `deye_polls_total`, `deye_poll_duration_seconds`, `deye_last_success_timestamp_seconds` |

Without a replacement: second-phase series, which single-phase inverters below 12 kW leave
at 0; `deye_dc_temperature`, which reads about -24 °C; and `deye_battery_capacity_kwh`,
which only repeated a setting. `deye_total_grid_production` is not grid export either, but
the net lifetime AC energy of the inverter, which goes negative when it charges the battery
from the grid. For export use `deye_grid_export_kwh_total`.

New here: `deye_grid_connected` and `deye_setting_info`. The external
`deye_grid_ct_power_watts` disappears while the inverter warns that its external meter does
not answer, instead of reading 0.
