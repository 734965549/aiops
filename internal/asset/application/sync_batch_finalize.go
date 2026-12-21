package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
)

// 本文件承载同步批次终态决策职责：partial 信号累积、终态分类与持久化闭包。
// 从 sync_service.go 拆出（批次终态判定是独立于同步主循环编排的纯决策逻辑，
// 拆分后主循环文件回到架构基线内）。决策不变式见 ops/huawei-ces-sync-contract.md。
const (
	// syncBatchSignalProductNamesEmpty 表示这轮同步的资源组 product_names 为空，属于需要降级到 partial 的结构化信号。
	syncBatchSignalProductNamesEmpty = "product_names_empty"
	// syncBatchSignalMaxResourcesReached 表示 provider 因达到上限而截断，属于需要降级到 partial 的结构化信号。
	syncBatchSignalMaxResourcesReached = "max_resources_reached"
)

type syncBatchPartialState struct {
	LeaseLost   bool
	Signals     []string
	FailedCount int
	Errors      []string
}

func (s *syncBatchPartialState) NoteFailure() { s.FailedCount++ }

func (s *syncBatchPartialState) MarkSignal(signal string) {
	signal = strings.TrimSpace(signal)
	if signal == "" {
		return
	}
	for _, existing := range s.Signals {
		if existing == signal {
			return
		}
	}
	s.Signals = append(s.Signals, signal)
}

func (s *syncBatchPartialState) AddError(msg string) {
	if msg != "" {
		s.Errors = append(s.Errors, msg)
	}
}

type syncBatchFinalizationDecision struct {
	status  string
	message string
	summary *SyncBatchSummaryDTO
	persist func(context.Context) error
}

type syncBatchFinalizationSignals struct {
	leaseLost           bool
	partialLeaseLost    bool
	hasStaleScope       bool
	maxResourcesReached bool
	failedCount         int
	createdCount        int
	updatedCount        int
	failedScopesCount   int
	partialSignals      []string
	summaryIsPartial    bool
}

func buildSyncBatchFinalizationSignals(batch *domain.SyncBatch, summary *SyncBatchSummaryDTO, partialState syncBatchPartialState, leaseLost, hasStaleScope, maxResourcesReached bool) syncBatchFinalizationSignals {
	signals := syncBatchFinalizationSignals{
		leaseLost:           leaseLost,
		partialLeaseLost:    partialState.LeaseLost,
		hasStaleScope:       hasStaleScope,
		maxResourcesReached: maxResourcesReached,
		failedCount:         batch.FailedCount,
		createdCount:        batch.CreatedCount,
		updatedCount:        batch.UpdatedCount,
		partialSignals:      append([]string(nil), partialState.Signals...),
	}
	if summary != nil {
		signals.failedScopesCount = len(summary.FailedScopes)
		signals.summaryIsPartial = summary.ProductNamesEmpty || summary.MaxResourcesReached || len(summary.QueryFailedTypes) > 0 || len(summary.ConversionFailedTypes) > 0 || len(summary.EnrichmentFailedTypes) > 0 || len(summary.FailedScopes) > 0
	}
	return signals
}

func sliceContainsString(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}

func isPartialFinalization(signals syncBatchFinalizationSignals) bool {
	return len(signals.partialSignals) > 0 || signals.failedScopesCount > 0 || signals.failedCount > 0 || signals.maxResourcesReached || signals.summaryIsPartial
}

func classifySyncBatchFinalizationSignals(signals syncBatchFinalizationSignals) (status string, message string) {
	if signals.leaseLost || signals.partialLeaseLost {
		return domain.SyncBatchStatusFailed, "sync cancelled or timed out"
	}
	if signals.failedCount > 0 && signals.createdCount+signals.updatedCount == 0 && !signals.hasStaleScope {
		return domain.SyncBatchStatusFailed, "sync failed"
	}
	if signals.createdCount == 0 && signals.updatedCount == 0 && !signals.hasStaleScope && signals.failedScopesCount == 0 && len(signals.partialSignals) == 0 && !signals.summaryIsPartial {
		return domain.SyncBatchStatusFailed, "sync produced no results"
	}
	if isPartialFinalization(signals) {
		return domain.SyncBatchStatusPartial, "sync completed with partial results"
	}
	return domain.SyncBatchStatusSuccess, "ok"
}

func buildSyncBatchFinalizationDecision(
	batches domain.SyncBatchRepository,
	batch *domain.SyncBatch,
	accountID string,
	summary *SyncBatchSummaryDTO,
	signals syncBatchFinalizationSignals,
	message string,
) syncBatchFinalizationDecision {
	status, fallbackMessage := classifySyncBatchFinalizationSignals(signals)
	message = truncateMessage(defaultIfEmpty(message, fallbackMessage))
	if signals.leaseLost || signals.partialLeaseLost {
		message = truncateMessage("sync cancelled or timed out")
	}
	return syncBatchFinalizationDecision{status: status, message: message, summary: summary, persist: func(termCtx context.Context) error {
		if status == domain.SyncBatchStatusSuccess {
			_, err := batches.FinalizeSuccess(termCtx, batch, accountID, batch.StartedAt)
			return err
		}
		return batches.Update(termCtx, batch)
	}}
}

func buildSyncBatchFinalization(
	batches domain.SyncBatchRepository,
	batch *domain.SyncBatch,
	accountID string,
	message string,
	syncSummaries []obsapp.CloudSyncSummary,
	partialState syncBatchPartialState,
	leaseLost bool,
	hasStaleScope bool,
	maxResourcesReached bool,
) syncBatchFinalizationDecision {
	summary := buildSyncBatchSummaryDTO(syncSummaries)
	signals := buildSyncBatchFinalizationSignals(batch, summary, partialState, leaseLost, hasStaleScope, maxResourcesReached)
	return buildSyncBatchFinalizationDecision(batches, batch, accountID, summary, signals, message)
}

func defaultIfEmpty(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
