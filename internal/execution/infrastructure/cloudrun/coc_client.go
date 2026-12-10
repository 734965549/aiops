package cloudrun

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	coc "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/coc/v1"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/services/coc/v1/model"
)

const defaultCOCTimeout = 30 * time.Second

// COCClient 华为云 COC 脚本执行客户端，实现 application.CloudRunClient。
// v1 单实例语义：ExecuteScript 单批单实例，GetInstanceResult 固定批次 1。
type COCClient struct {
	// endpointTemplate 默认 https://coc.{region}.myhuaweicloud.com；测试可整体覆盖。
	endpointOverride string
	timeout          time.Duration
}

var _ application.CloudRunClient = (*COCClient)(nil)

func NewCOCClient() *COCClient {
	return &COCClient{timeout: defaultCOCTimeout}
}

// newCOCClientForTest 允许测试注入 httptest endpoint。
func newCOCClientForTest(endpoint string) *COCClient {
	return &COCClient{endpointOverride: endpoint, timeout: defaultCOCTimeout}
}

// EnsureScript 先按精确名称查找复用，缺失则创建；脚本名租户内唯一，调用方保证 deterministic 命名。
func (c *COCClient) EnsureScript(ctx context.Context, cred application.HuaweiCloudCredential, region, name, content, riskLevel string) (string, error) {
	if err := c.validateInput(cred, region); err != nil {
		return "", err
	}
	name = strings.TrimSpace(name)
	content = strings.TrimSpace(content)
	if name == "" || content == "" {
		return "", apperr.New(apperr.CodeInvalidArgument, "script name and content are required")
	}
	client, err := c.newSDKClient(cred, region)
	if err != nil {
		return "", err
	}

	uuid, found, err := c.findScriptByName(ctx, client, cred, name)
	if err != nil {
		return "", err
	}
	if found {
		return uuid, nil
	}

	risk, err := toRiskLevel(riskLevel)
	if err != nil {
		return "", err
	}
	version := "1.0.0"
	body := &model.AddScriptModel{
		Name:        name,
		Description: "aiops cloud_run_command managed script",
		Type:        model.GetAddScriptModelTypeEnum().SHELL,
		Content:     content,
		Properties: &model.ScriptPropertiesModel{
			RiskLevel: risk,
			Version:   version,
		},
	}
	request := &model.CreateScriptRequest{Body: body}
	if cred.ProjectID != "" {
		request.XProjectId = &cred.ProjectID
	}
	response, err := callWithContext(ctx, func() (*model.CreateScriptResponse, error) {
		return client.CreateScript(request)
	})
	if err != nil {
		logCOCFailure(ctx, "create script", region, err)
		return "", mapCOCError(err)
	}
	if response == nil || response.Data == nil || strings.TrimSpace(*response.Data) == "" {
		return "", apperr.New(apperr.CodeUnavailable, "huawei coc create script returned empty uuid")
	}
	return strings.TrimSpace(*response.Data), nil
}

// ExecuteScript 对单个 ECS 实例发起脚本执行，返回 execute_uuid。
func (c *COCClient) ExecuteScript(ctx context.Context, cred application.HuaweiCloudCredential, region, scriptUUID, instanceID string, timeoutSec int) (string, error) {
	if err := c.validateInput(cred, region); err != nil {
		return "", err
	}
	scriptUUID = strings.TrimSpace(scriptUUID)
	instanceID = strings.TrimSpace(instanceID)
	if scriptUUID == "" || instanceID == "" {
		return "", apperr.New(apperr.CodeInvalidArgument, "script_uuid and instance_id are required")
	}
	if timeoutSec <= 5 || timeoutSec >= 1800 {
		return "", apperr.New(apperr.CodeInvalidArgument, "timeout_sec must satisfy 5 < timeout < 1800")
	}
	client, err := c.newSDKClient(cred, region)
	if err != nil {
		return "", err
	}

	body := &model.ScriptExecuteModel{
		ExecuteParam: &model.ScriptExecuteParam{
			Timeout:     int32(timeoutSec),
			SuccessRate: 100,
			ExecuteUser: "root",
		},
		ExecuteBatches: []model.ExecuteInstancesBatchInfo{
			{
				BatchIndex: 1,
				TargetInstances: []model.ExecuteResourceInstance{
					{ResourceId: instanceID, RegionId: region},
				},
				RotationStrategy: model.GetExecuteInstancesBatchInfoRotationStrategyEnum().CONTINUE,
			},
		},
	}
	request := &model.ExecuteScriptRequest{ScriptUuid: scriptUUID, Body: body}
	if cred.ProjectID != "" {
		request.XProjectId = &cred.ProjectID
	}
	response, err := callWithContext(ctx, func() (*model.ExecuteScriptResponse, error) {
		return client.ExecuteScript(request)
	})
	if err != nil {
		logCOCFailure(ctx, "execute script", region, err)
		return "", mapCOCError(err)
	}
	if response == nil || response.Data == nil || strings.TrimSpace(*response.Data) == "" {
		return "", apperr.New(apperr.CodeUnavailable, "huawei coc execute script returned empty execute_uuid")
	}
	return strings.TrimSpace(*response.Data), nil
}

