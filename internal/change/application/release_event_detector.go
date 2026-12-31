package application

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/change/domain"
)

// 发版事件检测器（纯函数，不访问数据库/网络，便于按 roadmap 清单逐项单测）。
// 输入上一轮保存的工作负载状态与当前 CCE 快照，输出待写入事件、状态推进与下一轮状态。

const (
	workloadKindDeployment  = "Deployment"
	workloadKindStatefulSet = "StatefulSet"
	workloadKindDaemonSet   = "DaemonSet"
)

// ReleaseStatusUpdate 对已存在事件的状态推进请求。
type ReleaseStatusUpdate struct {
	SourceID   string
	ExternalID string
	Status     domain.ReleaseStatus
	FinishedAt *time.Time
}

// ReleaseDetection 一轮检测结果。
type ReleaseDetection struct {
	Events        []domain.ReleaseEvent
	StatusUpdates []ReleaseStatusUpdate
	States        []domain.ReleaseWorkloadState
}

// ReleaseDetectInput 检测输入。
type ReleaseDetectInput struct {
	Target     ReleaseEventTarget
	ObservedAt time.Time
	Previous   []domain.ReleaseWorkloadState
	Snapshot   *ReleaseClusterSnapshot
}

// DetectReleaseEvents 执行一轮发版事件检测。
func DetectReleaseEvents(in ReleaseDetectInput) ReleaseDetection {
	var out ReleaseDetection
	if in.Snapshot == nil {
		return out
	}
	if in.ObservedAt.IsZero() {
		in.ObservedAt = time.Now().UTC()
	}
	prevByKey := map[string]domain.ReleaseWorkloadState{}
	for _, st := range in.Previous {
		prevByKey[stateKey(st.Namespace, st.WorkloadKind, st.WorkloadName)] = st
	}
	rsByDeployment := map[string][]ObservedReplicaSet{}
	for _, rs := range in.Snapshot.ReplicaSets {
		if strings.TrimSpace(rs.Deployment) == "" {
			continue
		}
		key := strings.TrimSpace(rs.Namespace) + "/" + strings.TrimSpace(rs.Deployment)
		rsByDeployment[key] = append(rsByDeployment[key], rs)
	}

	for _, wl := range in.Snapshot.Workloads {
		kind := strings.TrimSpace(wl.Kind)
		ns := strings.TrimSpace(wl.Namespace)
		name := strings.TrimSpace(wl.Name)
		if kind == "" || ns == "" || name == "" {
			continue
		}
		prev, hasPrev := prevByKey[stateKey(ns, kind, name)]
		switch kind {
		case workloadKindDeployment:
			sets := rsByDeployment[ns+"/"+name]
			active := pickActiveReplicaSet(sets)
			out.Events = append(out.Events, detectDeployment(in, wl, active, prev, hasPrev, &out.StatusUpdates)...)
			out.States = append(out.States, deploymentState(in, ns, name, wl, active))
		case workloadKindStatefulSet, workloadKindDaemonSet:
			out.Events = append(out.Events, detectStatelessWorkload(in, wl, prev, hasPrev)...)
			out.States = append(out.States, observedState(in, ns, kind, name, wl))
		}
	}
	return out
}

