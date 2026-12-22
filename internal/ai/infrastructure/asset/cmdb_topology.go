package asset

import (
	"context"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

const defaultCMDBTopologyTimeout = 5 * time.Second

// CMDBTopologyReader 是 CMDB 拓扑证据读取的最小 asset 用例面（由 assetapp.AssetService 实现）。
type CMDBTopologyReader interface {
	GetCMDBTopologyEvidence(ctx context.Context, userID string, q assetapp.CMDBTopologyEvidenceQuery) (*assetapp.CMDBTopologyEvidenceResult, error)
}

// CMDBTopologyAdapter 把 CMDB 资源关系读取适配为 AI 诊断证据端口。
// 数据范围由 asset 应用层逐资源校验；本层只做状态映射与超时收敛。
type CMDBTopologyAdapter struct {
	reader  CMDBTopologyReader
	timeout time.Duration
}

func NewCMDBTopologyAdapter(reader CMDBTopologyReader) *CMDBTopologyAdapter {
	return &CMDBTopologyAdapter{reader: reader, timeout: defaultCMDBTopologyTimeout}
}

var _ aiapp.CMDBTopologyPort = (*CMDBTopologyAdapter)(nil)

func (a *CMDBTopologyAdapter) Get(ctx context.Context, userID string, q aiapp.CMDBTopologyQuery) (*aiapp.CMDBTopologyResult, error) {
	if a == nil || a.reader == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ai cmdb topology reader is not configured")
	}
	queryCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	raw, err := a.reader.GetCMDBTopologyEvidence(queryCtx, userID, assetapp.CMDBTopologyEvidenceQuery{
		ResourceID: q.ResourceID, CloudResourceID: q.CloudResourceID,
		AccountID: q.AccountID, Region: q.Region, CloudResourceType: q.CloudResourceType,
		ApplicationID: q.ApplicationID, MaxNodes: q.MaxNodes, MaxEdges: q.MaxEdges,
	})
	if err != nil {
		if apperr.CodeOf(err) == apperr.CodePermissionDenied {
			return &aiapp.CMDBTopologyResult{Status: aiapp.EvidenceStatusPermissionDenied, Reason: "data_scope_denied"}, nil
		}
		return &aiapp.CMDBTopologyResult{Status: aiapp.EvidenceStatusError, Reason: "cmdb topology query failed"}, nil
	}
	if raw == nil {
		return &aiapp.CMDBTopologyResult{Status: aiapp.EvidenceStatusError, Reason: "empty cmdb topology result"}, nil
	}
	out := &aiapp.CMDBTopologyResult{
		Status: raw.Status, Reason: raw.Reason,
		AnchorResourceID: raw.AnchorResourceID, AnchorApplicationID: raw.AnchorApplicationID,
		Nodes:                   make([]aiapp.CMDBTopologyNode, 0, len(raw.Nodes)),
		Edges:                   make([]aiapp.CMDBTopologyEdge, 0, len(raw.Edges)),
		Truncated:               raw.Truncated,
		Limitations:             append([]string(nil), raw.Limitations...),
		ExcludedHypothesisEdges: raw.ExcludedHypothesisEdges,
	}
	if raw.Status == assetapp.CMDBTopologyEvidenceStatusOK {
		out.Status = aiapp.EvidenceStatusOK
	} else {
		out.Status = aiapp.EvidenceStatusSkipped
		out.Reason = strings.TrimSpace(raw.Reason)
		if out.Reason == "" {
			out.Reason = raw.Status
		}
	}
	for _, node := range raw.Nodes {
		out.Nodes = append(out.Nodes, aiapp.CMDBTopologyNode{
			ResourceID: node.ResourceID, Name: node.Name,
			ApplicationID: node.ApplicationID, ApplicationName: node.ApplicationName,
			ResourceType: node.ResourceType, CloudResourceType: node.CloudResourceType,
			CloudResourceID: node.CloudResourceID, Region: node.Region,
			SyncStatus: node.SyncStatus, Source: node.Source,
			TrustLevel: node.TrustLevel, Anchor: node.Anchor,
		})
	}
	for _, edge := range raw.Edges {
		out.Edges = append(out.Edges, aiapp.CMDBTopologyEdge{
			EdgeID:           edge.EdgeID,
			SourceResourceID: edge.SourceResourceID, SourceName: edge.SourceName,
			TargetResourceID: edge.TargetResourceID, TargetName: edge.TargetName,
			RelationType: edge.RelationType, Origin: edge.Origin, TrustLevel: edge.TrustLevel,
			EvidenceRefs: append([]string(nil), edge.EvidenceRefs...), AIRunID: edge.AIRunID,
			Confidence: edge.Confidence, ReasoningSummary: edge.ReasoningSummary,
		})
	}
	return out, nil
}
