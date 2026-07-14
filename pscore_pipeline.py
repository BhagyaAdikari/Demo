from __future__ import annotations

import argparse
import json
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import asdict, dataclass
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Dict, Iterable, Optional, Protocol


@dataclass(frozen=True)
class RawMetrics:
    timestamp: str
    cpu_mcores: float
    memory_mb: float
    total_rps: float
    p95_latency_ms: float
    error_rate_pct: float
    deployment_version: str
    average_past_latency_ms: Optional[float] = None
    hpa_trigger_time_s: Optional[float] = None
    pod_spinup_lag_s: Optional[float] = None


@dataclass(frozen=True)
class NormalizedMetrics:
    cpu_pressure: float
    memory_pressure: float
    traffic_pressure: float
    latency_pressure: float
    error_pressure: float
    elasticity_pressure: float


@dataclass(frozen=True)
class PScoreResult:
    timestamp: str
    deployment_version: str
    p_score: float
    tier: str
    normalized_metrics: NormalizedMetrics
    raw_metrics: RawMetrics
    score_breakdown: Dict[str, float]
    recommendations: list[str]

    def to_dict(self) -> Dict[str, Any]:
        return {
            "timestamp": self.timestamp,
            "deployment_version": self.deployment_version,
            "p_score": self.p_score,
            "tier": self.tier,
            "normalized_metrics": asdict(self.normalized_metrics),
            "raw_metrics": asdict(self.raw_metrics),
            "score_breakdown": self.score_breakdown,
            "recommendations": self.recommendations,
        }


class MetricCollector(Protocol):
    def collect(self) -> RawMetrics:
        raise NotImplementedError


class StaticMetricCollector:
    def __init__(self, metrics: RawMetrics) -> None:
        self._metrics = metrics

    def collect(self) -> RawMetrics:
        return self._metrics


class FileMetricCollector:
    def __init__(self, file_path: Path) -> None:
        self._file_path = file_path

    def collect(self) -> RawMetrics:
        payload = json.loads(self._file_path.read_text(encoding="utf-8"))
        return RawMetrics(
            timestamp=payload.get("timestamp", current_timestamp()),
            cpu_mcores=float(payload["cpu_mcores"]),
            memory_mb=float(payload["memory_mb"]),
            total_rps=float(payload["total_rps"]),
            p95_latency_ms=float(payload["p95_latency_ms"]),
            error_rate_pct=float(payload["error_rate_pct"]),
            deployment_version=str(payload.get("deployment_version", "unknown")),
            average_past_latency_ms=maybe_float(payload.get("average_past_latency_ms")),
            hpa_trigger_time_s=maybe_float(payload.get("hpa_trigger_time_s")),
            pod_spinup_lag_s=maybe_float(payload.get("pod_spinup_lag_s")),
        )


class PrometheusMetricCollector:
    def __init__(
        self,
        base_url: str,
        queries: Dict[str, str],
        deployment_version: str = "unknown",
        bearer_token: str | None = None,
    ) -> None:
        self._base_url = base_url.rstrip("/")
        self._queries = queries
        self._deployment_version = deployment_version
        self._bearer_token = bearer_token

    def collect(self) -> RawMetrics:
        values = {name: self._query_scalar(query) for name, query in self._queries.items()}
        return RawMetrics(
            timestamp=current_timestamp(),
            cpu_mcores=values["cpu_mcores"],
            memory_mb=values["memory_mb"],
            total_rps=values["total_rps"],
            p95_latency_ms=values["p95_latency_ms"],
            error_rate_pct=values["error_rate_pct"],
            deployment_version=self._deployment_version,
            average_past_latency_ms=values.get("average_past_latency_ms"),
            hpa_trigger_time_s=values.get("hpa_trigger_time_s"),
            pod_spinup_lag_s=values.get("pod_spinup_lag_s"),
        )

    def _query_scalar(self, query: str) -> float:
        # Base URL එක කෙලින්ම api path එකටම mapping කර ඇති බැවින් මෙතනදී සෘජුවම query එක එකතු කරයි
        endpoint = f"{self._base_url}?{urllib.parse.urlencode({'query': query})}"
        print(f"[DEBUG] Fetching metric from: {endpoint}")
        
        request = urllib.request.Request(endpoint)
        request.add_header("Accept", "application/json")
        if self._bearer_token:
            request.add_header("Authorization", f"Bearer {self._bearer_token}")

        try:
            with urllib.request.urlopen(request, timeout=10) as response:
                payload = json.loads(response.read().decode("utf-8"))
        except urllib.error.URLError as exc:
            raise RuntimeError(f"Failed to query Prometheus at {self._base_url}: {exc}") from exc

        if payload.get("status") != "success":
            raise RuntimeError(f"Prometheus query failed for {query!r}: {payload}")

        result = payload.get("data", {}).get("result", [])
        if not result:
            return 0.0

        value = result[0].get("value", [None, None])[1]
        if value is None:
            return 0.0
        return float(value)


