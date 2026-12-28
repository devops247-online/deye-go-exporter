# deye-go-exporter: design

Status: approved. Date: 2026-12-28.

## Intent

Collect data from a Deye 8 kW single-phase low-voltage hybrid inverter over the
local network, without the vendor cloud, and expose it to Prometheus so the house
energy flow can be seen on one Grafana dashboard and problems raise alerts.

The exporter in use today reads only PV inputs 1 and 2. On this installation the
panels are wired to inputs 1 and 3, so it under-reports solar power. It also has no
license, so it cannot be modified and redistributed.

## Goals

- Read the inverter through its Wi-Fi/LAN logger (Solarman V5, TCP 8899).
- Report all three PV inputs.
- Never present stale or implausible data as current.
- Recover without a restart after the logger or the network disappears.
- Ship as a static binary and a container image, with a sample monitoring stack.

## Non-goals (v0.1)

- Bluetti power stations: a separate, later piece of work. No shared abstractions
  are added for it now.
- Writing to the inverter, the vendor cloud, MQTT.
- Other inverter families (three-phase, high-voltage, string, micro), single-phase units
  of 12 kW and above. The reference exporter supports some of these; they cannot be
  tested here. The profile seam leaves room for them.
- A Modbus TCP transport. It is a planned extension, so v0.1 is built to accept it
  without changes above the transport (see Transport).

## Anti-goals

- Any code path that can change an inverter setting.
- A dashboard that looks healthy while the data behind it is old.

## Constraints

- Function 0x03 (read holding registers) is the only Modbus function implemented.
- One TCP client talks to the logger at a time. The current exporter must be
  stopped while this one runs.
- Go, no cgo, MIT license. No code is copied from the unlicensed exporter.
- The repository will be public: no real addresses, serial numbers or passwords in
  code, fixtures, docs or logs committed to it.
- CI pins every action, runner, image and tool to an exact version.

## Reference: what the current exporter teaches

`Kamikadzerr/deye-exporter` at commit `639cce6` was read in full. Its behaviour and the
register facts are the starting point; the code is written anew because it has no license.

Kept, because it is right:

- The device identifies itself before anything is decoded; a wrong register map reads
  successfully and yields plausible nonsense.
- Register 54 states the step of the AC power registers (1 W or 10 W). It can change with
  a firmware update, so it is read in every poll and applied to the values of that poll.
- A snapshot is complete or discarded; any transport error drops the connection.
- Firmware versions are exposed and a change is logged.
- Liveness and readiness are separate; readiness follows data age, not the last poll.

Changed:

| Current exporter | This one |
|---|---|
| PV inputs 1 and 2 only | Inputs 1 to 3 |
| Exits if the logger is unreachable at startup | Serves `/metrics` with `deye_up 0` and keeps trying |
| Averages 3 samples: 15 s delay, and a grid loss shows as invented intermediate voltages | Publishes the latest reading; smoothing belongs in PromQL |
| Mutates registered gauges on each scrape, two expiry timers | Immutable snapshot, const metrics, one age check |
| Every register, settings included, every 5 s | Fast group for measurements, slow group for settings |
| Context does not reach network reads | Every read is cancellable |
| Lifetime energy exposed as gauges | Counters |
| Six alarm and fault registers OR-ed into one mask | One series per register |
| No range checks | Implausible values dropped and counted |
| Transport library can write registers | Read-only client |
| Logs the logger serial | Never logged |
| `latest` image, floating CI versions | Everything pinned |

Time of Use is mislabelled there. Checked against live values and the schedule on the
inverter: slot times are start times, not end times; slot power is in watts, not percent;
the slot "enabled" flag is permission to charge from the grid.

## Approaches considered

| Approach | Trade-off |
|---|---|
| One service for Deye and Bluetti | One panel from one process, but brings BLE, cgo on macOS and host-only deployment into a simple network exporter |
| **Deye-only exporter (chosen)** | Small, runs in any container on the LAN; Bluetti will need its own exporter, joined in Grafana |
| Keep the current exporter | No work, but no PV3 and no license to change it |

