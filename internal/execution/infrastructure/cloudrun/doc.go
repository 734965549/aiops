// Package cloudrun 批次 9：cloud_run_command 介体的华为云 COC（云运维中心）直连执行基础设施。
//
// 执行模型：目标 ECS 实例无平台 agent，平台 API 进程内 worker 直接调用 COC API：
// 创建/复用预注册脚本 → 对实例发起执行 → 轮询工单与实例结果。
// 前置条件：目标实例 UniAgent 在线；平台出网可达 coc.{region}.myhuaweicloud.com。
//
// 安全约束：AK/SK 仅在本包内部流转，禁止写入日志、响应、审计明文或步骤 output。
package cloudrun
