package plugin

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"cloud.google.com/go/monitoring/apiv3/v2/monitoringpb"
	"github.com/prometheus/common/model"
	"google.golang.org/protobuf/types/known/durationpb"
)

const promQLTargetPoints = 60

// promStep picks a PromQL step of interval/60, floored at 1s.
func promStep(interval time.Duration) time.Duration {
	step := interval / promQLTargetPoints
	if step < time.Second {
		return time.Second
	}
	return step
}

func promValueToSeries(v model.Value) ([][]float64, error) {
	switch val := v.(type) {
	case model.Matrix:
		out := make([][]float64, 0, len(val))
		for _, s := range val {
			values := make([]float64, 0, len(s.Values))
			for _, sample := range s.Values {
				values = append(values, float64(sample.Value))
			}
			out = append(out, values)
		}
		return out, nil
	case model.Vector:
		out := make([][]float64, 0, len(val))
		for _, s := range val {
			out = append(out, []float64{float64(s.Value)})
		}
		return out, nil
	case *model.Scalar:
		return [][]float64{{float64(val.Value)}}, nil
	default:
		return nil, fmt.Errorf("gcp: unsupported promql result type %T", v)
	}
}

func buildAggregation(a *Aggregation) (*monitoringpb.Aggregation, error) {
	if a == nil {
		return nil, nil
	}
	out := &monitoringpb.Aggregation{}
	if a.AlignmentPeriod != "" {
		d, err := a.AlignmentPeriod.Duration()
		if err != nil {
			return nil, fmt.Errorf("invalid aggregation.alignmentPeriod: %w", err)
		}
		out.AlignmentPeriod = durationpb.New(d)
	}
	if a.PerSeriesAligner != "" {
		aligner, ok := monitoringpb.Aggregation_Aligner_value[strings.ToUpper(a.PerSeriesAligner)]
		if !ok {
			return nil, fmt.Errorf("unknown perSeriesAligner %q (expected ALIGN_*)", a.PerSeriesAligner)
		}
		out.PerSeriesAligner = monitoringpb.Aggregation_Aligner(aligner)
	}
	if a.CrossSeriesReducer != "" {
		reducer, ok := monitoringpb.Aggregation_Reducer_value[strings.ToUpper(a.CrossSeriesReducer)]
		if !ok {
			return nil, fmt.Errorf("unknown crossSeriesReducer %q (expected REDUCE_*)", a.CrossSeriesReducer)
		}
		out.CrossSeriesReducer = monitoringpb.Aggregation_Reducer(reducer)
		out.GroupByFields = a.GroupByFields
	}
	return out, nil
}

func convertTimeSeries(items []*monitoringpb.TimeSeries) ([][]float64, error) {
	if len(items) == 0 {
		return nil, nil
	}
	series := make([][]float64, 0, len(items))
	for _, ts := range items {
		values := make([]float64, 0, len(ts.Points))
		for _, p := range ts.Points {
			v, err := pointToFloat(p.Value)
			if err != nil {
				return nil, fmt.Errorf("gcp: decode time series point: %w", err)
			}
			values = append(values, v)
		}
		series = append(series, values)
	}
	return series, nil
}

func pointToFloat(v *monitoringpb.TypedValue) (float64, error) {
	switch x := v.GetValue().(type) {
	case *monitoringpb.TypedValue_DoubleValue:
		return x.DoubleValue, nil
	case *monitoringpb.TypedValue_Int64Value:
		return float64(x.Int64Value), nil
	case *monitoringpb.TypedValue_BoolValue:
		if x.BoolValue {
			return 1, nil
		}
		return 0, nil
	case *monitoringpb.TypedValue_DistributionValue:
		if x.DistributionValue == nil || x.DistributionValue.Count == 0 {
			return 0, fmt.Errorf("gcp: empty distribution")
		}
		return x.DistributionValue.Mean, nil
	default:
		return 0, fmt.Errorf("gcp: unsupported typed value: %T", v.GetValue())
	}
}

// formatSeries renders [][]float64 as JSON-shaped [[a,b],[c]]. NaN/±Inf emit as bare tokens.
func formatSeries(series [][]float64) string {
	inner := make([]string, len(series))
	for i, s := range series {
		vals := make([]string, len(s))
		for j, v := range s {
			vals[j] = strconv.FormatFloat(v, 'f', -1, 64)
		}
		inner[i] = "[" + strings.Join(vals, ",") + "]"
	}
	return "[" + strings.Join(inner, ",") + "]"
}

// warningsToMetadata renders a list of warnings into a comma-separated quoted string
// under the "warnings" metadata key.
func warningsToMetadata(msgs []string) map[string]string {
	if len(msgs) == 0 {
		return nil
	}
	quoted := make([]string, len(msgs))
	for i, m := range msgs {
		quoted[i] = fmt.Sprintf("%q", m)
	}
	return map[string]string{"warnings": strings.Join(quoted, ", ")}
}