// GetScriptOrder 查询工单级状态。
func (c *COCClient) GetScriptOrder(ctx context.Context, cred application.HuaweiCloudCredential, region, executeUUID string) (application.CloudRunScriptOrder, error) {
	if err := c.validateInput(cred, region); err != nil {
		return application.CloudRunScriptOrder{}, err
	}
	executeUUID = strings.TrimSpace(executeUUID)
	if executeUUID == "" {
		return application.CloudRunScriptOrder{}, apperr.New(apperr.CodeInvalidArgument, "execute_uuid is required")
	}
	client, err := c.newSDKClient(cred, region)
	if err != nil {
		return application.CloudRunScriptOrder{}, err
	}
	request := &model.GetScriptJobInfoRequest{ExecuteUuid: executeUUID}
	if cred.ProjectID != "" {
		request.XProjectId = &cred.ProjectID
	}
	response, err := callWithContext(ctx, func() (*model.GetScriptJobInfoResponse, error) {
		return client.GetScriptJobInfo(request)
	})
	if err != nil {
		logCOCFailure(ctx, "get script order", region, err)
		return application.CloudRunScriptOrder{}, mapCOCError(err)
	}
	if response == nil || response.Data == nil {
		return application.CloudRunScriptOrder{}, apperr.New(apperr.CodeUnavailable, "huawei coc script order returned empty data")
	}
	order := application.CloudRunScriptOrder{}
	if response.Data.Status != nil {
		order.Status = response.Data.Status.Value()
	}
	if response.Data.ExecuteCosts != nil {
		order.ExecuteCosts = *response.Data.ExecuteCosts
	}
	return order, nil
}

// GetInstanceResult 查询批次 1 内单实例执行结果（状态+执行日志）。
func (c *COCClient) GetInstanceResult(ctx context.Context, cred application.HuaweiCloudCredential, region, executeUUID string) (application.CloudRunInstanceResult, error) {
	if err := c.validateInput(cred, region); err != nil {
		return application.CloudRunInstanceResult{}, err
	}
	executeUUID = strings.TrimSpace(executeUUID)
	if executeUUID == "" {
		return application.CloudRunInstanceResult{}, apperr.New(apperr.CodeInvalidArgument, "execute_uuid is required")
	}
	client, err := c.newSDKClient(cred, region)
	if err != nil {
		return application.CloudRunInstanceResult{}, err
	}
	request := &model.GetScriptJobBatchRequest{
		ExecuteUuid: executeUUID,
		BatchIndex:  1,
		Limit:       10,
	}
	if cred.ProjectID != "" {
		request.XProjectId = &cred.ProjectID
	}
	response, err := callWithContext(ctx, func() (*model.GetScriptJobBatchResponse, error) {
		return client.GetScriptJobBatch(request)
	})
	if err != nil {
		logCOCFailure(ctx, "get script job batch", region, err)
		return application.CloudRunInstanceResult{}, mapCOCError(err)
	}
	if response == nil || response.Data == nil || response.Data.ExecuteInstances == nil || len(*response.Data.ExecuteInstances) == 0 {
		return application.CloudRunInstanceResult{}, apperr.New(apperr.CodeUnavailable, "huawei coc batch returned no instance result")
	}
	instance := (*response.Data.ExecuteInstances)[0]
	result := application.CloudRunInstanceResult{}
	if instance.Status != nil {
		result.Status = instance.Status.Value()
	}
	if instance.Message != nil {
		result.Message = *instance.Message
	}
	if instance.ExecuteCosts != nil {
		result.ExecuteCosts = *instance.ExecuteCosts
	}
	return result, nil
}

