# P-Score Demo

A small Go backend computes a P-Score and a React frontend displays it.

## Structure

- `backend/` - Go API server with the scoring logic
- `frontend/` - React UI built with Vite
- `pscore_pipeline.py` - existing Python reference implementation

## Backend

```bash
cd backend
go run .
```

The backend listens on port `8081` by default. Set `PORT` if you want another port.

API endpoints:

- `GET /api/health`
- `GET /api/sample`
- `POST /api/prometheus`
- `POST /api/score`

## Configuration

The backend reads scoring and Prometheus query defaults from environment variables.

Useful variables:

- `PSCORE_PROMETHEUS_URL`
- `PSCORE_CPU_MCORES_CAPACITY`
- `PSCORE_MEMORY_MB_CAPACITY`
- `PSCORE_RPS_CAPACITY`
- `PSCORE_LATENCY_BUDGET_MS`
- `PSCORE_ERROR_BUDGET_PCT`
- `PSCORE_ELASTICITY_THRESHOLD_S`
- `PSCORE_PROM_CPU_QUERY`
- `PSCORE_PROM_MEMORY_QUERY`
- `PSCORE_PROM_RPS_QUERY`
- `PSCORE_PROM_LATENCY_QUERY`
- `PSCORE_PROM_ERROR_QUERY`
- `PSCORE_PROM_HPA_TRIGGER_QUERY`
- `PSCORE_PROM_POD_LAG_QUERY`

## Frontend

```bash
cd frontend
npm install
npm run dev
```

The frontend proxies `/api` requests to `http://localhost:8081`.

To use a live Prometheus endpoint, open the frontend and paste the Prometheus query URL into the `Prometheus URL` field, then click `Load from Prometheus`.

You can also use the manual metrics panel to calculate a score directly from entered values.