Chosen by the owner: Deye first, Bluetti later and separately.

For the transport, `404GamerNotFound/solarman-go` (MIT) was considered. It is a few
months old, has a single maintainer and implements register writes. A small in-house
client that only knows function 0x03 makes accidental writes impossible.

## Architecture

```
logger  :8899 <- solarman --+
                            +-- deye <- poller -> snapshot -> metrics -> /metrics
gateway :502  <- modbustcp -+                                            /healthz
                 (later)                                                 /readyz
```

| Package | Responsibility | Depends on |
|---|---|---|
| `internal/modbus` | Function 0x03 request and reply (PDU), exceptions as typed errors | stdlib |
| `internal/solarman` | V5 framing, RTU address and CRC, timeouts, one connection | `modbus` |
| `internal/modbustcp` (later) | MBAP header, transaction matching, one connection | `modbus` |
| `internal/deye` | Profile (register table, blocks), decoding, range checks, device identification | a one-method register reader interface |
| `internal/poller` | Poll loop, reconnect with backoff, latest snapshot | `deye` |
| `internal/metrics` | Custom Prometheus collector over the snapshot | `poller`, client_golang |
| `internal/config` | Environment variables and flags, validation | stdlib |
| `main.go` | Wiring, HTTP server, graceful shutdown | all |

### Transport

- `deye` defines the interface it needs: read a range of holding registers with a
  context, and close. Nothing above it knows which transport is in use.
- `main` picks the transport from `DEYE_TRANSPORT`. v0.1 accepts only `solarman`;
  adding Modbus TCP means one package, one case there and its default port.
- `internal/modbus` can build only function 0x03, so every transport is read-only.
- One shared set of transport tests (disconnect, timeout, late reply, exception,
  cancellation) runs against each implementation.
- The Solarman client checks the V5 checksum, logger serial, sequence number, Modbus CRC, unit,
  function and byte count.
- Frames that are not the reply to the current request (heartbeats, late replies)
  are skipped until the request deadline.
- Any transport or framing error closes the connection; the next poll redials. A
  connection the device closed while idle is reopened at once, within the same poll.
  Modbus exceptions are returned as typed errors.

### Polling

- Background loop, every 10 s by default, independent of scrapes.
- Fast group, every poll: registers 54-114 and 150-194. A snapshot is published only
  when both reads succeed, so all values belong to the same poll. Register 54 is read
  again at the end: if it changed in between, the poll fails.
- Slow group, at startup and every 5 min: identity 0-23, settings 200-286, BMS limits
  and external meter 312-326. It runs in the same loop, never in parallel. Its failure is logged and does
  not affect measurements; its values expire after 15 min.
- On failure: exponential backoff with jitter, capped at 60 s.
- The snapshot expires after 30 s by default. The inverter series then disappear
  and `deye_up` becomes 0.
- Startup reads register 0 (device type) and 16-17 (rated power, 0.1 W, low word
  first). Accepted are types 0x0003 and 0x0300 below 12 kW. An unreachable logger, an
  unknown type or an implausible rating is retried forever: a restarting inverter answers
  with garbage. Another known model makes the process exit with a clear error, unless a
  supported inverter was identified before.
- A lifetime counter never returns to 0 once it has counted. A first reading of 0, or any
  other drop, is published only after it has lasted 5 minutes. So is a rise faster than
  50 kW since the last accepted reading.
- Identity is checked again after every reconnect, since an update may have happened.

### Registers

Decimal holding-register addresses. 32-bit values are low word first. "s" = signed.

