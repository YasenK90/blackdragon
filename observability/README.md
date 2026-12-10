# BlackDragon observability

Optional stack on top of `docker-compose.yml`. **A plain `docker compose up` is
unchanged** — these services only appear when the overlay is included.

## Run

```bash
docker compose -f docker-compose.yml -f docker-compose.observability.yml up -d
```

| UI | URL |
|---|---|
| Grafana | http://127.0.0.1:3000 |
| Jaeger | http://127.0.0.1:16686 |
| Prometheus | http://127.0.0.1:9090 |

## How it fits

- **Prometheus** scrapes the app's public `/api/metrics` (counts only: tasks,
  findings-by-severity, http requests by bounded route class, uptime). See
  `server/metrics.go`.
- **OTel Collector** receives OTLP traces from the app (the overlay sets
  `OTEL_EXPORTER_OTLP_ENDPOINT`) and exports them to **Jaeger**.
- **Grafana** is provisioned with both Prometheus and Jaeger as datasources.

Without the overlay the app emits no traces (the tracer is a no-op) and
`/api/metrics` still works for any external scraper.

All host ports bind `127.0.0.1` only. The stack joins the base `default` network
(to reach `artex:8787`) and its own `obs` network; it never touches the target or
egress networks.