func detectDeployment(in ReleaseDetectInput, wl ObservedWorkload, active *ObservedReplicaSet, prev domain.ReleaseWorkloadState, hasPrev bool, updates *[]ReleaseStatusUpdate) []domain.ReleaseEvent {
	ns := strings.TrimSpace(wl.Namespace)
	name := strings.TrimSpace(wl.Name)
	curImages := canonicalImages(wl.Images)
	curDigests := canonicalDigests(wl.ImageDigests)
	if active != nil {
		if imgs := canonicalImages(active.Images); len(imgs) > 0 {
			curImages = imgs
		}
	}
	activeRev := ""
	if active != nil {
		activeRev = strings.TrimSpace(active.Revision)
	}
	if !hasPrev {
		return backfillDeploymentEvents(in, ns, name, active)
	}
	var events []domain.ReleaseEvent
	prevImages := canonicalImages(prev.Images)
	prevDigests := canonicalDigests(prev.ImageDigests)
	revChanged := activeRev != strings.TrimSpace(prev.ActiveRevision)
	startedAt := in.ObservedAt
	if active != nil && !active.CreatedAt.IsZero() {
		startedAt = active.CreatedAt
	} else if !wl.CreatedAt.IsZero() {
		startedAt = wl.CreatedAt
	}
	status, finishedAt := workloadReadiness(wl, active, in.ObservedAt)

	switch {
	case revChanged && isOlderRevision(activeRev, prev.ActiveRevision):
		ext := workloadExternalID(in.Target, ns, workloadKindDeployment, name) + ":rollback:" + prev.ActiveRevision + "->" + activeRev + ":" + strconv.FormatInt(in.ObservedAt.Unix(), 10)
		events = append(events, buildCCEEvent(in.Target, ns, workloadKindDeployment, name, domain.ReleaseKindRollback,
			prevImages, curImages, in.ObservedAt, status, finishedAt, ext))
	case revChanged:
		kind := domain.ReleaseKindRelease
		if sameImages(prevImages, curImages) {
			kind = domain.ReleaseKindConfig
			if active != nil && strings.TrimSpace(active.RestartedAt) != "" {
				kind = domain.ReleaseKindRestart
			}
		}
		extRev := activeRev
		if extRev == "" {
			extRev = shortHash(curImages...)
		}
		ext := workloadExternalID(in.Target, ns, workloadKindDeployment, name) + ":rev:" + extRev
		events = append(events, buildCCEEvent(in.Target, ns, workloadKindDeployment, name, kind,
			prevImages, curImages, startedAt, status, finishedAt, ext))
		if activeRev != "" {
			*updates = append(*updates, ReleaseStatusUpdate{
				SourceID: domain.ReleaseEventSourceCCE, ExternalID: ext, Status: status, FinishedAt: finishedAt,
			})
		}
	case !sameImages(prevImages, curImages):
		ext := workloadExternalID(in.Target, ns, workloadKindDeployment, name) + ":rev:" + activeRev + ":img:" + shortHash(curImages...)
		if activeRev == "" {
			ext = workloadExternalID(in.Target, ns, workloadKindDeployment, name) + ":image:" + shortHash(prevImages...) + "->" + shortHash(curImages...)
		}
		events = append(events, buildCCEEvent(in.Target, ns, workloadKindDeployment, name, domain.ReleaseKindRelease,
			prevImages, curImages, in.ObservedAt, status, finishedAt, ext))
		if activeRev != "" {
			*updates = append(*updates, ReleaseStatusUpdate{
				SourceID: domain.ReleaseEventSourceCCE, ExternalID: ext,
				Status: status, FinishedAt: finishedAt,
			})
		}
	case digestsReplaced(prevDigests, curDigests):
		// 固定标签（如 latest）下镜像标签不变但运行摘要整体替换：仍应记为一次换版本。
		ext := workloadExternalID(in.Target, ns, workloadKindDeployment, name) + ":digest:" + shortHash(prevDigests...) + "->" + shortHash(curDigests...)
		events = append(events, buildCCEEvent(in.Target, ns, workloadKindDeployment, name, domain.ReleaseKindRelease,
			prevImages, curImages, in.ObservedAt, status, finishedAt, ext))
	default:
		// 扩缩容或状态刷新：不产生发版事件；仅对当前活跃 revision 的事件做状态推进。
		if activeRev != "" {
			*updates = append(*updates, ReleaseStatusUpdate{
				SourceID:   domain.ReleaseEventSourceCCE,
				ExternalID: workloadExternalID(in.Target, ns, workloadKindDeployment, name) + ":rev:" + activeRev,
				Status:     status, FinishedAt: finishedAt,
			})
		}
	}
	return events
}

