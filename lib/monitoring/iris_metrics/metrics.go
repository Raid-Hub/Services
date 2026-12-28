package iris_metrics

import "github.com/prometheus/client_golang/prometheus"

var InstanceOutboxOldestAge = prometheus.NewGauge(
	prometheus.GaugeOpts{
		Name: "instance_outbox_oldest_age_seconds",
		Help: "Age of the oldest instance change not yet copied to ClickHouse, 0 when there is none",
	},
)

var InstanceReplicationBatches = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "instance_replication_batches_total",
		Help: "Batches of instance changes copied to ClickHouse, by result",
	},
	[]string{"status"}, // status: "success", "read_error", "write_error", "clear_error"
)

var InstanceReplicationRows = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "instance_replication_rows_total",
		Help: "Rows written to the ClickHouse instance replica, by kind",
	},
	[]string{"kind"}, // kind: "instance", "removal"
)

var InstanceReplicationStageDuration = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "instance_replication_stage_duration_seconds",
		Help:    "Time a batch of instance changes spends in each stage",
		Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30},
	},
	[]string{"stage"}, // stage: "read", "write", "clear"
)

// Register registers all Iris-specific metrics with Prometheus
func Register() {
	prometheus.MustRegister(InstanceOutboxOldestAge)
	prometheus.MustRegister(InstanceReplicationBatches)
	prometheus.MustRegister(InstanceReplicationRows)
	prometheus.MustRegister(InstanceReplicationStageDuration)
}
