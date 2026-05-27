package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	rolloutsplugin "github.com/argoproj/argo-rollouts/metricproviders/plugin"
	"github.com/argoproj/argo-rollouts/pkg/apis/rollouts/v1alpha1"
	"github.com/argoproj/argo-rollouts/utils/evaluate"
	metricutil "github.com/argoproj/argo-rollouts/utils/metric"
	"github.com/argoproj/argo-rollouts/utils/plugin/types"
	timeutil "github.com/argoproj/argo-rollouts/utils/time"
	log "github.com/sirupsen/logrus"
)

const (
	defaultInterval     = 5 * time.Minute
	defaultQueryTimeout = 30 * time.Second

	// ResolvedGCPQuery is the metadata key holding the resolved PromQL query.
	ResolvedGCPQuery = "ResolvedGCPQuery"
	// ResolvedGCPFilter is the metadata key holding the resolved ListTimeSeries filter.
	ResolvedGCPFilter = "ResolvedGCPFilter"
)

// GCPClientAPI abstracts the two query paths supported by this provider.
type GCPClientAPI interface {
	QueryPromQL(ctx context.Context, project, query string, interval time.Duration) ([][]float64, map[string]string, error)
	QueryTimeSeries(ctx context.Context, project string, cfg *Config, interval time.Duration) ([][]float64, map[string]string, error)
}

// RpcPlugin is the GCP Cloud Monitoring metric provider plugin.
type RpcPlugin struct {
	LogCtx log.Entry

	api GCPClientAPI
}

// InitPlugin builds the GCP client once, reused across Run calls. Idempotent;
// safe to call if api has already been injected (e.g. by tests).
func (g *RpcPlugin) InitPlugin() types.RpcError {
	if g.api != nil {
		return types.RpcError{}
	}
	client, err := NewGCPAPIClient()
	if err != nil {
		return types.RpcError{ErrorString: err.Error()}
	}
	g.api = client
	return types.RpcError{}
}

// Run queries GCP Cloud Monitoring for the metric.
func (g *RpcPlugin) Run(_ *v1alpha1.AnalysisRun, metric v1alpha1.Metric) v1alpha1.Measurement {
	startTime := timeutil.MetaNow()
	measurement := v1alpha1.Measurement{StartedAt: &startTime, Metadata: map[string]string{}}

	cfg, err := parseConfig(metric)
	if err != nil {
		return metricutil.MarkMeasurementError(measurement, err)
	}
	if cfg.Project == "" {
		return metricutil.MarkMeasurementError(measurement, errors.New("gcp.project is required"))
	}
	if cfg.Query == "" && cfg.Filter == "" {
		return metricutil.MarkMeasurementError(measurement, errors.New("one of gcp.query (PromQL) or gcp.filter (ListTimeSeries) must be set"))
	}
	if cfg.Query != "" && cfg.Filter != "" {
		return metricutil.MarkMeasurementError(measurement, errors.New("only one of gcp.query or gcp.filter may be set"))
	}

	interval := defaultInterval
	if cfg.Interval != "" {
		d, err := cfg.Interval.Duration()
		if err != nil {
			return metricutil.MarkMeasurementError(measurement, fmt.Errorf("invalid gcp.interval: %w", err))
		}
		interval = d
	}

	timeout := defaultQueryTimeout
	if cfg.Timeout != nil {
		if *cfg.Timeout < 0 {
			return metricutil.MarkMeasurementError(measurement, errors.New("gcp.timeout must not be negative"))
		}
		timeout = time.Duration(*cfg.Timeout) * time.Second
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var (
		series [][]float64
		meta   map[string]string
	)
	if cfg.Query != "" {
		series, meta, err = g.api.QueryPromQL(ctx, cfg.Project, cfg.Query, interval)
	} else {
		series, meta, err = g.api.QueryTimeSeries(ctx, cfg.Project, cfg, interval)
	}
	if err != nil {
		return metricutil.MarkMeasurementError(measurement, err)
	}

	for k, v := range meta {
		measurement.Metadata[k] = v
	}
	measurement.Value = formatSeries(series)

	status, err := evaluate.EvaluateResult(series, metric, g.LogCtx)
	if err != nil {
		return metricutil.MarkMeasurementError(measurement, err)
	}
	measurement.Phase = status
	finishedTime := timeutil.MetaNow()
	measurement.FinishedAt = &finishedTime
	return measurement
}

func (g *RpcPlugin) Resume(_ *v1alpha1.AnalysisRun, _ v1alpha1.Metric, m v1alpha1.Measurement) v1alpha1.Measurement {
	return m
}

func (g *RpcPlugin) Terminate(_ *v1alpha1.AnalysisRun, _ v1alpha1.Metric, m v1alpha1.Measurement) v1alpha1.Measurement {
	return m
}

func (g *RpcPlugin) GarbageCollect(*v1alpha1.AnalysisRun, v1alpha1.Metric, int) types.RpcError {
	return types.RpcError{}
}

// Type returns the argo-rollouts plugin type marker; all RPC plugins share this string.
func (g *RpcPlugin) Type() string {
	return rolloutsplugin.ProviderType
}

// GetMetadata surfaces the resolved query/filter on the measurement.
func (g *RpcPlugin) GetMetadata(metric v1alpha1.Metric) map[string]string {
	cfg, err := parseConfig(metric)
	if err != nil {
		return nil
	}
	md := map[string]string{}
	if cfg.Query != "" {
		md[ResolvedGCPQuery] = cfg.Query
	}
	if cfg.Filter != "" {
		md[ResolvedGCPFilter] = cfg.Filter
	}
	if len(md) == 0 {
		return nil
	}
	return md
}

func parseConfig(metric v1alpha1.Metric) (*Config, error) {
	raw, ok := metric.Provider.Plugin[ProviderName]
	if !ok || len(raw) == 0 {
		return nil, fmt.Errorf("plugin %q config not found on metric", ProviderName)
	}
	cfg := &Config{}
	if err := json.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("decode plugin %q config: %w", ProviderName, err)
	}
	return cfg, nil
}
