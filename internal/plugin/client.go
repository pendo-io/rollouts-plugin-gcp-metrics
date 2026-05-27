package plugin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	monitoring "cloud.google.com/go/monitoring/apiv3/v2"
	"cloud.google.com/go/monitoring/apiv3/v2/monitoringpb"
	timeutil "github.com/argoproj/argo-rollouts/utils/time"
	"github.com/googleapis/gax-go/v2/apierror"
	promapi "github.com/prometheus/client_golang/api"
	promv1 "github.com/prometheus/client_golang/api/prometheus/v1"
	log "github.com/sirupsen/logrus"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	rpcstatus "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	monitoringReadScope = "https://www.googleapis.com/auth/monitoring.read"
	promQLEndpointFmt   = "https://monitoring.googleapis.com/v1/projects/%s/location/global/prometheus"
	providerLogKey      = "gcp-metrics"
)

// NewGCPAPIClient builds a GCP API client backed by Application Default Credentials,
// scoped to monitoring.read.
func NewGCPAPIClient() (GCPClientAPI, error) {
	ctx := context.Background()
	httpClient, err := google.DefaultClient(ctx, monitoringReadScope)
	if err != nil {
		return nil, fmt.Errorf("gcp: build default credentials client: %w", err)
	}
	metricClient, err := monitoring.NewMetricClient(ctx, option.WithScopes(monitoringReadScope))
	if err != nil {
		return nil, fmt.Errorf("gcp: build monitoring client: %w", err)
	}
	return &gcpClient{httpClient: httpClient, metricClient: metricClient}, nil
}

type gcpClient struct {
	httpClient   *http.Client
	metricClient *monitoring.MetricClient
}

func (c *gcpClient) QueryPromQL(ctx context.Context, project, query string, interval time.Duration) ([][]float64, map[string]string, error) {
	api, err := newPromAPI(c.httpClient, project)
	if err != nil {
		return nil, nil, err
	}
	end := timeutil.Now()
	start := end.Add(-interval)
	val, warnings, err := api.QueryRange(ctx, query, promv1.Range{
		Start: start,
		End:   end,
		Step:  promStep(interval),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("gcp: promql query failed: %w", err)
	}
	for _, w := range warnings {
		log.WithField("provider", providerLogKey).Warnf("gcp promql warning: %s", w)
	}
	series, err := promValueToSeries(val)
	if err != nil {
		return nil, nil, err
	}
	return series, warningsToMetadata([]string(warnings)), nil
}

func (c *gcpClient) QueryTimeSeries(ctx context.Context, project string, cfg *Config, interval time.Duration) ([][]float64, map[string]string, error) {
	end := timeutil.Now()
	start := end.Add(-interval)
	req := &monitoringpb.ListTimeSeriesRequest{
		Name:   "projects/" + project,
		Filter: cfg.Filter,
		Interval: &monitoringpb.TimeInterval{
			StartTime: timestamppb.New(start),
			EndTime:   timestamppb.New(end),
		},
		View: monitoringpb.ListTimeSeriesRequest_FULL,
	}
	agg, err := buildAggregation(cfg.Aggregation)
	if err != nil {
		return nil, nil, err
	}
	if agg != nil {
		req.Aggregation = agg
	}

	it := c.metricClient.ListTimeSeries(ctx, req)
	var items []*monitoringpb.TimeSeries
	for {
		ts, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("gcp: list time series: %w", asGoogleAPIError(err))
		}
		items = append(items, ts)
	}
	series, err := convertTimeSeries(items)
	if err != nil {
		return nil, nil, err
	}
	var execErrors []string
	if resp, ok := it.Response.(*monitoringpb.ListTimeSeriesResponse); ok {
		execErrors = extractExecutionErrors(resp.GetExecutionErrors())
	}
	return series, warningsToMetadata(execErrors), nil
}

func newPromAPI(httpClient *http.Client, project string) (promv1.API, error) {
	client, err := promapi.NewClient(promapi.Config{
		Address: fmt.Sprintf(promQLEndpointFmt, project),
		Client:  httpClient,
	})
	if err != nil {
		return nil, fmt.Errorf("gcp: build prometheus client: %w", err)
	}
	return promv1.NewAPI(client), nil
}

func extractExecutionErrors(errs []*rpcstatus.Status) []string {
	if len(errs) == 0 {
		return nil
	}
	msgs := make([]string, 0, len(errs))
	for _, s := range errs {
		log.WithField("provider", providerLogKey).Warnf("gcp list time series execution error: %s", s.GetMessage())
		msgs = append(msgs, s.GetMessage())
	}
	return msgs
}

// asGoogleAPIError unwraps a googleapis APIError so we surface a clean message
// to argo-rollouts instead of the verbose wrapper.
func asGoogleAPIError(err error) error {
	var ae *apierror.APIError
	if errors.As(err, &ae) {
		return errors.New(ae.Error())
	}
	return err
}