| Register | Metric | Scale |
|---|---|---|
| 109, 111, 113 | `deye_pv_voltage_volts{string="1\|2\|3"}` | 0.1 |
| 110, 112, 114 | `deye_pv_current_amperes{string}` | 0.1 |
| 186, 187, 188 | `deye_pv_power_watts{string}` | 1 |
| 150 | `deye_grid_voltage_volts` | 0.1 |
| 79 | `deye_grid_frequency_hertz` | 0.01 |
| 169 s | `deye_grid_power_watts` (positive = import) | 1 |
| 175 s | `deye_inverter_power_watts` | 1 |
| 178 s | `deye_load_power_watts` | 1 |
| 182 | `deye_battery_temperature_celsius` | (x - 1000) * 0.1 |
| 183 | `deye_battery_voltage_volts` | 0.01 |
| 184 | `deye_battery_soc_percent` | 1 |
| 190 s | `deye_battery_power_watts` (negative = charging) | 1 |
| 191 s | `deye_battery_current_amperes` (negative = charging) | 0.01 |
| 91 s | `deye_ac_temperature_celsius` | (x - 1000) * 0.1 |
| 157, 192 | `deye_load_voltage_volts`, `deye_load_frequency_hertz` | 0.1, 0.01 |
| 160, 164 s | `deye_grid_current_amperes`, `deye_inverter_current_amperes` | 0.01 |
| 167 s, 170 s | `deye_grid_ct_power_watts{ct="internal\|external"}` | 1 |
| 166 | `deye_generator_port_power_watts` (input, or output to a smart load) | 1 |
| 194 | `deye_grid_connected` (grid relay; 0 open, 1 closed) | 1 |
| 101-106 | `deye_alarm_bits{register}`: raw bit mask per register | 1 |
| 72-73 | `deye_battery_charge_kwh_total` | 0.1 |
| 74-75 | `deye_battery_discharge_kwh_total` | 0.1 |
| 78, 80 | `deye_grid_import_kwh_total` (79 sits between the words) | 0.1 |
| 81-82 | `deye_grid_export_kwh_total` | 0.1 |
| 85-86 | `deye_load_kwh_total` | 0.1 |
| 96-97 | `deye_pv_kwh_total` | 0.1 |
| 70, 71 | `deye_battery_charge_today_kwh`, `deye_battery_discharge_today_kwh` | 0.1 |
| 76, 77 | `deye_grid_import_today_kwh`, `deye_grid_export_today_kwh` | 0.1 |
| 84, 108 | `deye_load_today_kwh`, `deye_pv_today_kwh` | 0.1 |

When register 54 reads 10, registers 167, 169, 170 and 178 scale by 10 and register 191
by 0.1. A reading of 0 or 1 keeps the table above; any other value fails the poll.

Slow group:

| Register | Metric |
|---|---|
| 204 | `deye_battery_capacity_ampere_hours` |
| 210, 211 | `deye_battery_max_charge_current_amperes`, `..._max_discharge_current_amperes` |
| 217, 218, 219 | `deye_battery_soc_threshold_percent{threshold="shutdown\|restart\|low"}` |
| 312, 313 | `deye_bms_charge_voltage_limit_volts`, `..._discharge_voltage_limit_volts` (0.01; 0 = absent) |
| 314, 315 | `deye_bms_charge_current_limit_amperes`, `..._discharge_current_limit_amperes` |
| 248 bit 0 | `deye_tou_enabled` |
| 250-255 | `deye_tou_slot_start_seconds{slot}` (HHMM converted to seconds after midnight) |
| 256-261 | `deye_tou_slot_power_watts{slot}` |
| 268-273 low byte | `deye_tou_slot_soc_percent{slot}` |
| 274-279 bit 0 | `deye_tou_slot_grid_charge{slot}` |
| 200, 213, 235, 244, 247, 286, 326 bit 0 | `deye_setting_info{setting,value}` |
| 10-14 | `deye_firmware_info{component,version}` |

An outage is a normal state: grid voltage 0 and relay open. Voltage with an open relay
means that the grid is back and the inverter has not reconnected yet. The dashboard shows
the three states; there is no alert on the relay.

Register 170 (external CT) is left out while warning W04, bit 3 of register 101, is set: the
external meter does not answer and the register reads 0.

Lifetime energy is a counter; `today` values are gauges that reset at the inverter's
midnight. Register 90 (DC temperature) is left out: it reads -24.5 C here.

A value outside its plausible range is dropped from that snapshot and counted. Zero
grid voltage and frequency are valid: they are what an outage looks like.

