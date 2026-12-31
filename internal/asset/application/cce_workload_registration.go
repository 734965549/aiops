package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// CCE 观测工作负载自动登记为服务（步骤 12.2，ops/change-contract.md §7）。
//
// 口径：真实运行对象无需模型判断或人工确认；登记在账号既有云应用（cloud-<provider>-<account>）下，
// 不猜测业务应用和环境；resource_type=service，来源 cce_observation，verified=true（CCE Kubernetes API 观测）。
// 生成的资源可被步骤 14 的 service.name → 工作负载绑定按名称+命名空间命中。

const cceWorkloadCloudResourceType = "cce_workload"

// CCEWorkloadServiceInput 一条 CCE 观测到的工作负载。
type CCEWorkloadServiceInput struct {
	AccountID         string
	Provider          string
	Region            string
	ClusterResourceID string
	CloudClusterID    string
	Namespace         string
	WorkloadKind      string
	WorkloadName      string
}

type cceWorkloadResourceUpserter interface {
	UpsertCCEObservedWorkloads(ctx context.Context, resources []*domain.Resource) (int, error)
}

// CCEWorkloadRegistrationService 把 CCE 观测到的工作负载幂等登记为 CMDB 服务资源。
type CCEWorkloadRegistrationService struct {
	apps      domain.ApplicationRepository
	resources cceWorkloadResourceUpserter
	now       func() time.Time
	newID     func() string
}

func NewCCEWorkloadRegistrationService(apps domain.ApplicationRepository, resources cceWorkloadResourceUpserter) *CCEWorkloadRegistrationService {
	return &CCEWorkloadRegistrationService{apps: apps, resources: resources, now: time.Now, newID: uuid.NewString}
}

// EnsureCCEWorkloadServices 批量确保云应用存在并 upsert 工作负载服务资源。
// 输入重复项按云资源唯一键去重；单账号云应用缺失时自动创建（origin=cloud_sync）。
func (s *CCEWorkloadRegistrationService) EnsureCCEWorkloadServices(ctx context.Context, workloads []CCEWorkloadServiceInput) error {
	if s == nil || s.apps == nil || s.resources == nil || len(workloads) == 0 {
		return nil
	}
	now := s.now().UTC()
	appIDs := map[string]string{}
	seen := map[string]bool{}
	resources := make([]*domain.Resource, 0, len(workloads))
	for _, in := range workloads {
		accountID := strings.TrimSpace(in.AccountID)
		region := strings.TrimSpace(in.Region)
		namespace := strings.TrimSpace(in.Namespace)
		kind := strings.TrimSpace(in.WorkloadKind)
		name := strings.TrimSpace(in.WorkloadName)
		if accountID == "" || region == "" || namespace == "" || kind == "" || name == "" {
			continue
		}
		appID, ok := appIDs[accountID]
		if !ok {
			ensured, err := s.ensureCloudApplication(ctx, accountID, strings.TrimSpace(in.Provider))
			if err != nil {
				logger.From(ctx).Warn("ensure cloud application for cce workload registration failed",
					logger.String("account_id", accountID), logger.Error(err))
				continue
			}
			appID = ensured
			appIDs[accountID] = appID
		}
		cloudResourceID := cceWorkloadCloudResourceID(strings.TrimSpace(in.CloudClusterID), strings.TrimSpace(in.ClusterResourceID), namespace, kind, name)
		resourceKey := strings.Join([]string{accountID, region, cceWorkloadCloudResourceType, cloudResourceID}, "\x00")
		if seen[resourceKey] {
			continue
		}
		seen[resourceKey] = true
		labels := map[string]string{
			"cluster_id":          strings.TrimSpace(in.CloudClusterID),
			"cluster_resource_id": strings.TrimSpace(in.ClusterResourceID),
			"namespace":           namespace,
			"workload_kind":       kind,
			"workload_name":       name,
		}
		verifiedAt := now
		resources = append(resources, &domain.Resource{
			ID:                   s.newID(),
			ApplicationID:        appID,
			Name:                 name,
			ResourceType:         "service",
			Namespace:            namespace,
			Source:               domain.ResourceSourceCCEObservation,
			IntegrationAccountID: accountID,
			CloudResourceID:      cloudResourceID,
			CloudResourceType:    cceWorkloadCloudResourceType,
			Region:               region,
			SyncStatus:           domain.SyncStatusActive,
			LastSyncedAt:         &verifiedAt,
			Labels:               labels,
			Verified:             true,
			VerificationSource:   domain.VerificationSourceCCEKubeAPI,
			VerifiedAt:           &verifiedAt,
			TrustLevel:           domain.TrustT3,
		})
	}
	if len(resources) == 0 {
		return nil
	}
	if _, err := s.resources.UpsertCCEObservedWorkloads(ctx, resources); err != nil {
		return fmt.Errorf("upsert cce observed workloads: %w", err)
	}
	return nil
}

func (s *CCEWorkloadRegistrationService) ensureCloudApplication(ctx context.Context, accountID, provider string) (string, error) {
	appID := cloudApplicationID(accountID)
	app, err := s.apps.GetByID(ctx, appID)
	if err == nil && app != nil {
		return appID, nil
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return "", err
	}
	if provider == "" {
		provider = "huawei_cloud"
	}
	created := &domain.Application{
		ID:          appID,
		Name:        cloudApplicationName(provider, accountID),
		Environment: "cloud",
		Description: fmt.Sprintf("Auto-created cloud sync application for account %s", accountID),
		Origin:      domain.ApplicationOriginCloudSync,
	}
	if createErr := s.apps.Create(ctx, created); createErr != nil && !errors.Is(createErr, domain.ErrAlreadyExists) {
		return "", createErr
	}
	return appID, nil
}

// cceWorkloadCloudResourceID 生成稳定的工作负载云资源标识（集群/命名空间/类型/名称）。
// 超过列宽上限时追加完整内容的 sha256 摘要前缀，既保持唯一又不超过 255 字符。
func cceWorkloadCloudResourceID(cloudClusterID, clusterResourceID, namespace, kind, name string) string {
	cluster := cloudClusterID
	if cluster == "" {
		cluster = clusterResourceID
	}
	raw := cluster + "/" + namespace + "/" + kind + "/" + name
	if utf8.RuneCountInString(raw) <= 255 {
		return raw
	}
	sum := sha256.Sum256([]byte(raw))
	return raw[:180] + ":" + hex.EncodeToString(sum[:8])
}
