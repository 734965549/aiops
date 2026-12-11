package persistence

import (
	"encoding/json"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
)

func TestToDomainCollectJobDecodesPostgresMetricQueryWrapper(t *testing.T) {
	threshold := 90.0
	wrapped := postgresCollectQueryParams{
		Postgres: aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4", ResourceID: "res-1", InstanceID: "instance-1", From: 10, To: 20, Limit: 2000},
		Metric: &aiapp.MetricEvidenceQuery{
			AccountID: "acc-1", Region: "cn-north-4", Namespace: "SYS.RDS", Metric: "oldest_transaction_duration",
			ResourceID: "res-1", CloudResourceID: "instance-1", From: 10, To: 20, Threshold: &threshold, Operator: ">",
		},
	}
	raw, err := json.Marshal(wrapped)
	if err != nil {
		t.Fatal(err)
	}
	job, err := toDomainCollectJob(&evidenceCollectJobModel{Collector: aiapp.EvidenceCollectCollectorPostgresV2, QueryParams: raw})
	if err != nil {
		t.Fatal(err)
	}
	if job.Query.AccountID != "acc-1" || job.Query.ResourceID != "res-1" || job.Query.Limit != 2000 ||
		job.MetricQuery == nil || job.MetricQuery.Metric != "oldest_transaction_duration" ||
		job.MetricQuery.ResourceID != "res-1" || job.MetricQuery.CloudResourceID != "instance-1" {
		t.Fatalf("wrapped postgres/metric query not decoded with resource identity: %+v", job)
	}
}

func TestToDomainCollectJobDecodesLegacyPostgresQuery(t *testing.T) {
	raw, err := json.Marshal(aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4", InstanceID: "instance-1", From: 10, To: 20})
	if err != nil {
		t.Fatal(err)
	}
	job, err := toDomainCollectJob(&evidenceCollectJobModel{Collector: aiapp.EvidenceCollectCollectorPostgresV2, QueryParams: raw})
	if err != nil {
		t.Fatal(err)
	}
	if job.Query.AccountID != "acc-1" || job.MetricQuery != nil {
		t.Fatalf("legacy query compatibility broken: %+v", job)
	}
}
