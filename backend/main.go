package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type RawMetrics struct {
	Timestamp           string   `json:"timestamp"`
	CPUMcores           float64  `json:"cpu_mcores"`
	MemoryMB            float64  `json:"memory_mb"`
	TotalRPS            float64  `json:"total_rps"`
	P95LatencyMS        float64  `json:"p95_latency_ms"`
	ErrorRatePct        float64  `json:"error_rate_pct"`
	DeploymentVersion   string   `json:"deployment_version"`
	AveragePastLatencyMS *float64 `json:"average_past_latency_ms,omitempty"`
	HpaTriggerTimeS     *float64 `json:"hpa_trigger_time_s,omitempty"`
	PodSpinupLagS       *float64 `json:"pod_spinup_lag_s,omitempty"`
}

type NormalizedMetrics struct {
	CPUPressure        float64 `json:"cpu_pressure"`
	MemoryPressure     float64 `json:"memory_pressure"`
	TrafficPressure    float64 `json:"traffic_pressure"`
	LatencyPressure    float64 `json:"latency_pressure"`
	ErrorPressure      float64 `json:"error_pressure"`
	ElasticityPressure float64 `json:"elasticity_pressure"`
}

type PScoreResult struct {
	Timestamp         string             `json:"timestamp"`
	DeploymentVersion string             `json:"deployment_version"`
	PScore            float64            `json:"p_score"`
	Tier              string             `json:"tier"`
	NormalizedMetrics  NormalizedMetrics  `json:"normalized_metrics"`
	RawMetrics        RawMetrics         `json:"raw_metrics"`
	ScoreBreakdown     map[string]float64 `json:"score_breakdown"`
	Recommendations   []string           `json:"recommendations"`
}

type ScoreRequest struct {
	RawMetrics
}

type PrometheusScoreRequest struct {
	PrometheusURL     string `json:"prometheus_url"`
	PrometheusToken   string `json:"prometheus_token,omitempty"`
	DeploymentVersion string `json:"deployment_version,omitempty"`
}

type ScoringConfig struct {
	CPUMcoresCapacity   float64
	MemoryMBCapacity    float64
	RPSCapacity         float64
	LatencyBudgetMS     float64
	ErrorBudgetPct      float64
	ElasticityThresholdS float64
}

type PrometheusQueries struct {
	CPUMcores        string
	MemoryMB         string
	TotalRPS         string
	P95LatencyMS     string
	ErrorRatePct     string
	HpaTriggerTimeS  string
	PodSpinupLagS    string
}

type AppConfig struct {
	Scoring          ScoringConfig
	PrometheusURL    string
	PrometheusQueries PrometheusQueries
}

type APIErrorResponse struct {
	Error  string `json:"error"`
	Detail string `json:"detail,omitempty"`
}

var sampleMetrics = RawMetrics{
	Timestamp:         "2026-07-14T00:00:00Z",
	CPUMcores:         620,
	MemoryMB:          1824,
	TotalRPS:          430,
	P95LatencyMS:      180,
	ErrorRatePct:      1.8,
	DeploymentVersion: "v2.2.0",
	HpaTriggerTimeS:   floatPtr(4.5),
	PodSpinupLagS:     floatPtr(8.0),
}

var appConfig = loadAppConfig()

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", healthHandler)
	mux.HandleFunc("/api/sample", sampleHandler)
	mux.HandleFunc("/api/prometheus", prometheusHandler)
	mux.HandleFunc("/api/score", scoreHandler)

	port := envOrDefault("PORT", "8081")
	addr := ":" + port

	log.Printf("backend listening on %s", addr)
	if err := http.ListenAndServe(addr, withCORS(mux)); err != nil {
		log.Fatal(err)
	}
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{"status": "ok"})
}

func sampleHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	writeResult(w, computeResult(sampleMetrics))
}

func prometheusHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var req PrometheusScoreRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid JSON body", err.Error())
			return
		}
		prometheusURL := defaultString(req.PrometheusURL, appConfig.PrometheusURL)
		if strings.TrimSpace(prometheusURL) == "" {
			writeAPIError(w, http.StatusBadRequest, "prometheus_url is required", "set prometheus_url in the request or PSCORE_PROMETHEUS_URL in the environment")
			return
		}
		collector := PrometheusCollector{
			BaseURL:           prometheusURL,
			BearerToken:       req.PrometheusToken,
			DeploymentVersion: defaultString(req.DeploymentVersion, "prometheus-live"),
			Queries:           appConfig.PrometheusQueries,
		}
		metrics, err := collector.Collect()
		if err != nil {
			writeAPIError(w, http.StatusBadGateway, "prometheus collection failed", err.Error())
			return
		}
		writeResult(w, computeResult(metrics))
	case http.MethodGet:
		writeResult(w, computeResult(sampleMetrics))
	default:
		methodNotAllowed(w)
	}
}

func scoreHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var req ScoreRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid JSON body", err.Error())
			return
		}
		if req.Timestamp == "" {
			req.Timestamp = "now"
		}
		if req.DeploymentVersion == "" {
			req.DeploymentVersion = "unknown"
		}
		writeResult(w, computeResult(req.RawMetrics))
	case http.MethodGet:
		writeResult(w, computeResult(sampleMetrics))
	default:
		methodNotAllowed(w)
	}
}

type PrometheusCollector struct {
	BaseURL           string
	BearerToken       string
	DeploymentVersion string
	Queries           PrometheusQueries
}

func (c PrometheusCollector) Collect() (RawMetrics, error) {
	queries := map[string]string{
		"cpu_mcores":        c.Queries.CPUMcores,
		"memory_mb":         c.Queries.MemoryMB,
		"total_rps":         c.Queries.TotalRPS,
		"p95_latency_ms":    c.Queries.P95LatencyMS,
		"error_rate_pct":    c.Queries.ErrorRatePct,
		"hpa_trigger_time_s": c.Queries.HpaTriggerTimeS,
		"pod_spinup_lag_s":   c.Queries.PodSpinupLagS,
	}

	values := make(map[string]float64, len(queries))
	for name, query := range queries {
		value, err := c.queryScalar(query)
		if err != nil {
			return RawMetrics{}, fmt.Errorf("prometheus query %s failed: %w", name, err)
		}
		values[name] = value
	}

	return RawMetrics{
		Timestamp:         currentTimestamp(),
		CPUMcores:         values["cpu_mcores"],
		MemoryMB:          values["memory_mb"],
		TotalRPS:          values["total_rps"],
		P95LatencyMS:      values["p95_latency_ms"],
		ErrorRatePct:      values["error_rate_pct"],
		DeploymentVersion: c.DeploymentVersion,
		HpaTriggerTimeS:   floatPtr(values["hpa_trigger_time_s"]),
		PodSpinupLagS:     floatPtr(values["pod_spinup_lag_s"]),
	}, nil
}

