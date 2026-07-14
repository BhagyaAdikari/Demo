Optimized tool selection

Use Go + Java + Python only where it adds clear value.

A practical split for your P-Score system is:

- Go: telemetry ingestion, metric alignment, scoring API, real-time pipeline, and dashboard backend.
- Java: if you already have JVM-based services or want stronger enterprise integration for the rules engine, trace parsing, or Kubernetes-adjacent backend services.
- Python: anomaly detection and model work, especially Isolation Forest, preprocessing, and synthetic dataset validation.

If you want the cleanest architecture, I would recommend:
- Go for the main service layer and P-Score computation.
- Python for ML/anomaly detection modules.
- Java only if a required existing component or team skillset makes it worth keeping.

That keeps the system fast and maintainable without forcing all logic into one language. If you want, I can turn this into a concrete module breakdown or a project architecture diagram next.

Baseline P-Score pipeline

I have started the baseline P-Score pipeline in [pscore_pipeline.py](pscore_pipeline.py).

What it currently does:

- Collects raw metrics from either built-in sample data, a JSON input file, or a Prometheus HTTP API.
- Normalizes CPU, memory, traffic, latency, and error-rate values into 0 to 1 pressure scores.
- Computes a weighted P-Score on a 0 to 100 scale.
- Maps the score to a maturity tier and returns simple recommendations.

Run it with:

```bash
python pscore_pipeline.py --sample --pretty
```

For live monitoring, use `--prometheus-url` and point the query flags at your Prometheus metrics.