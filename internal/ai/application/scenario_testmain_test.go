package application

import (
	"os"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/dcs"
	"github.com/734965549/aiops/internal/ai/scenario/dms"
	"github.com/734965549/aiops/internal/ai/scenario/ecsproc"
	"github.com/734965549/aiops/internal/ai/scenario/elb"
	"github.com/734965549/aiops/internal/ai/scenario/evs"
	"github.com/734965549/aiops/internal/ai/scenario/generic"
	"github.com/734965549/aiops/internal/ai/scenario/hostsat"
	"github.com/734965549/aiops/internal/ai/scenario/k8s"
	"github.com/734965549/aiops/internal/ai/scenario/network"
	"github.com/734965549/aiops/internal/ai/scenario/obs"
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
	"github.com/734965549/aiops/internal/ai/scenario/rdsconn"
	"github.com/734965549/aiops/internal/ai/scenario/rdsinst"
	"github.com/734965549/aiops/internal/ai/scenario/storage"
)

// TestMain 按生产装配（cmd/api/main.go）同源注册场景包——
// v2 场景选择/EvidencePlan 驱动采集编排（3.7b）依赖全局注册表，
// 测试行为必须与生产一致，否则场景机制在测试中空转。
func TestMain(m *testing.M) {
	engine.RegisterScenario(generic.New())
	engine.RegisterScenario(pglongtx.New())
	engine.RegisterScenario(hostsat.New())
	engine.RegisterScenario(rdsconn.New())
	engine.RegisterScenario(elb.New())
	engine.RegisterScenario(evs.New())
	engine.RegisterScenario(dms.New())
	engine.RegisterScenario(dcs.New())
	engine.RegisterScenario(rdsinst.New())
	engine.RegisterScenario(ecsproc.New())
	engine.RegisterScenario(obs.New())
	engine.RegisterScenario(network.New())
	engine.RegisterScenario(storage.New())
	engine.RegisterScenario(k8s.New())
	os.Exit(m.Run())
}