@dataclass(frozen=True)
class NormalizationConfig:
    cpu_mcores_capacity: float = 1000.0
    memory_mb_capacity: float = 4096.0
    rps_capacity: float = 1000.0
    latency_budget_ms: float = 250.0
    error_budget_pct: float = 5.0
    elasticity_threshold_s: float = 30.0


class MetricNormalizer:
    def __init__(self, config: NormalizationConfig | None = None) -> None:
        self._config = config or NormalizationConfig()

    def normalize(self, metrics: RawMetrics) -> NormalizedMetrics:
        elasticity_pressure = self._elasticity_pressure(metrics)
        return NormalizedMetrics(
            cpu_pressure=clamp01(metrics.cpu_mcores / self._config.cpu_mcores_capacity),
            memory_pressure=clamp01(metrics.memory_mb / self._config.memory_mb_capacity),
            traffic_pressure=clamp01(metrics.total_rps / self._config.rps_capacity),
            latency_pressure=clamp01(metrics.p95_latency_ms / self._config.latency_budget_ms),
            error_pressure=clamp01(metrics.error_rate_pct / self._config.error_budget_pct),
            elasticity_pressure=elasticity_pressure,
        )

    def _elasticity_pressure(self, metrics: RawMetrics) -> float:
        if metrics.hpa_trigger_time_s is None or metrics.pod_spinup_lag_s is None:
            return 0.0
        total_scaling_delay = metrics.hpa_trigger_time_s + metrics.pod_spinup_lag_s
        return clamp01(total_scaling_delay / self._config.elasticity_threshold_s)


class PScoreCalculator:
    def __init__(self) -> None:
        self._weights = {
            "cpu_pressure": 0.24,
            "memory_pressure": 0.16,
            "traffic_pressure": 0.10,
            "latency_pressure": 0.25,
            "error_pressure": 0.15,
            "elasticity_pressure": 0.10,
        }

    def compute(self, normalized: NormalizedMetrics) -> tuple[float, Dict[str, float]]:
        weighted_penalty = sum(
            getattr(normalized, field) * weight for field, weight in self._weights.items()
        )
        p_score = round(clamp01(1.0 - weighted_penalty) * 100.0, 2)
        score_breakdown = {
            field if field != "elasticity_pressure" else "elasticity_weight": round(weight, 4)
            for field, weight in self._weights.items()
        }
        score_breakdown["elasticity_score"] = round(clamp01(1.0 - normalized.elasticity_pressure), 4)
        score_breakdown["elasticity_penalty"] = round(normalized.elasticity_pressure, 4)
        return p_score, score_breakdown


class TierMapper:
    def map(self, p_score: float) -> str:
        if p_score < 40:
            return "Initial"
        if p_score < 65:
            return "Developing"
        if p_score < 85:
            return "Mature"
        return "Optimized"


class RecommendationEngine:
    def recommend(self, raw: RawMetrics, normalized: NormalizedMetrics, p_score: float) -> list[str]:
        recommendations: list[str] = []
        if normalized.cpu_pressure >= 0.8:
            recommendations.append("Scale CPU-bound services or reduce compute hotspots.")
        if normalized.memory_pressure >= 0.8:
            recommendations.append("Review memory growth and container memory limits.")
        if normalized.latency_pressure >= 0.75:
            recommendations.append("Investigate slow handlers, downstream latency, and cache misses.")
        if normalized.error_pressure >= 0.4:
            recommendations.append("Inspect error logs, retries, and timeout handling.")
        if normalized.traffic_pressure >= 0.85:
            recommendations.append("Validate autoscaling behavior under current request volume.")
        if normalized.elasticity_pressure >= 0.6:
            recommendations.append("Reduce HPA reaction time and pod cold-start lag to improve elasticity.")
        if p_score < 65:
            recommendations.append(f"Deployment {raw.deployment_version} is below the target health threshold.")
        if not recommendations:
            recommendations.append("System is stable; continue monitoring the current performance envelope.")
        return recommendations


class PScorePipeline:
    def __init__(
        self,
        collector: MetricCollector,
        normalizer: MetricNormalizer | None = None,
        calculator: PScoreCalculator | None = None,
        tier_mapper: TierMapper | None = None,
        recommendation_engine: RecommendationEngine | None = None,
    ) -> None:
        self._collector = collector
        self._normalizer = normalizer or MetricNormalizer()
        self._calculator = calculator or PScoreCalculator()
        self._tier_mapper = tier_mapper or TierMapper()
        self._recommendation_engine = recommendation_engine or RecommendationEngine()

    def run(self) -> PScoreResult:
        raw_metrics = self._collector.collect()
        normalized_metrics = self._normalizer.normalize(raw_metrics)
        p_score, score_breakdown = self._calculator.compute(normalized_metrics)
        tier = self._tier_mapper.map(p_score)
        recommendations = self._recommendation_engine.recommend(raw_metrics, normalized_metrics, p_score)
        return PScoreResult(
            timestamp=raw_metrics.timestamp,
            deployment_version=raw_metrics.deployment_version,
            p_score=p_score,
            tier=tier,
            normalized_metrics=normalized_metrics,
            raw_metrics=raw_metrics,
            score_breakdown=score_breakdown,
            recommendations=recommendations,
        )


