package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/change/domain"
)

type fakeCodeArtsSource struct {
	runs    []CodeArtsPipelineRun
	gotFrom time.Time
	gotTo   time.Time
	names   []string
	err     error
}

func (f *fakeCodeArtsSource) ListPipelineRuns(_ context.Context, from, to time.Time, names []string) ([]CodeArtsPipelineRun, error) {
	f.gotFrom, f.gotTo, f.names = from, to, append([]string(nil), names...)
	return f.runs, f.err
}

func enricherFixture() (*fakeReleaseEventRepo, *fakeCodeArtsSource, *ReleaseEventCodeArtsEnricher) {
	repo := newFakeReleaseEventRepo()
	source := &fakeCodeArtsSource{}
	enricher := NewReleaseEventCodeArtsEnricher(repo, source)
	return repo, source, enricher
}

func seedCCEWithoutEnrichment(t *testing.T, repo *fakeReleaseEventRepo, eventID, service string, startedAt time.Time, images []string) {
	t.Helper()
	_, err := repo.UpsertDetected(context.Background(), &domain.ReleaseEvent{
		EventID: eventID, SourceID: "cce", ExternalID: "ext-" + eventID, ServiceName: service,
		WorkloadName: service, ImagesAfter: images, Kind: domain.ReleaseKindRelease,
		Status: domain.ReleaseStatusSuccess, StartedAt: startedAt, Origin: domain.ReleaseOriginCCE,
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func TestCodeArtsEnricherMatchesByNameAndTenMinuteWindow(t *testing.T) {
	repo, source, enricher := enricherFixture()
	now := time.Unix(10000000, 0).UTC()
	enricher.now = func() time.Time { return now }
	started := now.Add(-time.Hour)
	seedCCEWithoutEnrichment(t, repo, "ev-1", "orders", started, []string{"repo/orders:v2"})
	runEnd := started.Add(8 * time.Minute)
	source.runs = []CodeArtsPipelineRun{
		{PipelineID: "p1", PipelineName: "orders", RunID: "run-1", OperatorName: "alice", CommitID: "abc123", ChangeURL: "https://codearts/detail", EndTime: &runEnd},
	}
	enriched, skipped, err := enricher.RunOnce(context.Background())
	if err != nil || enriched != 1 || skipped != 0 {
		t.Fatalf("enriched=%d skipped=%d err=%v", enriched, skipped, err)
	}
	ev := repo.rows[releaseRepoKey("cce", "ext-ev-1")]
	if ev.OperatorName != "alice" || ev.CommitID != "abc123" || ev.ChangeURL != "https://codearts/detail" {
		t.Fatalf("enrichment not applied: %+v", ev)
	}
	if ev.StartedAt != started || len(ev.ImagesAfter) != 1 || ev.ImagesAfter[0] != "repo/orders:v2" {
		t.Fatalf("CCE facts must not change: %+v", ev)
	}
	if len(source.names) != 1 || source.names[0] != "orders" {
		t.Fatalf("service names not passed: %v", source.names)
	}
}

func TestCodeArtsEnricherRejectsOutsideWindowAndAmbiguousMatches(t *testing.T) {
	repo, source, enricher := enricherFixture()
	now := time.Unix(10000000, 0).UTC()
	enricher.now = func() time.Time { return now }
	started := now.Add(-time.Hour)
	seedCCEWithoutEnrichment(t, repo, "ev-late", "orders", started, []string{"repo/orders:v2"})
	tooLate := started.Add(11 * time.Minute)
	source.runs = []CodeArtsPipelineRun{{PipelineID: "p1", PipelineName: "orders", RunID: "run-late", OperatorName: "alice", CommitID: "abc", EndTime: &tooLate}}
	if enriched, _, _ := enricher.RunOnce(context.Background()); enriched != 0 {
		t.Fatalf("outside 10-minute window must not match: enriched=%d", enriched)
	}

	// 两条在窗口内同名运行 → 命中多个不合并。
	repo2, source2, enricher2 := enricherFixture()
	enricher2.now = func() time.Time { return now }
	seedCCEWithoutEnrichment(t, repo2, "ev-amb", "orders", started, []string{"repo/orders:v2"})
	okEnd := started.Add(2 * time.Minute)
	source2.runs = []CodeArtsPipelineRun{
		{PipelineID: "p1", PipelineName: "orders", RunID: "run-1", OperatorName: "alice", CommitID: "a", EndTime: &okEnd},
		{PipelineID: "p2", PipelineName: "orders", RunID: "run-2", OperatorName: "bob", CommitID: "b", EndTime: &okEnd},
	}
	if enriched, skipped, _ := enricher2.RunOnce(context.Background()); enriched != 0 || skipped != 1 {
		t.Fatalf("ambiguous matches must skip: enriched=%d skipped=%d", enriched, skipped)
	}
	if ev := repo2.rows[releaseRepoKey("cce", "ext-ev-amb")]; ev.OperatorName != "" || ev.CommitID != "" {
		t.Fatalf("ambiguous match must leave event unchanged: %+v", ev)
	}
}

func TestCodeArtsEnricherPrefersImageTagMatchAndDoesNotOverwrite(t *testing.T) {
	repo, source, enricher := enricherFixture()
	now := time.Unix(10000000, 0).UTC()
	enricher.now = func() time.Time { return now }
	started := now.Add(-time.Hour)
	_, _ = repo.UpsertDetected(context.Background(), &domain.ReleaseEvent{
		EventID: "ev-img", SourceID: "cce", ExternalID: "ext-ev-img", ServiceName: "orders",
		ImagesAfter: []string{"swr/path/orders:1.0.7975"}, Kind: domain.ReleaseKindRelease,
		Status: domain.ReleaseStatusSuccess, StartedAt: started, Origin: domain.ReleaseOriginCCE,
		OperatorName: "existing",
	})
	// 镜像标签命中但名称不同、时间远离也可以合并（规则 1 优先）。
	far := started.Add(2 * time.Hour)
	source.runs = []CodeArtsPipelineRun{
		{PipelineID: "p1", PipelineName: "orders-pipeline", RunID: "run-1", OperatorName: "new-operator", CommitID: "c1", ChangeURL: "u1", EndTime: &far, ImageTags: []string{"1.0.7975"}},
		{PipelineID: "p2", PipelineName: "orders", RunID: "run-2", OperatorName: "other", CommitID: "c2", EndTime: &started},
	}
	if enriched, _, err := enricher.RunOnce(context.Background()); err != nil || enriched != 1 {
		t.Fatalf("image tag match must enrich: enriched=%d err=%v", enriched, err)
	}
	ev := repo.rows[releaseRepoKey("cce", "ext-ev-img")]
	if ev.OperatorName != "existing" || ev.CommitID != "c1" || ev.ChangeURL != "u1" {
		t.Fatalf("existing operator must not be overwritten; other fields enriched: %+v", ev)
	}
}