func (c PrometheusCollector) queryScalar(query string) (float64, error) {
	endpoint := c.BaseURL + "?query=" + url.QueryEscape(query)
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	if strings.TrimSpace(c.BearerToken) != "" {
		req.Header.Set("Authorization", "Bearer "+c.BearerToken)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := strings.TrimSpace(string(body))
		if detail == "" {
			detail = resp.Status
		}
		return 0, fmt.Errorf("prometheus returned HTTP %d: %s", resp.StatusCode, detail)
	}

	var payload struct {
		Status    string `json:"status"`
		ErrorType string `json:"errorType"`
		Error     string `json:"error"`
		Data      struct {
			Result []struct {
				Value []any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&payload); err != nil {
		return 0, err
	}
	if payload.Status != "success" {
		detail := strings.TrimSpace(payload.Error)
		if payload.ErrorType != "" {
			detail = strings.TrimSpace(payload.ErrorType + ": " + detail)
		}
		if detail == "" {
			detail = "unexpected Prometheus response"
		}
		return 0, fmt.Errorf(detail)
	}
	if len(payload.Data.Result) == 0 {
		return 0, nil
	}
	value := payload.Data.Result[0].Value
	if len(value) < 2 {
		return 0, nil
	}
	metricValue, ok := value[1].(string)
	if !ok || strings.TrimSpace(metricValue) == "" {
		return 0, nil
	}
	parsed, err := strconv.ParseFloat(metricValue, 64)
	if err != nil {
		return 0, err
	}
	return parsed, nil
}

func computeResult(raw RawMetrics) PScoreResult {
	normalized := normalize(raw)
	breakdown := map[string]float64{
		"cpu_pressure":        0.24,
		"memory_pressure":     0.16,
		"traffic_pressure":    0.10,
		"latency_pressure":    0.25,
		"error_pressure":      0.15,
		"elasticity_weight":   0.10,
		"elasticity_score":    round4(clamp01(1.0 - normalized.ElasticityPressure)),
		"elasticity_penalty":   round4(normalized.ElasticityPressure),
	}

	weightedPenalty := normalized.CPUPressure*0.24 + normalized.MemoryPressure*0.16 + normalized.TrafficPressure*0.10 + normalized.LatencyPressure*0.25 + normalized.ErrorPressure*0.15 + normalized.ElasticityPressure*0.10
	pScore := round2(clamp01(1.0-weightedPenalty) * 100.0)

	return PScoreResult{
		Timestamp:         raw.Timestamp,
		DeploymentVersion: raw.DeploymentVersion,
		PScore:            pScore,
		Tier:              tierForScore(pScore),
		NormalizedMetrics:  normalized,
		RawMetrics:        raw,
		ScoreBreakdown:     breakdown,
		Recommendations:   recommendations(raw, normalized, pScore),
	}
}

func normalize(raw RawMetrics) NormalizedMetrics {
	return normalizeWithConfig(raw, appConfig.Scoring)
}

func normalizeWithConfig(raw RawMetrics, config ScoringConfig) NormalizedMetrics {
	return NormalizedMetrics{
		CPUPressure:        clamp01(raw.CPUMcores / config.CPUMcoresCapacity),
		MemoryPressure:     clamp01(raw.MemoryMB / config.MemoryMBCapacity),
		TrafficPressure:    clamp01(raw.TotalRPS / config.RPSCapacity),
		LatencyPressure:    clamp01(raw.P95LatencyMS / config.LatencyBudgetMS),
		ErrorPressure:      clamp01(raw.ErrorRatePct / config.ErrorBudgetPct),
		ElasticityPressure: elasticityPressure(raw, config),
	}
}

func elasticityPressure(raw RawMetrics, config ScoringConfig) float64 {
	if raw.HpaTriggerTimeS == nil || raw.PodSpinupLagS == nil {
		return 0.0
	}
	total := *raw.HpaTriggerTimeS + *raw.PodSpinupLagS
	return clamp01(total / config.ElasticityThresholdS)
}

func recommendations(raw RawMetrics, normalized NormalizedMetrics, pScore float64) []string {
	items := make([]string, 0, 4)
	if normalized.CPUPressure >= 0.8 {
		items = append(items, "Scale CPU-bound services or reduce compute hotspots.")
	}
	if normalized.MemoryPressure >= 0.8 {
		items = append(items, "Review memory growth and container memory limits.")
	}
	if normalized.LatencyPressure >= 0.75 {
		items = append(items, "Investigate slow handlers, downstream latency, and cache misses.")
	}
	if normalized.ErrorPressure >= 0.4 {
		items = append(items, "Inspect error logs, retries, and timeout handling.")
	}
	if normalized.TrafficPressure >= 0.85 {
		items = append(items, "Validate autoscaling behavior under current request volume.")
	}
	if normalized.ElasticityPressure >= 0.6 {
		items = append(items, "Reduce HPA reaction time and pod cold-start lag to improve elasticity.")
	}
	if pScore < 65 {
		items = append(items, "Deployment is below the target health threshold.")
	}
	if len(items) == 0 {
		items = append(items, "System is stable; continue monitoring the current performance envelope.")
	}
	return items
}

func tierForScore(pScore float64) string {
	switch {
	case pScore < 40:
		return "Initial"
	case pScore < 65:
		return "Developing"
	case pScore < 85:
		return "Mature"
	default:
		return "Optimized"
	}
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeResult(w http.ResponseWriter, result PScoreResult) {
	writeJSON(w, result)
}

func writeJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func writeAPIError(w http.ResponseWriter, status int, message string, detail string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(APIErrorResponse{Error: message, Detail: detail})
}

func methodNotAllowed(w http.ResponseWriter) {
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

func envOrDefault(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

func envFloatOrDefault(key string, fallback float64) float64 {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return fallback
	}
	return parsed
}

func loadAppConfig() AppConfig {
	return AppConfig{
		Scoring: ScoringConfig{
			CPUMcoresCapacity:   envFloatOrDefault("PSCORE_CPU_MCORES_CAPACITY", 1000.0),
			MemoryMBCapacity:    envFloatOrDefault("PSCORE_MEMORY_MB_CAPACITY", 4096.0),
			RPSCapacity:         envFloatOrDefault("PSCORE_RPS_CAPACITY", 1000.0),
			LatencyBudgetMS:     envFloatOrDefault("PSCORE_LATENCY_BUDGET_MS", 250.0),
			ErrorBudgetPct:      envFloatOrDefault("PSCORE_ERROR_BUDGET_PCT", 5.0),
			ElasticityThresholdS: envFloatOrDefault("PSCORE_ELASTICITY_THRESHOLD_S", 30.0),
		},
		PrometheusURL: envOrDefault("PSCORE_PROMETHEUS_URL", "http://localhost:9090/api/v1/query"),
		PrometheusQueries: PrometheusQueries{
			CPUMcores:       envOrDefault("PSCORE_PROM_CPU_QUERY", "sum(node_cpu_seconds_total{mode=\"user\"})"),
			MemoryMB:        envOrDefault("PSCORE_PROM_MEMORY_QUERY", "sum(node_memory_Active_bytes) / 1024 / 1024"),
			TotalRPS:        envOrDefault("PSCORE_PROM_RPS_QUERY", "sum(rate(promhttp_metric_handler_requests_total[5m]))"),
			P95LatencyMS:    envOrDefault("PSCORE_PROM_LATENCY_QUERY", "sum(rate(prometheus_http_request_duration_seconds_sum[5m])) / clamp_min(sum(rate(prometheus_http_request_duration_seconds_count[5m])), 1) * 1000"),
			ErrorRatePct:    envOrDefault("PSCORE_PROM_ERROR_QUERY", "100 * sum(rate(prometheus_http_requests_total{code=~\"5..\"}[5m])) / clamp_min(sum(rate(prometheus_http_requests_total[5m])), 1)"),
			HpaTriggerTimeS: envOrDefault("PSCORE_PROM_HPA_TRIGGER_QUERY", "avg(kube_hpa_status_condition{condition=\"ScalingActive\"})"),
			PodSpinupLagS:   envOrDefault("PSCORE_PROM_POD_LAG_QUERY", "avg(kube_pod_container_status_waiting_reason{reason=\"ContainerCreating\"})"),
		},
	}
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func currentTimestamp() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func clamp01(value float64) float64 {
	return math.Max(0, math.Min(1, value))
}

func round2(value float64) float64 {
	return math.Round(value*100) / 100
}

func round4(value float64) float64 {
	return math.Round(value*10000) / 10000
}

func floatPtr(value float64) *float64 {
	return &value
}
