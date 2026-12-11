package main

import (
	"testing"

	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

func TestKubePodInventoryEndpointTemplatePrecedence(t *testing.T) {
	source := &kubePodInventorySource{defaultTemplate: "https://{cluster_id}.global.myhuaweicloud.com"}
	if got := source.endpointTemplate(obsdomain.AccountSnapshot{}); got != source.defaultTemplate {
		t.Fatalf("global default expected, got %q", got)
	}
	override := obsdomain.AccountSnapshot{ExtraConfig: []byte(`{"cce_kube_endpoint_template":" https://{cluster_id}.acct.myhuaweicloud.com "}`)}
	if got := source.endpointTemplate(override); got != "https://{cluster_id}.acct.myhuaweicloud.com" {
		t.Fatalf("account override must win and be trimmed, got %q", got)
	}
	broken := obsdomain.AccountSnapshot{ExtraConfig: []byte(`{not json`)}
	if got := source.endpointTemplate(broken); got != source.defaultTemplate {
		t.Fatalf("malformed extra_config must fall back to the global default, got %q", got)
	}
}
