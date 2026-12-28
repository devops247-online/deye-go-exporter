# Dashboard and alerts

The exporter, Prometheus and Grafana on one host:

```sh
cp .env.example .env    # fill in the address, the serial number and a Grafana password
docker compose up -d
```

| | |
|---|---|
| Grafana | <http://localhost:3000>, user `admin` |
| Prometheus | <http://localhost:9090>, keeps 2 years of data |
| Exporter | <http://localhost:9105/metrics> |

All three ports are open on this host only. To reach Grafana from other devices, change its line
under `ports` in `compose.yaml`; put HTTPS in front of it if the network is not yours alone.

## Dashboard

"Deye inverter" opens as the home page: current power, inverter losses, grid and inverter voltage, power flow, solar inputs, battery, grid state,
energy per hour, the Time of Use schedule, temperatures, alarms and inverter settings.

To use it in your own Grafana, import [`grafana/dashboards/deye.json`](grafana/dashboards/deye.json).
It expects a Prometheus data source with the UID `prometheus`.

## Alerts

| Alert | Condition |
|---|---|
| Grid lost | grid voltage below 100 V for 1 minute |
| Battery low | charge below 20 % for 5 minutes |
| Inverter not responding | no fresh data for 5 minutes |

**They are not delivered anywhere yet.** Choose where to send them in Grafana, under Alerting >
Contact points, and use that contact point in the default notification policy.

"Grid lost" means that the house runs on the battery; it is not a fault. If outages are common where
you live, raise its `for` in [`rules.yaml`](grafana/provisioning/alerting/rules.yaml) or remove it.
A message can leave during an outage only if the router, the logger and this host have backup power.

An alert that is firing keeps firing when the data disappears, instead of reporting a recovery.
