package application

import "testing"

func TestResolveEvidencePointer(t *testing.T) {
	payload := jsonEvidencePayload(map[string]any{
		"metrics": []any{map[string]any{"peak": 9, "labels": map[string]string{"a/b": "x"}}},
	})
	for _, pointer := range []string{"/metrics/0", "/metrics/0/peak", "/metrics/0/labels/a~1b"} {
		if !resolveEvidencePointer(payload, pointer) {
			t.Fatalf("expected valid pointer %s", pointer)
		}
	}
	for _, pointer := range []string{"", "/", "metrics/0", "/metrics/x", "/metrics/-1", "/metrics/2", "/missing", "/metrics/0/peak/value"} {
		if resolveEvidencePointer(payload, pointer) {
			t.Fatalf("expected invalid pointer %q", pointer)
		}
	}
}

func TestBuildEvidencePayloadIndexUsesIndependentMetricSnapshots(t *testing.T) {
	data := &chatContextData{ResourceEvidence: &MetricEvidenceResult{
		Status: EvidenceStatusOK,
		Metrics: []MetricEvidence{
			{Metric: "cpu", EvidenceID: "ev-cpu", Points: [][2]float64{{1, 2}}},
			{Metric: "mem", EvidenceID: "ev-mem", Points: [][2]float64{{1, 3}}},
		},
	}}
	for _, env := range envelopesFromMetricEvidence(data.ResourceEvidence, EvidencePurposeResourceSaturation) {
		appendEvidenceEnvelope(data, env)
	}
	index := buildEvidencePayloadIndex(data)
	for _, id := range []string{"ev-cpu", "ev-mem"} {
		if !resolveEvidencePointer(index[id], "/metrics/0") {
			t.Fatalf("%s must resolve its own first metric", id)
		}
		if resolveEvidencePointer(index[id], "/metrics/1") {
			t.Fatalf("%s must not use aggregate metric indexes", id)
		}
	}
}

func testPostgresInferenceEvidence() *PostgresEvidenceResult {
	return &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-11111111-1111-1111-1111-111111111111",
		Sessions: []PostgresSession{{SessionID: 42, SessionStatus: "idle in transaction", TransactionExecutionTime: 900}},
	}
}

func TestBuildPostgresPlatformInferencesIdle(t *testing.T) {
	activity := testPostgresInferenceEvidence()
	diagnosis := &ChatDiagnosis{RootCause: ChatRootCause{Code: "idle_in_transaction"}}
	items := buildPostgresPlatformInferences(diagnosis, activity)
	if len(items) != 1 {
		t.Fatalf("expected one inference, got %+v", items)
	}
	if items[0].Confidence != InferenceConfidenceHigh || len(items[0].Evidence) != 2 {
		t.Fatalf("unexpected inference: %+v", items[0])
	}
	data := withEvidenceEnvelopes(&chatContextData{Postgres: activity})
	payloads := buildEvidencePayloadIndex(data)
	for _, anchor := range items[0].Evidence {
		if !resolveEvidencePointer(payloads[anchor.EvidenceID], anchor.Pointer) {
			t.Fatalf("platform inference pointer must resolve: %+v", anchor)
		}
	}
}

func TestValidateStructuredDiagnosisDropsInvalidInference(t *testing.T) {
	activity := testPostgresInferenceEvidence()
	data := withEvidenceEnvelopes(&chatContextData{Postgres: activity})
	valid := ChatInference{
		Statement: "空闲事务直接证据存在", Confidence: InferenceConfidenceHigh,
		Evidence: []ChatEvidenceAnchor{{EvidenceID: activity.EvidenceID, Pointer: "/sessions/0/session_status"}},
	}
	invalid := valid
	invalid.Statement = "错误路径"
	invalid.Evidence = []ChatEvidenceAnchor{{EvidenceID: activity.EvidenceID, Pointer: "/sessions/9/session_status"}}
	answer := &ChatAnswer{Diagnosis: &ChatDiagnosis{Inferences: []ChatInference{valid, invalid}}}
	result := validateAnswerReferences(answer, data)
	if len(answer.Diagnosis.Inferences) != 1 || answer.Diagnosis.Inferences[0].Statement != valid.Statement {
		t.Fatalf("invalid inference must be dropped atomically: %+v", answer.Diagnosis.Inferences)
	}
	if result.DroppedStructured != 1 || len(result.InvalidPointers) != 1 {
		t.Fatalf("expected structured validation audit, got %+v", result)
	}
}