// findScriptByName 经 name_like 查询后精确匹配名称，返回首个命中脚本 uuid。
func (c *COCClient) findScriptByName(ctx context.Context, client *coc.CocClient, cred application.HuaweiCloudCredential, name string) (string, bool, error) {
	request := &model.ListScriptsRequest{
		Limit:    50,
		NameLike: &name,
	}
	if cred.ProjectID != "" {
		request.XProjectId = &cred.ProjectID
	}
	response, err := callWithContext(ctx, func() (*model.ListScriptsResponse, error) {
		return client.ListScripts(request)
	})
	if err != nil {
		logCOCFailure(ctx, "list scripts", "", err)
		return "", false, mapCOCError(err)
	}
	if response == nil || response.Data == nil {
		return "", false, nil
	}
	for _, item := range response.Data.Data {
		if item.Name == name && strings.TrimSpace(item.ScriptUuid) != "" {
			return strings.TrimSpace(item.ScriptUuid), true, nil
		}
	}
	return "", false, nil
}

func (c *COCClient) validateInput(cred application.HuaweiCloudCredential, region string) error {
	if c == nil {
		return apperr.New(apperr.CodeUnavailable, "huawei coc client is not configured")
	}
	if strings.TrimSpace(region) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "region is required")
	}
	if strings.TrimSpace(cred.AccessKey) == "" || strings.TrimSpace(cred.SecretKey) == "" {
		return apperr.New(apperr.CodeFailedPrecondition, "huawei ak/sk credential is required")
	}
	return nil
}

func (c *COCClient) newSDKClient(cred application.HuaweiCloudCredential, region string) (*coc.CocClient, error) {
	endpoint := c.endpointOverride
	if endpoint == "" {
		var err error
		endpoint, err = buildCOCEndpoint(region)
		if err != nil {
			return nil, err
		}
	}
	authBuilder := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey)
	if cred.ProjectID != "" {
		authBuilder = authBuilder.WithProjectId(cred.ProjectID)
	}
	timeout := c.timeout
	if timeout <= 0 {
		timeout = defaultCOCTimeout
	}
	client := coc.NewCocClient(
		coc.CocClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(timeout)).
			WithCredential(authBuilder.Build()).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei coc client failed")
	}
	return client, nil
}

// buildCOCEndpoint 构造并校验 COC endpoint，region 仅允许华为云 region 字符集。
func buildCOCEndpoint(region string) (string, error) {
	region = strings.TrimSpace(region)
	if region == "" {
		return "", apperr.New(apperr.CodeInvalidArgument, "region is required")
	}
	for _, r := range region {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
			return "", apperr.New(apperr.CodeInvalidArgument, "region contains invalid characters")
		}
	}
	return fmt.Sprintf("https://coc.%s.myhuaweicloud.com", region), nil
}

func toRiskLevel(riskLevel string) (model.ScriptPropertiesModelRiskLevel, error) {
	switch strings.ToLower(strings.TrimSpace(riskLevel)) {
	case "", "low":
		return model.GetScriptPropertiesModelRiskLevelEnum().LOW, nil
	case "medium":
		return model.GetScriptPropertiesModelRiskLevelEnum().MEDIUM, nil
	case "high", "critical":
		return model.GetScriptPropertiesModelRiskLevelEnum().HIGH, nil
	default:
		return model.ScriptPropertiesModelRiskLevel{}, apperr.New(apperr.CodeInvalidArgument, "unsupported coc script risk level")
	}
}

// callWithContext 执行不接收 ctx 的华为 SDK 同步调用，与 observability sdk_call 同语义。
func callWithContext[T any](ctx context.Context, call func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := call()
		done <- result{value: value, err: err}
	}()
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case r := <-done:
		return r.value, r.err
	}
}

func logCOCFailure(ctx context.Context, op, region string, err error) {
	fields := []logger.Field{
		logger.String("operation", op),
		logger.String("error_code", string(apperr.CodeOf(mapCOCError(err)))),
	}
	if region != "" {
		fields = append(fields, logger.String("region", region))
	}
	logger.From(ctx).Warn("huawei coc request failed", fields...)
}
