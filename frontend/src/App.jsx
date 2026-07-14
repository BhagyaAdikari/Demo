import { useEffect, useMemo, useState } from 'react';

const fallback = {
  p_score: 0,
  tier: 'Loading',
  deployment_version: 'sample',
  normalized_metrics: {},
  raw_metrics: {},
  score_breakdown: {},
  recommendations: [],
};

const initialManualMetrics = {
  timestamp: '',
  cpu_mcores: '620',
  memory_mb: '1824',
  total_rps: '430',
  p95_latency_ms: '180',
  error_rate_pct: '1.8',
  deployment_version: 'manual-demo',
  average_past_latency_ms: '165',
  hpa_trigger_time_s: '4.5',
  pod_spinup_lag_s: '8.0',
};

const normalizedMetricLabels = [
  ['cpu_pressure', 'CPU pressure'],
  ['memory_pressure', 'Memory pressure'],
  ['traffic_pressure', 'Traffic pressure'],
  ['latency_pressure', 'Latency pressure'],
  ['error_pressure', 'Error pressure'],
  ['elasticity_pressure', 'Elasticity pressure'],
];

export default function App() {
  const [result, setResult] = useState(fallback);
  const [status, setStatus] = useState('loading');
  const [error, setError] = useState('');
  const [prometheusUrl, setPrometheusUrl] = useState('http://localhost:9090/api/v1/query');
  const [prometheusToken, setPrometheusToken] = useState('');
  const [manualMetrics, setManualMetrics] = useState(initialManualMetrics);

  function updateManualMetric(field, value) {
    setManualMetrics((current) => ({ ...current, [field]: value }));
  }

  useEffect(() => {
    loadSampleScore();
  }, []);

  async function loadSampleScore() {
    try {
      setStatus('sample');
      setError('');
      const response = await fetch('/api/sample');
      const data = await readJsonResponse(response, 'Failed to load the sample score');
      setResult(data);
    } catch (err) {
      setError(formatError(err, 'Failed to load the sample score'));
    } finally {
      setStatus('idle');
    }
  }

  async function loadManualScore() {
    try {
      setStatus('manual');
      setError('');
      const response = await fetch('/api/score', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
        },
        body: JSON.stringify(buildManualPayload(manualMetrics)),
      });
      const data = await readJsonResponse(response, 'Failed to calculate the manual score');
      setResult(data);
    } catch (err) {
      setError(formatError(err, 'Failed to calculate the manual score'));
    } finally {
      setStatus('idle');
    }
  }

  async function loadPrometheusScore() {
    try {
      setStatus('prometheus');
      setError('');
      const response = await fetch('/api/prometheus', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({
          prometheus_url: prometheusUrl,
          prometheus_token: prometheusToken,
          deployment_version: 'prometheus-live',
        }),
      });
      const data = await readJsonResponse(response, 'Failed to load the Prometheus score');
      setResult(data);
    } catch (err) {
      setError(formatError(err, 'Failed to load the Prometheus score'));
    } finally {
      setStatus('idle');
    }
  }

  const normalizedMetrics = result.normalized_metrics || {};
  const topCards = useMemo(() => [
    { label: 'Deployment', value: result.deployment_version || 'unknown' },
    { label: 'Tier', value: result.tier || 'N/A' },
    { label: 'Latency pressure', value: formatPercent(normalizedMetrics.latency_pressure) },
  ], [normalizedMetrics.latency_pressure, result.deployment_version, result.tier]);

  const isBusy = status !== 'idle' && status !== 'loading';

  return (
    <main className="shell">
      <section className="hero">
        <div>
          <p className="eyebrow">P-Score monitor</p>
          <h1>Backend + Frontend demo</h1>
          <p className="lede">
            Use sample data, paste a Prometheus query URL, or enter raw metrics manually to see how the score changes.
          </p>
        </div>
        <div className="score-card">
          <span className="score-label">Current P-Score</span>
          <strong>{status === 'loading' ? '...' : result.p_score}</strong>
          <span className="tier">{status === 'loading' ? 'Loading' : result.tier}</span>
        </div>
      </section>

      {error ? <p className="error error-banner">{error}</p> : null}

      <section className="panel-grid panel-grid--compact">
        {topCards.map((card) => (
          <article className="panel" key={card.label}>
            <h2>{card.label}</h2>
            <p>{card.value}</p>
          </article>
        ))}
      </section>

      <section className="layout-grid">
        <article className="panel controls">
          <h2>Prometheus source</h2>
          <label>
            Prometheus URL
            <input
              value={prometheusUrl}
              onChange={(event) => setPrometheusUrl(event.target.value)}
              placeholder="http://localhost:9090/api/v1/query"
            />
          </label>
          <label>
            Bearer token
            <input
              value={prometheusToken}
              onChange={(event) => setPrometheusToken(event.target.value)}
              placeholder="Optional token"
              type="password"
            />
          </label>
          <div className="button-row">
            <button type="button" onClick={loadPrometheusScore} disabled={isBusy}>
              Load from Prometheus
            </button>
            <button type="button" className="secondary" onClick={loadSampleScore} disabled={isBusy}>
              Load sample
            </button>
          </div>
        </article>

        <article className="panel controls">
          <h2>Manual metrics</h2>
          <div className="input-grid">
            <NumberField label="CPU mcores" value={manualMetrics.cpu_mcores} onChange={(value) => updateManualMetric('cpu_mcores', value)} />
            <NumberField label="Memory MB" value={manualMetrics.memory_mb} onChange={(value) => updateManualMetric('memory_mb', value)} />
            <NumberField label="Traffic RPS" value={manualMetrics.total_rps} onChange={(value) => updateManualMetric('total_rps', value)} />
            <NumberField label="P95 latency ms" value={manualMetrics.p95_latency_ms} onChange={(value) => updateManualMetric('p95_latency_ms', value)} />
            <NumberField label="Error rate %" value={manualMetrics.error_rate_pct} onChange={(value) => updateManualMetric('error_rate_pct', value)} />
            <NumberField label="Deployment version" value={manualMetrics.deployment_version} onChange={(value) => updateManualMetric('deployment_version', value)} />
            <NumberField label="Average latency ms" value={manualMetrics.average_past_latency_ms} onChange={(value) => updateManualMetric('average_past_latency_ms', value)} />
            <NumberField label="HPA trigger time s" value={manualMetrics.hpa_trigger_time_s} onChange={(value) => updateManualMetric('hpa_trigger_time_s', value)} />
            <NumberField label="Pod spin-up lag s" value={manualMetrics.pod_spinup_lag_s} onChange={(value) => updateManualMetric('pod_spinup_lag_s', value)} />
          </div>
          <div className="button-row">
            <button type="button" onClick={loadManualScore} disabled={isBusy}>
              Calculate manual score
            </button>
          </div>
        </article>
      </section>

      <section className="layout-grid layout-grid--charts">
        <article className="panel">
          <h2>Normalized metrics chart</h2>
          <div className="chart-stack">
            {normalizedMetricLabels.map(([key, label]) => (
              <MetricBar key={key} label={label} value={normalizedMetrics[key]} />
            ))}
          </div>
        </article>

        <article className="panel">
          <h2>Score overview</h2>
          <MetricBar label="P-Score" value={(result.p_score || 0) / 100} suffix="%" accent="score" />
          <div className="mini-grid">
            <SummaryBadge label="Elasticity" value={formatPercent(normalizedMetrics.elasticity_pressure)} />
            <SummaryBadge label="Latency" value={formatPercent(normalizedMetrics.latency_pressure)} />
            <SummaryBadge label="Traffic" value={formatPercent(normalizedMetrics.traffic_pressure)} />
            <SummaryBadge label="Error" value={formatPercent(normalizedMetrics.error_pressure)} />
          </div>
        </article>
      </section>

      <section className="content-grid">
        <article className="panel">
          <h2>Score breakdown</h2>
          <pre>{JSON.stringify(result.score_breakdown, null, 2)}</pre>
        </article>
        <article className="panel">
          <h2>Recommendations</h2>
          <ul>
            {(result.recommendations || []).map((item) => (
              <li key={item}>{item}</li>
            ))}
          </ul>
        </article>
      </section>
    </main>
  );
}