def current_timestamp() -> str:
    return datetime.now(timezone.utc).isoformat()


def maybe_float(value: Any) -> Optional[float]:
    if value is None or value == "":
        return None
    return float(value)


def clamp01(value: float) -> float:
    return max(0.0, min(1.0, value))


def build_collector_from_args(args: argparse.Namespace) -> MetricCollector:
    # Prometheus URL එකක් තිබේ නම් සහ sample/input flags සක්‍රීය නැත්නම් පමණක් එය ක්‍රියාත්මක කරන්න
    if args.prometheus_url and not (args.sample or args.input):
        queries = {
            "cpu_mcores": args.cpu_query,
            "memory_mb": args.memory_query,
            "total_rps": args.rps_query,
            "p95_latency_ms": args.latency_query,
            "error_rate_pct": args.error_query,
        }
        if args.average_latency_query:
            queries["average_past_latency_ms"] = args.average_latency_query
        if args.hpa_trigger_time_query:
            queries["hpa_trigger_time_s"] = args.hpa_trigger_time_query
        if args.pod_spinup_lag_query:
            queries["pod_spinup_lag_s"] = args.pod_spinup_lag_query
        return PrometheusMetricCollector(
            base_url=args.prometheus_url,
            queries=queries,
            deployment_version=args.deployment_version,
            bearer_token=args.prometheus_token,
        )
    if args.input:
        return FileMetricCollector(Path(args.input))
    
    # වෙනත් කිසිවක් නැත්නම් ඩිෆෝල්ට් ලෙස Static Sample එකක් දෙන්න
    return StaticMetricCollector(
        RawMetrics(
            timestamp=current_timestamp(),
            cpu_mcores=620.0,
            memory_mb=1824.0,
            total_rps=430.0,
            p95_latency_ms=180.0,
            error_rate_pct=1.8,
            deployment_version="v2.2.0",
            average_past_latency_ms=165.0,
            hpa_trigger_time_s=4.5,
            pod_spinup_lag_s=8.0,
        )
    )


def parse_args(argv: Optional[Iterable[str]] = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="P-Score pipeline with performance and elasticity scoring")
    
    # URL එක කෙලින්ම api endpoint එකට (/api/v1/query) point කරන ලදී.
    parser.add_argument("--prometheus-url", default="https://demo.prometheus.io/api/v1/query", help="Base URL for the Prometheus HTTP API")
    parser.add_argument("--prometheus-token", help="Bearer token for Prometheus authentication")
    parser.add_argument("--deployment-version", default="live-demo", help="Deployment version label for live Prometheus data")
    
    # Demo Server එකට ගැලපෙන standard queries
    parser.add_argument("--cpu-query", default="sum(node_cpu_seconds_total{mode='user'})", help="Prometheus query for CPU mcores")
    parser.add_argument("--memory-query", default="sum(node_memory_Active_bytes) / 1024 / 1024", help="Prometheus query for memory MB")
    parser.add_argument("--rps-query", default="sum(rate(promhttp_metric_handler_requests_total[5m]))", help="Prometheus query for requests per second")
    parser.add_argument("--latency-query", default="sum(rate(prometheus_http_request_duration_seconds_sum[5m])) / default(sum(rate(prometheus_http_request_duration_seconds_count[5m])), 1) * 1000", help="Prometheus query for latency")
    parser.add_argument("--error-query", default="100 * sum(rate(prometheus_http_requests_total{code=~'5..'}[5m])) / default(sum(rate(prometheus_http_requests_total[5m])), 1)", help="Prometheus query for error rate")
    
    parser.add_argument("--average-latency-query", help="Optional Prometheus query for average past latency in milliseconds")
    parser.add_argument("--hpa-trigger-time-query", help="Optional Prometheus query for HPA trigger time in seconds")
    parser.add_argument("--pod-spinup-lag-query", help="Optional Prometheus query for pod spin-up lag in seconds")
    parser.add_argument("--input", help="Path to a JSON file containing raw metrics")
    parser.add_argument("--sample", action="store_true", help="Use the built-in sample metrics")
    parser.add_argument("--pretty", action="store_true", help="Pretty-print the output JSON")
    return parser.parse_args(argv)


def run_pipeline(collector: MetricCollector) -> PScoreResult:
    pipeline = PScorePipeline(collector)
    return pipeline.run()


def main(argv: Optional[Iterable[str]] = None) -> int:
    args = parse_args(argv)
    collector = build_collector_from_args(args)
    result = run_pipeline(collector)
    if args.pretty:
        print(json.dumps(result.to_dict(), indent=2, sort_keys=True))
    else:
        print(json.dumps(result.to_dict(), separators=(",", ":"), sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())