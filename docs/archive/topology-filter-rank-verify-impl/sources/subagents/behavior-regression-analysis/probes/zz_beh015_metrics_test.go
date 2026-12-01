/*
Probe of issue 015: which scheduler metrics move during one allocate execution. It reads the default
Prometheus registry before and after the action and prints what changed: for histograms the number
of observations, for counters and gauges the value. Used by zz_beh015_texts_test.go.
*/

package allocate

import (
	"fmt"
	"sort"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func beh015MetricSnapshot() map[string]float64 {
	out := map[string]float64{}
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		return out
	}
	for _, family := range families {
		if !strings.HasPrefix(family.GetName(), "volcano_") {
			continue
		}
		for _, metric := range family.GetMetric() {
			var labels []string
			for _, pair := range metric.GetLabel() {
				labels = append(labels, pair.GetName()+"="+pair.GetValue())
			}
			key := family.GetName() + "{" + strings.Join(labels, ",") + "}"
			switch family.GetType() {
			case dto.MetricType_HISTOGRAM:
				out[key+" observations"] = float64(metric.GetHistogram().GetSampleCount())
			case dto.MetricType_SUMMARY:
				out[key+" observations"] = float64(metric.GetSummary().GetSampleCount())
			case dto.MetricType_COUNTER:
				out[key+" counter"] = metric.GetCounter().GetValue()
			case dto.MetricType_GAUGE:
				out[key+" gauge-set"] = metric.GetGauge().GetValue()
			}
		}
	}
	return out
}

// beh015MetricDelta lists the series that changed. Gauges are reported as "written" (their value
// is a timestamp or a duration and differs from run to run).
func beh015MetricDelta(before, after map[string]float64) []string {
	var lines []string
	for key, value := range after {
		old, existed := before[key]
		if existed && old == value {
			continue
		}
		if strings.HasSuffix(key, "gauge-set") {
			lines = append(lines, strings.TrimSuffix(key, " gauge-set")+" gauge written")
			continue
		}
		lines = append(lines, fmt.Sprintf("%s +%g", key, value-old))
	}
	sort.Strings(lines)
	return lines
}
