# deye-go-exporter

[![CI](https://github.com/devops247-online/deye-go-exporter/actions/workflows/ci.yml/badge.svg)](https://github.com/devops247-online/deye-go-exporter/actions/workflows/ci.yml)
[![Coverage](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Fdevops247-online%2Fdeye-go-exporter%2Fbadges%2Fcoverage.json)](https://github.com/devops247-online/deye-go-exporter/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/devops247-online/deye-go-exporter)](https://github.com/devops247-online/deye-go-exporter/releases)
[![License](https://img.shields.io/github/license/devops247-online/deye-go-exporter)](LICENSE)

Prometheus exporter for single-phase Deye hybrid inverters. It reads the inverter over your
local network, through the Solarman data logger that is already plugged into it. No cloud
account is involved.

![Grafana dashboard with power flow, solar inputs, battery, grid state and energy per hour](docs/images/dashboard.png)

*The dashboard from [`deploy/`](deploy/README.md), filled with simulated data.*

- **Read-only.** The only Modbus function in the code is "read holding registers", so it cannot
  change a setting of the inverter.
- **Honest about missing data.** When the inverter stops answering, its series disappear and
  `deye_up` becomes 0. Old readings are never shown as current.
- **Made for power cuts.** An outage is a state, not an error. The exporter starts without the
  inverter, keeps running and reconnects by itself.
- **Careful with counters.** Zeros and jumps that a restarting inverter reports are held back,
  so they do not end up in your energy statistics.
- **Small.** One static binary, or a 3 MB image download with nothing else inside, run as an unprivileged user.

It covers all three solar inputs, grid, house load, battery and BMS limits, lifetime and daily
energy, alarms, the Time of Use schedule and the main inverter settings.

## Supported inverters

Low-voltage single-phase hybrids below 12 kW (SUN-*-SG0xLP1). It has been tested on one 8 kW
unit. The exporter asks the inverter what it is and refuses models it cannot decode: their
registers would read fine and give plausible nonsense.

The connection goes through a Solarman V5 logger, usually on TCP port 8899. Modbus TCP is
planned.

## Quick start

You need two things:

- the IP address of the logger;
- the serial number **of the logger**, not of the inverter. It is on the logger's label and on its
  status page, `http://<logger>/status.html`.

Stop other software that polls port 8899 first: the logger copes badly with several clients.

### With Prometheus and Grafana

```sh
git clone https://github.com/devops247-online/deye-go-exporter
cd deye-go-exporter/deploy
cp .env.example .env    # fill in the address, the serial number and a Grafana password
docker compose up -d
```

Open <http://localhost:3000> and sign in as `admin`. See [deploy/README.md](deploy/README.md) for
the dashboard, the alerts and their delivery.

### Only the exporter

```sh
docker run -d --name deye-go-exporter --restart unless-stopped \
  -e DEYE_ADDR=192.0.2.10 -e DEYE_LOGGER_SERIAL=1234567890 \
  -p 127.0.0.1:9105:9105 \
  ghcr.io/devops247-online/deye-go-exporter:<version>

curl http://127.0.0.1:9105/metrics
```

| Tag | |
|---|---|
| `v0.1.0` and so on | a release; it never changes, use it for a permanent installation |
| `latest` | the newest state of `main` that passed all checks; it may be ahead of the last release |

The same image name works everywhere; Docker picks the right build:

| Machine | Build |
|---|---|
| Linux PC or server | `linux/amd64`, `linux/arm64` |
| Raspberry Pi 3, 4, 5 with a 64-bit system | `linux/arm64` |
| Raspberry Pi 2 or newer with a 32-bit system | `linux/arm/v7` |
| Mac with Docker Desktop | `linux/arm64` (Apple silicon), `linux/amd64` (Intel) |

Raspberry Pi 1 and Zero (first generation) are not supported.

Or build it with Go: `make build`.

Then let Prometheus scrape it:

```yaml
scrape_configs:
  - job_name: deye
    static_configs:
      - targets: ["127.0.0.1:9105"]
```

### Check the connection

`-probe` reads the inverter once, prints raw registers next to decoded values and exits:

```sh
DEYE_ADDR=192.0.2.10 DEYE_LOGGER_SERIAL=1234567890 ./deye-go-exporter -probe
```

It hides the inverter's serial number, so the output can go into a bug report.

## Settings

Each variable has a flag, for example `-poll-interval`; flags win.

| Variable | Default | |
|---|---|---|
| `DEYE_ADDR` | required | logger address, `host[:port]`; the port defaults to 8899 |
| `DEYE_LOGGER_SERIAL` | required | serial number of the logger |
| `DEYE_TRANSPORT` | `solarman` | the only one so far |
| `DEYE_MODBUS_ID` | `1` | Modbus ID of the inverter |
| `DEYE_POLL_INTERVAL` | `10s` | time between readings, at least `1s` |
| `DEYE_STALE_AFTER` | `30s` | age at which readings are no longer published |
| `DEYE_LISTEN_ADDR` | `:9105` | HTTP address; there is no authentication, keep it on a trusted network |
| `DEYE_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

## Security

The exporter needs no login or password. Port 8899 of the logger has none: the serial number is
all a client needs.

- **Change the default password of the logger's web page.** The exporter does not use that page, so
  nothing has to be configured here. Note the serial number first: the status page asks for the
  password.
- **That password does not protect port 8899.** Anyone on the network who knows the serial number
  can read the inverter and, with other software, change its settings. Never forward the port to
  the internet, keep guests on another network and, if your router can do it, let only the
  exporter's host reach the logger.
- **Treat the serial number of the logger like a password.** The exporter never writes it to its
  log, its errors or the `-probe` output.
- `/metrics` has no authentication and shows how much power the house uses, which also tells
  whether anyone is at home. The examples here open it on the local host only.

## Endpoints

| Path | |
|---|---|
| `/metrics` | the readings |
| `/healthz` | 200 while the process runs, whatever the inverter does |
| `/readyz` | 200 while fresh inverter data is available, otherwise 503 |

## Documentation

| | |
|---|---|
| [Metrics](docs/metrics.md) | every metric, with signs, units and useful queries |
| [Dashboard and alerts](deploy/README.md) | the ready-made Prometheus and Grafana stack |
| [Troubleshooting](docs/troubleshooting.md) | what to check when there is no data or it looks wrong |
| [How it works](docs/architecture.md) | the parts, the rules they follow, how to add a transport or a model |
| [Migration](docs/migration.md) | moving from Kamikadzerr/deye-exporter |
| [Design](docs/design) | the original decisions and their reasons |

## Development

```sh
make test lint security
```

Tests need no inverter: they talk to a fake logger. `make e2e` builds the image and checks it together
with Prometheus and Grafana; it needs Docker. Please keep real addresses and serial numbers
out of issues, tests and commits.

## Thanks

This project exists thanks to
[**Kamikadzerr/deye-exporter**](https://github.com/Kamikadzerr/deye-exporter). It was the exporter
we ran first, and the inspiration for this one. It taught us to identify the inverter before
decoding anything, to publish a complete reading or none, and to watch for the scales that
firmware updates change. Its notes on the grid relay, the inverter settings and a silent external
meter helped too. If you have a three-phase or a 12-16 kW Deye, use it: it supports models that
this exporter does not. Thank you!

The meaning of many registers comes from
[davidrapan/ha-solarman](https://github.com/davidrapan/ha-solarman), the Solarman integration for
Home Assistant. Thanks to everyone who worked those out and shared them.

The code here is written from scratch, and any mistakes in it are our own.

Not affiliated with Deye or Solarman.

## License

[MIT](LICENSE)
