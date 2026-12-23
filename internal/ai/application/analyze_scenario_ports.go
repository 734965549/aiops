package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// AnalyzeService 场景化证据端口装配与工具授权（拆分自 analyze_service.go，保持文件规模）。

func (s *AnalyzeService) SetObservationEvidencePorts(logs ApplicationLogEvidencePort, traces TraceEvidencePort, topology TopologyGetPort, resolver ApplicationLogServiceResolver) {
	if s == nil {
		return
	}
	s.diagnosticAppLogs = logs
	s.diagnosticTraces = traces
	s.topologyGet = topology
	s.serviceResolver = resolver
}

func (s *AnalyzeService) SetRDSParameters(port RDSParametersPort) {
	if s != nil {
		s.rdsParameters = port
	}
}

func (s *AnalyzeService) SetApplicationMetrics(port ApplicationMetricsEvidencePort) {
	if s != nil {
		s.diagnosticAppMetrics = port
	}
}

// SetCMDBTopology 注入 CMDB 拓扑证据端口（第三段：通用诊断关系证据）。
func (s *AnalyzeService) SetCMDBTopology(port CMDBTopologyPort) {
	if s != nil {
		s.cmdbTopology = port
	}
}

// SetELBBackendHealth 注入 ELB 后端健康明细证据端口（云侧 ELB OpenAPI）。
func (s *AnalyzeService) SetELBBackendHealth(port ELBBackendHealthPort) {
	if s != nil {
		s.elbBackendHealth = port
	}
}

func (s *AnalyzeService) authorizeAnalysisTool(ctx context.Context, userID, toolCode string) (bool, string, string) {
	validator, ok := s.tools.(ChatToolGateway)
	if !ok {
		return false, "", "tool authorization unavailable"
	}
	resp, err := validator.Validate(ctx, toolgateway.ToolRequest{
		UserID: userID, ToolCode: toolCode,
		RequiredPermission: "app:ai.analysis:analyze", SkipDataScope: true,
	})
	if err != nil {
		return false, "", "tool authorization failed"
	}
	if resp == nil || !resp.Allowed {
		reason := "tool permission denied"
		mode := ""
		if resp != nil {
			mode = resp.Mode
			if strings.TrimSpace(resp.Reason) != "" {
				reason = resp.Reason
			}
		}
		return false, mode, reason
	}
	return true, resp.Mode, ""
}
