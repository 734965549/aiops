package main

import (
	aiapp "github.com/734965549/aiops/internal/ai/application"
	aihttp "github.com/734965549/aiops/internal/ai/interfaces/http"
)

// wireAlertClusterService 装配多告警聚合服务：REST 与对话只读工具
// alert.cluster.analyze 共用同一实例（独立文件避免 main.go/helpers.go 触及行数上限）。
func wireAlertClusterService(chat *aiapp.ChatService, handler *aihttp.Handler, reader aiapp.AlertReader, topology aiapp.CMDBTopologyPort) {
	svc := aiapp.NewAlertClusterService(reader, topology)
	handler.SetAlertClusterService(svc)
	chat.SetAlertClusterService(svc)
}
