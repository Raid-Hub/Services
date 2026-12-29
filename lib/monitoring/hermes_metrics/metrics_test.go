package hermes_metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func TestQueueMessageRetryCountBuckets(t *testing.T) {
	QueueMessageRetryCount.Reset()
	t.Cleanup(QueueMessageRetryCount.Reset)

	metric := QueueMessageRetryCount.WithLabelValues("player_crawl")
	metric.Observe(24)
	metric.Observe(25)

	collected := &dto.Metric{}
	if err := metric.(prometheus.Metric).Write(collected); err != nil {
		t.Fatal(err)
	}

	histogram := collected.GetHistogram()
	if got, want := histogram.GetSampleCount(), uint64(2); got != want {
		t.Fatalf("sample count = %d, want %d", got, want)
	}
	for _, bucket := range histogram.GetBucket() {
		if bucket.GetUpperBound() == 24 && bucket.GetCumulativeCount() != 1 {
			t.Fatalf("count in retry bucket <= 24 = %d, want 1", bucket.GetCumulativeCount())
		}
	}
}
