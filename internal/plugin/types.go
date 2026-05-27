package plugin

import "time"

// ProviderName is the key under metric.Provider.Plugin that this plugin reads
// its config from. Must match the argo-rollouts ConfigMap entry and the
// provider.plugin block in the user's AnalysisTemplate.
const ProviderName = "argoproj-labs/gcp-metric-plugin"

// Config is the user-facing schema for a GCP Cloud Monitoring metric.
// Exactly one of Query (PromQL) or Filter (ListTimeSeries) must be set.
type Config struct {
	Project     string         `json:"project,omitempty"`
	Interval    DurationString `json:"interval,omitempty"`
	Query       string         `json:"query,omitempty"`
	Filter      string         `json:"filter,omitempty"`
	Aggregation *Aggregation   `json:"aggregation,omitempty"`
	Timeout     *int64         `json:"timeout,omitempty"`
}

// Aggregation maps to monitoringpb.Aggregation; used with Filter.
type Aggregation struct {
	AlignmentPeriod    DurationString `json:"alignmentPeriod,omitempty"`
	PerSeriesAligner   string         `json:"perSeriesAligner,omitempty"`
	CrossSeriesReducer string         `json:"crossSeriesReducer,omitempty"`
	GroupByFields      []string       `json:"groupByFields,omitempty"`
}

// DurationString is a Go-style duration string (e.g. "5m", "30s").
type DurationString string

func (d DurationString) Duration() (time.Duration, error) {
	return time.ParseDuration(string(d))
}