PV3 registers match the `ha-solarman` map but have not been verified on this
inverter. The open risk: on a model with two MPPTs and several terminals per tracker,
the third terminal would be reported under PV1 or PV2 and the PV3 registers would stay
empty. A raw daylight read of registers 18, 109-114 and 186-189 settles this as soon
as the transport works. If PV3 is empty, the PV part of this design is revised with
the owner before v0.1.0.

### Exporter metrics

`deye_up`, `deye_last_success_timestamp_seconds`, `deye_poll_duration_seconds`,
`deye_polls_total{result}`, `deye_invalid_values_total{field}`,
`deye_device_info{type,rated_power_watts}`, `deye_exporter_build_info`.

### HTTP

- `/metrics` always answers, also when the inverter is down.
- `/healthz` reports only that the process is alive. It ignores inverter state, so an
  orchestrator does not restart the exporter because of a power cut.
- `/readyz` is 200 while a fresh snapshot exists.

### Configuration

| Variable | Default |
|---|---|
| `DEYE_TRANSPORT` | `solarman` |
| `DEYE_ADDR` | required, `host[:port]`; the default port follows the transport, 8899 |
| `DEYE_LOGGER_SERIAL` | required for `solarman` (logger serial, not inverter serial) |
| `DEYE_MODBUS_ID` | 1 |
| `DEYE_POLL_INTERVAL` | 10s |
| `DEYE_STALE_AFTER` | 30s, must exceed the poll interval |
| `DEYE_LISTEN_ADDR` | `:9105`, the port the current exporter uses |
| `DEYE_LOG_LEVEL` | info |

Each has a matching flag; flags win. Logs are structured and never contain the serial.

## Sample stack

`deploy/` holds a docker-compose file with the exporter, Prometheus and Grafana, all
pinned, plus a provisioned dashboard and Grafana alert rules:

- grid lost: grid voltage below 100 V for 1 minute;
- low battery: SOC below 20 % for 5 minutes;
- inverter not responding: `deye_up == 0` or no data for 5 minutes.

Delivery (contact point) is configured by the user in Grafana. Grid alerts work only
if the router, logger and monitoring host stay powered during an outage.

## Testing

- `solarman`: frames built in tests, a fake TCP logger covering fragmented, corrupt,
  late and foreign frames, disconnects and timeouts.
- `deye`: table tests from raw registers to values, signs, ranges, 32-bit order.
- `poller` and `metrics`: controlled clock; expiry, recovery, exact `/metrics` text.
- Time-dependent tests use the standard `testing/synctest`.
- Internal packages keep at least 80 % coverage, as in `vth`.

## Delivery

CI, linting, security scans and "Cut release" follow `vth`. Releases publish Linux,
macOS and Windows archives and a linux/amd64 + linux/arm64 image to GHCR. No Homebrew,
deb or rpm. `vth` builds no image, so the GHCR job is new.

## Stages and acceptance

1. **Transport and registers.** Tests pass; one read-only run returns real values,
   including the raw PV registers at the first daylight opportunity.
2. **Metrics.** `docs/migration.md` maps every old metric to the new one. Take the current exporter's values, stop it, start this one: lifetime
   counters agree within 0.2 kWh and SOC within 1 %; power balance (inverter + grid
   vs load) holds within 5 % or 30 W.
3. **PV3 in daylight.** PV3 power and voltage agree with the inverter screen.
4. **Stack and release.** Dashboard and alerts work; the logger is unplugged and
   recovers unaided; a 24-hour run has no hang; then v0.1.0.

Live checks run from the owner's Mac, where the current exporter is a Docker container.
It is stopped for each short check and started again afterwards; it is stopped for good
only after stage 3. The owner reads the inverter screen and unplugs the logger.

The module path is `github.com/devops247-online/deye-go-exporter`. Creating the GitHub
repository, pushing and releasing each need the owner's explicit go-ahead.

## Left to the builder

File split inside packages, exact plausible ranges, histogram buckets, dashboard
layout, and the container base image (minimal, non-root, pinned by digest).
