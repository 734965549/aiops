package main

import (
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	aiasset "github.com/734965549/aiops/internal/ai/infrastructure/asset"
	aiobs "github.com/734965549/aiops/internal/ai/infrastructure/observability"
	"github.com/734965549/aiops/internal/ai/infrastructure/postgresdirect"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/734965549/aiops/internal/asset/infrastructure/dbprobe"
	assetpg "github.com/734965549/aiops/internal/asset/infrastructure/persistence"
	assethttp "github.com/734965549/aiops/internal/asset/interfaces/http"
	"github.com/734965549/aiops/internal/bootstrap"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obspg "github.com/734965549/aiops/internal/observability/infrastructure/persistence"
)

// wire_postgres_direct.go 装配数据库只读直连（证据完备性 P2-2，design §6.4/§11）。
// 三层各自独立fail-closed：
//   - 凭据登记（asset）：管理 API 始终装配（登记行为本身无害，采集由功能开关控制）；
//   - 采集链（ai evidence_collect worker）：仅 ai.postgres_direct_enabled=true 时注入；
//   - 诊断回流（chat/analyze）：同一开关——未启用时覆盖度如实 optional_missing。

// dbDirectVaultCipher 把 Integration CredentialVault 适配为 asset 的 DBDirectSecretCipher；
// 口令材料键固定 "password"（与 aiasset.DBDirectCredentialResolver 的读取键一致）。
type dbDirectVaultCipher struct {
	vault integdomain.CredentialVault
}

func (c *dbDirectVaultCipher) Encrypt(plaintext string) ([]byte, error) {
	ciphertext, _, err := c.vault.Encrypt(integdomain.CredentialMaterial{"password": plaintext})
	return ciphertext, err
}

func (c *dbDirectVaultCipher) Decrypt(ciphertext []byte) (string, error) {
	material, err := c.vault.Decrypt(ciphertext)
	if err != nil {
		return "", err
	}
	return material["password"], nil
}

func wirePostgresDirect(
	app *bootstrap.App,
	vault integdomain.CredentialVault,
	obsEvidenceRepo *obspg.EvidenceRepository,
	obsEvidenceDetailSvc *obsapp.EvidenceDetailService,
	evidenceCollectSvc *aiapp.EvidenceCollectService,
	aiChatSvc *aiapp.ChatService,
	analyzeSvc *aiapp.AnalyzeService,
	assetHandler *assethttp.Handler,
) {
	// 凭据登记（asset 上下文）：管理面始终装配。
	directRepo := assetpg.NewDBDirectCredentialRepository(app.DB)
	directSvc := assetapp.NewDBDirectCredentialService(directRepo, &dbDirectVaultCipher{vault: vault}, nil)
	directSvc.SetProber(dbprobe.NewProber())
	assetHandler.SetDBDirectCredentialService(directSvc)

	if !app.Cfg.AI.PostgresDirectEnabled {
		return
	}

	// 采集链：凭据解析器（asset 仓储 + Vault 解密）与模板采集器。
	resolver := aiasset.NewDBDirectCredentialResolver(directRepo, vault)
	templates := postgresdirect.NewPortAdapter(postgresdirect.NewCollector())
	directCollectSvc := aiapp.NewPostgresDirectCollectService(
		resolver, templates, time.Duration(app.Cfg.AI.PostgresDirectMinInterval())*time.Second,
	)
	evidenceCollectSvc.SetPostgresDirectCollector(directCollectSvc)

	// 诊断回流：按实例坐标读最新直连证据（账号级数据范围校验在 loader 内）。
	loader := aiobs.NewPostgresDirectEvidenceLoader(obsEvidenceRepo, obsEvidenceDetailSvc, resolver)
	aiChatSvc.SetPostgresDirectEvidenceLoader(loader)
	analyzeSvc.SetPostgresDirectEvidenceLoader(loader)
}