func backfillDeploymentEvents(in ReleaseDetectInput, ns, name string, active *ObservedReplicaSet) []domain.ReleaseEvent {
	// 首次观测：用保留的历史 ReplicaSet 依 revision 顺序回补相邻镜像变化。
	sets := make([]ObservedReplicaSet, 0)
	for _, rs := range in.Snapshot.ReplicaSets {
		if strings.TrimSpace(rs.Namespace) == ns && strings.TrimSpace(rs.Deployment) == name {
			sets = append(sets, rs)
		}
	}
	if len(sets) < 2 {
		return nil
	}
	sort.SliceStable(sets, func(i, j int) bool {
		ri, rj := parseRevision(sets[i].Revision), parseRevision(sets[j].Revision)
		if ri != rj {
			return ri < rj
		}
		if !sets[i].CreatedAt.Equal(sets[j].CreatedAt) {
			return sets[i].CreatedAt.Before(sets[j].CreatedAt)
		}
		return sets[i].Name < sets[j].Name
	})
	var events []domain.ReleaseEvent
	for i := 1; i < len(sets); i++ {
		before := canonicalImages(sets[i-1].Images)
		after := canonicalImages(sets[i].Images)
		if len(after) == 0 || sameImages(before, after) {
			continue
		}
		started := sets[i].CreatedAt
		if started.IsZero() {
			started = in.ObservedAt
		}
		rev := strings.TrimSpace(sets[i].Revision)
		if rev == "" {
			rev = shortHash(after...)
		}
		ext := workloadExternalID(in.Target, ns, workloadKindDeployment, name) + ":rev:" + rev
		events = append(events, buildCCEEvent(in.Target, ns, workloadKindDeployment, name, domain.ReleaseKindRelease,
			before, after, started, domain.ReleaseStatusSuccess, nil, ext))
	}
	_ = active
	return events
}

func detectStatelessWorkload(in ReleaseDetectInput, wl ObservedWorkload, prev domain.ReleaseWorkloadState, hasPrev bool) []domain.ReleaseEvent {
	ns := strings.TrimSpace(wl.Namespace)
	name := strings.TrimSpace(wl.Name)
	kind := strings.TrimSpace(wl.Kind)
	curImages := canonicalImages(wl.Images)
	curDigests := canonicalDigests(wl.ImageDigests)
	if !hasPrev || len(prev.Images) == 0 && len(prev.ImageDigests) == 0 {
		return nil
	}
	var events []domain.ReleaseEvent
	prevImages := canonicalImages(prev.Images)
	prevDigests := canonicalDigests(prev.ImageDigests)
	status, finishedAt := workloadReadiness(wl, nil, in.ObservedAt)
	prefix := workloadExternalID(in.Target, ns, kind, name)
	switch {
	case !sameImages(prevImages, curImages):
		ext := prefix + ":image:" + shortHash(prevImages...) + "->" + shortHash(curImages...)
		events = append(events, buildCCEEvent(in.Target, ns, kind, name, domain.ReleaseKindRelease,
			prevImages, curImages, in.ObservedAt, status, finishedAt, ext))
	case digestsReplaced(prevDigests, curDigests):
		ext := prefix + ":digest:" + shortHash(prevDigests...) + "->" + shortHash(curDigests...)
		events = append(events, buildCCEEvent(in.Target, ns, kind, name, domain.ReleaseKindRelease,
			prevImages, curImages, in.ObservedAt, status, finishedAt, ext))
	}
	return events
}

func deploymentState(in ReleaseDetectInput, ns, name string, wl ObservedWorkload, active *ObservedReplicaSet) domain.ReleaseWorkloadState {
	st := observedState(in, ns, workloadKindDeployment, name, wl)
	if active != nil {
		st.ActiveRevision = strings.TrimSpace(active.Revision)
		st.ActiveReplicaSet = strings.TrimSpace(active.Name)
		if imgs := canonicalImages(active.Images); len(imgs) > 0 {
			st.Images = imgs
		}
	}
	return st
}

func observedState(in ReleaseDetectInput, ns, kind, name string, wl ObservedWorkload) domain.ReleaseWorkloadState {
	return domain.ReleaseWorkloadState{
		IntegrationAccountID: in.Target.AccountID,
		Region:               in.Target.Region,
		CloudClusterID:       in.Target.CloudClusterID,
		Namespace:            ns,
		WorkloadKind:         kind,
		WorkloadName:         name,
		Images:               canonicalImages(wl.Images),
		ImageDigests:         canonicalDigests(wl.ImageDigests),
		ObservedAt:           in.ObservedAt,
	}
}

func workloadReadiness(wl ObservedWorkload, active *ObservedReplicaSet, observedAt time.Time) (domain.ReleaseStatus, *time.Time) {
	desired, ready := wl.Desired, wl.Ready
	if desired <= 0 && active != nil {
		desired, ready = active.Desired, active.Ready
	}
	if strings.TrimSpace(wl.FailedReason) != "" {
		return domain.ReleaseStatusFailed, nil
	}
	if desired > 0 && ready >= desired {
		finished := observedAt
		return domain.ReleaseStatusSuccess, &finished
	}
	return domain.ReleaseStatusRunning, nil
}

