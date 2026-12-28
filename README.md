# deye-go-exporter

Prometheus exporter for single-phase Deye hybrid inverters. It reads the inverter over the
local network through its Solarman data logger: no cloud, and no way to change a setting,
because the only Modbus function it implements is "read holding registers".

- All three PV inputs, grid, load, battery, BMS limits, energy counters, alarms and the
  Time of Use schedule.
- Old data is never shown as current: when the inverter stops answering, its series
  disappear and `deye_up` becomes 0.
- Starts and keeps running without the inverter, and reconnects by itself.

## Supported inverters

Low-voltage single-phase hybrids below 12 kW (SUN-*-SG0xLP1), tested on an 8 kW unit. The
exporter identifies the inverter first and refuses models it cannot decode, whose registers
would otherwise read as plausible nonsense.

## Run

You need the logger's IP address and **its** serial number (on its label, or on its status
page `http://<logger>/status.html`), not the inverter's.

```sh
docker run -d --name deye-go-exporter --restart unless-stopped \
  -e DEYE_ADDR=192.0.2.10 -e DEYE_LOGGER_SERIAL=1234567890 \
  -p 127.0.0.1:9105:9105 \
  ghcr.io/devops247-online/deye-go-exporter:<version>

curl http://127.0.0.1:9105/metrics
```

`deploy/` has a complete stack with Prometheus, a Grafana dashboard and alerts.

The logger copes badly with several clients. Stop other software that polls port 8899.

## Settings

Each variable has a flag, for example `-poll-interval`; flags win.

| Variable | Default | |
|---|---|---|
| `DEYE_ADDR` | required | logger address, `host[:port]`; the port defaults to 8899 |
| `DEYE_LOGGER_SERIAL` | required | serial number of the logger |
| `DEYE_TRANSPORT` | `solarman` | the only one so far; Modbus TCP is planned |
| `DEYE_MODBUS_ID` | `1` | Modbus ID of the inverter |
| `DEYE_POLL_INTERVAL` | `10s` | time between readings |
| `DEYE_STALE_AFTER` | `30s` | age at which readings are no longer published |
| `DEYE_LISTEN_ADDR` | `:9105` | HTTP address; there is no authentication, keep it on a trusted network |
| `DEYE_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

`-probe` reads the inverter once and prints raw registers next to decoded values.

## Endpoints

- `/metrics`
- `/healthz`: 200 while the process runs, whatever the inverter does
- `/readyz`: 200 while fresh inverter data is available

## Reading the metrics

Power is in watts, positive for grid import and battery discharge. `*_kwh_total` are lifetime
counters; `*_today_kwh` restart at the inverter's midnight. Settings and firmware versions are
read every 5 minutes, everything else on every poll.

An outage is not an error: `deye_grid_voltage_volts` and `deye_grid_connected` read 0 and
everything else goes on. Voltage while `deye_grid_connected` is 0 means that the grid is back
and the inverter has not reconnected yet. `deye_setting_info` records modes such as the work
mode, so a changed setting stays visible in the history.

Implausible values are dropped and counted in `deye_invalid_values_total`. If a firmware
update changes a scale, voltage times current no longer matches power: please report it.

Coming from `Kamikadzerr/deye-exporter`? See [docs/migration.md](docs/migration.md).

## Development

```sh
make test lint security
```

The design is in [docs/design](docs/design).

## Acknowledgements

Register meanings come from [davidrapan/ha-solarman](https://github.com/davidrapan/ha-solarman)
and the behaviour of [Kamikadzerr/deye-exporter](https://github.com/Kamikadzerr/deye-exporter).
The code is written from scratch.

## License

[MIT](LICENSE)
