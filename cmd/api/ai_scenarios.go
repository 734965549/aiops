package main

import (
	aiengine "github.com/734965549/aiops/internal/ai/engine"
	dcsscenario "github.com/734965549/aiops/internal/ai/scenario/dcs"
	dmsscenario "github.com/734965549/aiops/internal/ai/scenario/dms"
	ecsprocscenario "github.com/734965549/aiops/internal/ai/scenario/ecsproc"
	elbscenario "github.com/734965549/aiops/internal/ai/scenario/elb"
	evsscenario "github.com/734965549/aiops/internal/ai/scenario/evs"
	genericscenario "github.com/734965549/aiops/internal/ai/scenario/generic"
	hostsatscenario "github.com/734965549/aiops/internal/ai/scenario/hostsat"
	k8sscenario "github.com/734965549/aiops/internal/ai/scenario/k8s"
	networkscenario "github.com/734965549/aiops/internal/ai/scenario/network"
	obsscenario "github.com/734965549/aiops/internal/ai/scenario/obs"
	pglongtxscenario "github.com/734965549/aiops/internal/ai/scenario/pglongtx"
	rdsconnscenario "github.com/734965549/aiops/internal/ai/scenario/rdsconn"
	rdsinstscenario "github.com/734965549/aiops/internal/ai/scenario/rdsinst"
	storagescenario "github.com/734965549/aiops/internal/ai/scenario/storage"
)

// registerAIScenarios 注册诊断引擎场景包（adr 决策 7；批次 4.2 起 v2 是唯一生成内核，
// 灰度开关已退役）。独立文件承载场景清单，避免 cmd/api/main.go 持续膨胀。
func registerAIScenarios() {
	aiengine.RegisterScenario(genericscenario.New())
	aiengine.RegisterScenario(pglongtxscenario.New())
	aiengine.RegisterScenario(hostsatscenario.New())
	aiengine.RegisterScenario(rdsconnscenario.New())
	aiengine.RegisterScenario(elbscenario.New())
	aiengine.RegisterScenario(evsscenario.New())
	aiengine.RegisterScenario(dmsscenario.New())
	aiengine.RegisterScenario(dcsscenario.New())
	aiengine.RegisterScenario(rdsinstscenario.New())
	aiengine.RegisterScenario(ecsprocscenario.New())
	aiengine.RegisterScenario(obsscenario.New())
	aiengine.RegisterScenario(networkscenario.New())
	aiengine.RegisterScenario(storagescenario.New())
	aiengine.RegisterScenario(k8sscenario.New())
}