func pickActiveReplicaSet(sets []ObservedReplicaSet) *ObservedReplicaSet {
	if len(sets) == 0 {
		return nil
	}
	eligible := make([]ObservedReplicaSet, 0, len(sets))
	for _, rs := range sets {
		if rs.Desired > 0 || rs.Ready > 0 {
			eligible = append(eligible, rs)
		}
	}
	candidates := eligible
	if len(candidates) == 0 {
		candidates = sets
	}
	best := candidates[0]
	for _, rs := range candidates[1:] {
		if replicaSetGreater(rs, best) {
			best = rs
		}
	}
	copyOf := best
	return &copyOf
}

func replicaSetGreater(a, b ObservedReplicaSet) bool {
	ra, rb := parseRevision(a.Revision), parseRevision(b.Revision)
	if ra != rb {
		return ra > rb
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.Name > b.Name
}

func parseRevision(rev string) int {
	n, err := strconv.Atoi(strings.TrimSpace(rev))
	if err != nil {
		return 0
	}
	return n
}

func isOlderRevision(cur, prev string) bool {
	c, p := parseRevision(cur), parseRevision(prev)
	return c > 0 && p > 0 && c < p
}

func buildCCEEvent(target ReleaseEventTarget, ns, kind, name string, evKind domain.ReleaseKind, before, after []string, startedAt time.Time, status domain.ReleaseStatus, finishedAt *time.Time, externalID string) domain.ReleaseEvent {
	imagesBefore := canonicalImages(before)
	imagesAfter := canonicalImages(after)
	if imagesBefore == nil {
		imagesBefore = []string{}
	}
	if imagesAfter == nil {
		imagesAfter = []string{}
	}
	return domain.ReleaseEvent{
		SourceID:     domain.ReleaseEventSourceCCE,
		ExternalID:   externalID,
		ServiceName:  name,
		ClusterID:    target.CloudClusterID,
		Namespace:    ns,
		WorkloadKind: kind,
		WorkloadName: name,
		ImagesBefore: imagesBefore,
		ImagesAfter:  imagesAfter,
		Kind:         evKind,
		StartedAt:    startedAt,
		FinishedAt:   finishedAt,
		Status:       status,
		Origin:       domain.ReleaseOriginCCE,
	}
}

func workloadExternalID(target ReleaseEventTarget, ns, kind, name string) string {
	clusterKey := strings.TrimSpace(target.CloudClusterID)
	if clusterKey == "" {
		clusterKey = strings.TrimSpace(target.ClusterResourceID)
	}
	return "cce:" + clusterKey + ":" + ns + ":" + kind + ":" + name
}

func stateKey(ns, kind, name string) string {
	return strings.TrimSpace(ns) + "|" + strings.ToLower(strings.TrimSpace(kind)) + "|" + strings.TrimSpace(name)
}

func canonicalImages(images []string) []string {
	out := make([]string, 0, len(images))
	seen := map[string]bool{}
	for _, raw := range images {
		img := strings.TrimSpace(raw)
		if img == "" || seen[img] {
			continue
		}
		seen[img] = true
		out = append(out, img)
	}
	sort.Strings(out)
	return out
}

func sameImages(a, b []string) bool {
	ca, cb := canonicalImages(a), canonicalImages(b)
	if len(ca) != len(cb) {
		return false
	}
	for i := range ca {
		if ca[i] != cb[i] {
			return false
		}
	}
	return true
}

func canonicalDigests(digests []string) []string {
	out := make([]string, 0, len(digests))
	seen := map[string]bool{}
	for _, raw := range digests {
		d := normalizeImageDigest(raw)
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

func normalizeImageDigest(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.Index(s, "sha256:"); idx >= 0 {
		return s[idx:]
	}
	return s
}

// digestsReplaced 判定运行镜像摘要是否发生“整体替换”：两侧非空且完全没有交集。
// 滚动发布期间同一工作负载会短暂并存新旧 Pod（{旧,新} → {新} 或反向），集合有交集时不是
// 固定标签换版本，避免把副本收敛/扩缩容误报成 release。
func digestsReplaced(prev, cur []string) bool {
	if len(prev) == 0 || len(cur) == 0 {
		return false
	}
	prevSet := make(map[string]bool, len(prev))
	for _, digest := range prev {
		prevSet[digest] = true
	}
	for _, digest := range cur {
		if prevSet[digest] {
			return false
		}
	}
	return true
}

func shortHash(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:6])
}
