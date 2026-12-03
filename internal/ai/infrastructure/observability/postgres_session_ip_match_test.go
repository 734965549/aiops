package observability

import (
	"context"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

type fakeSessionIPMatcher struct {
	byIP map[string]*aiapp.SessionResourceIPMatch
}

func (f *fakeSessionIPMatcher) MatchResourceByPrivateIP(ctx context.Context, userID string, q aiapp.SessionResourceIPMatchQuery) (*aiapp.SessionResourceIPMatch, error) {
	if m, ok := f.byIP[q.PrivateIP]; ok {
		return m, nil
	}
	return nil, nil
}

func sessionWithIP(ip string) rdsmodel.Session {
	s := rdsmodel.Session{}
	if ip != "" {
		v := ip
		s.ClientIpAddress = &v
	}
	return s
}

func TestMatchSessionResourcesExactPrivateIP(t *testing.T) {
	matcher := &fakeSessionIPMatcher{byIP: map[string]*aiapp.SessionResourceIPMatch{
		"10.0.1.15": {ResourceID: "res-ecs-1", ResourceName: "appserver-1"},
	}}
	c := &PostgresCollector{ipMatcher: matcher}
	q := aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-south-1"}
	sessions := []rdsmodel.Session{sessionWithIP("10.0.1.15"), sessionWithIP("10.0.1.15"), sessionWithIP("10.0.9.9")}
	out := c.matchSessionResources(context.Background(), "u1", q, sessions)
	if len(out) != 1 {
		t.Fatalf("expect one matched resource: %+v", out)
	}
	if out[0].ResourceID != "res-ecs-1" || out[0].SessionCount != 2 || out[0].MatchMethod != "private_ip_exact" {
		t.Fatalf("match must aggregate sessions per resource: %+v", out[0])
	}
	// 硬约束：匹配结果绝不携带完整 IP。
	for _, m := range out {
		if m.ResourceID == "10.0.1.15" || m.ResourceName == "10.0.1.15" {
			t.Fatalf("full ip must never leak into match result: %+v", m)
		}
	}
}

func TestMatchSessionResourcesAmbiguousDropped(t *testing.T) {
	matcher := &fakeSessionIPMatcher{byIP: map[string]*aiapp.SessionResourceIPMatch{
		"10.0.1.15": {Ambiguous: true},
	}}
	c := &PostgresCollector{ipMatcher: matcher}
	out := c.matchSessionResources(context.Background(), "u1", aiapp.PostgresEvidenceQuery{}, []rdsmodel.Session{sessionWithIP("10.0.1.15")})
	if len(out) != 0 {
		t.Fatalf("ambiguous match must be dropped not guessed: %+v", out)
	}
}

func TestMatchSessionResourcesNilMatcher(t *testing.T) {
	c := &PostgresCollector{}
	out := c.matchSessionResources(context.Background(), "u1", aiapp.PostgresEvidenceQuery{}, []rdsmodel.Session{sessionWithIP("10.0.1.15")})
	if out != nil {
		t.Fatalf("nil matcher must skip silently: %+v", out)
	}
}