func TestAlertSnapshotFactPointerResolvesThroughValidation(t *testing.T) {
	snapshot := &AlertSnapshotEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-33333333-3333-3333-3333-333333333333",
		Alert: map[string]any{"alert_id": "a1", "name": "HighMemory"},
	}
	data := &chatContextData{AlertSnapshot: snapshot}
	for _, env := range envelopesFromAlertSnapshot(snapshot) {
		appendEvidenceEnvelope(data, env)
	}
	answer := &ChatAnswer{Diagnosis: &ChatDiagnosis{Facts: []ChatDiagnosisFact{{
		Statement: "告警 HighMemory 处于活动状态", EvidenceID: snapshot.EvidenceID, Pointer: "/alert",
	}}}}
	result := validateAnswerReferences(answer, data)
	if result.DroppedStructured != 0 || len(result.InvalidPointers) != 0 {
		t.Fatalf("alert snapshot pointer must pass validation: %+v", result)
	}
	if len(answer.Diagnosis.Facts) != 1 {
		t.Fatalf("alert snapshot fact must survive validation: %+v", answer.Diagnosis.Facts)
	}
}

// TestSubEvidenceFactPointersResolve 钉住子证据事实指针的校验通路：
// 平台确定性事实携带 /spans/{i}、/resolutions/{i}、/workloads/{i} 指针，
// 若 payload 索引缺失该证据类型，resolveEvidencePointer 恒 false，
// 事实会被 validateStructuredDiagnosisReferences 静默丢弃（P1-4b 潜伏缺陷，
// 被 SigNoz 未校准的环境缺口掩盖——trace 零命中时事实本就不生成）。
func TestSubEvidenceFactPointersResolve(t *testing.T) {
	activity := &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-act",
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction"}},
		WorkloadResolutionEvidence: &WorkloadResolutionEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-wr",
			Resolutions: []WorkloadResolution{{PID: 1, Granularity: "workload"}},
		},
		TraceEvidence: &TraceEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-tr",
			Spans: []TraceDBSpan{{TraceID: "t1", SpanID: "s1"}},
		},
		K8sWorkloadEventsEvidence: &K8sWorkloadEventsResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-k8s",
			Workloads: []K8sWorkloadEventsWorkload{{Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", Status: "ok"}},
		},
	}
	data := withEvidenceEnvelopes(&chatContextData{Postgres: activity})
	payloads := buildEvidencePayloadIndex(data)
	for id, pointer := range map[string]string{
		"ev-wr":  "/resolutions/0",
		"ev-tr":  "/spans/0",
		"ev-k8s": "/workloads/0",
		"ev-act": "/sessions/0",
	} {
		if !resolveEvidencePointer(payloads[id], pointer) {
			t.Errorf("platform fact pointer %s%s must resolve through the validation index", id, pointer)
		}
	}
	// 非 ok 子证据不进索引：指针校验失败使事实被剔除（fail-closed 语义）。
	activity.TraceEvidence.Status = EvidenceStatusError
	payloads = buildEvidencePayloadIndex(withEvidenceEnvelopes(&chatContextData{Postgres: activity}))
	if resolveEvidencePointer(payloads["ev-tr"], "/spans/0") {
		t.Errorf("non-ok evidence must not enter the validation index")
	}
}