function buildManualPayload(values) {
  return {
    timestamp: values.timestamp || new Date().toISOString(),
    cpu_mcores: toNumber(values.cpu_mcores),
    memory_mb: toNumber(values.memory_mb),
    total_rps: toNumber(values.total_rps),
    p95_latency_ms: toNumber(values.p95_latency_ms),
    error_rate_pct: toNumber(values.error_rate_pct),
    deployment_version: values.deployment_version || 'manual-demo',
    average_past_latency_ms: optionalNumber(values.average_past_latency_ms),
    hpa_trigger_time_s: optionalNumber(values.hpa_trigger_time_s),
    pod_spinup_lag_s: optionalNumber(values.pod_spinup_lag_s),
  };
}

async function readJsonResponse(response, fallbackMessage) {
  const bodyText = await response.text();
  let payload = null;

  if (bodyText) {
    try {
      payload = JSON.parse(bodyText);
    } catch {
      payload = null;
    }
  }

  if (!response.ok) {
    const backendMessage = payload?.error || payload?.message;
    const backendDetail = payload?.detail;
    const message = [backendMessage, backendDetail].filter(Boolean).join(': ') || bodyText || fallbackMessage;
    throw new Error(message);
  }

  return payload;
}

function formatError(error, fallbackMessage) {
  if (error instanceof Error && error.message) {
    return error.message;
  }
  return fallbackMessage;
}

function MetricBar({ label, value, suffix = '', accent = 'default' }) {
  const safeValue = clampNumber(value);
  const width = `${Math.round(safeValue * 100)}%`;
  const displayValue = suffix === '%' ? formatPercent(safeValue) : `${Math.round(safeValue * 100)}${suffix}`;

  return (
    <div className="metric-bar">
      <div className="metric-bar__head">
        <span>{label}</span>
        <strong>{displayValue}</strong>
      </div>
      <div className="metric-bar__track">
        <div className={`metric-bar__fill metric-bar__fill--${accent}`} style={{ width }} />
      </div>
    </div>
  );
}

function SummaryBadge({ label, value }) {
  return (
    <div className="summary-badge">
      <span>{label}</span>
      <strong>{value}</strong>
    </div>
  );
}

function NumberField({ label, value, onChange }) {
  return (
    <label>
      {label}
      <input value={value} onChange={(event) => onChange(event.target.value)} />
    </label>
  );
}

function clampNumber(value) {
  if (typeof value !== 'number' || Number.isNaN(value)) {
    return 0;
  }
  return Math.max(0, Math.min(1, value));
}

function toNumber(value) {
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : 0;
}

function optionalNumber(value) {
  if (value === '' || value === null || value === undefined) {
    return null;
  }
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : null;
}

function formatPercent(value) {
  if (typeof value !== 'number' || Number.isNaN(value)) {
    return 'N/A';
  }
  return `${Math.round(value * 100)}%`;
}
