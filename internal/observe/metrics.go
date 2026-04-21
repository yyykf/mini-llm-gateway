package observe

import "github.com/prometheus/client_golang/prometheus"

// Metrics 持有网关的 Prometheus 指标。
type Metrics struct {
	RequestsTotal    *prometheus.CounterVec
	RequestDuration  *prometheus.HistogramVec
	RetryTotal       *prometheus.CounterVec
	TokensPrompt     *prometheus.CounterVec
	TokensCompletion *prometheus.CounterVec
	SessionsActive   prometheus.Gauge
}

// NewMetrics 创建并注册所有 Phase 1 指标。
func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		RequestsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_requests_total",
			Help: "Total number of requests by model, caller, and status.",
		}, []string{"model", "caller", "status"}),

		RequestDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "gateway_request_duration_seconds",
			Help:    "Request duration in seconds.",
			Buckets: prometheus.DefBuckets,
		}, []string{"model", "caller"}),

		RetryTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_retry_total",
			Help: "Total number of retries by deployment and reason.",
		}, []string{"deployment", "reason"}),

		TokensPrompt: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_tokens_prompt_total",
			Help: "Total prompt tokens by model and deployment.",
		}, []string{"model", "deployment"}),

		TokensCompletion: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_tokens_completion_total",
			Help: "Total completion tokens by model and deployment.",
		}, []string{"model", "deployment"}),

		SessionsActive: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "gateway_sessions_active",
			Help: "Number of active sessions.",
		}),
	}

	reg.MustRegister(
		m.RequestsTotal,
		m.RequestDuration,
		m.RetryTotal,
		m.TokensPrompt,
		m.TokensCompletion,
		m.SessionsActive,
	)

	return m
}
