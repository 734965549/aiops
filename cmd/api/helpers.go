package main

import (
	"fmt"
	"os"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	auditapp "github.com/734965549/aiops/internal/audit/application"
	notifapp "github.com/734965549/aiops/internal/notification/application"
	notifaudit "github.com/734965549/aiops/internal/notification/infrastructure/audit"
	notifpersistence "github.com/734965549/aiops/internal/notification/infrastructure/persistence"
	notifhttp "github.com/734965549/aiops/internal/notification/interfaces/http"
	"gorm.io/gorm"
	"github.com/734965549/aiops/pkg/config"
)

func alertSyncInstanceID() string {
	host, _ := os.Hostname()
	return fmt.Sprintf("api:%s:%d", strings.TrimSpace(host), os.Getpid())
}

func providerSeeds(providers []config.AIProviderConfig) []aiapp.ProviderSeed {
	seeds := make([]aiapp.ProviderSeed, 0, len(providers))
	for _, p := range providers {
		seeds = append(seeds, aiapp.ProviderSeed{
			ID:          p.ID,
			Name:        p.Name,
			Type:        p.Type,
			BaseURL:     p.BaseURL,
			Model:       p.Model,
			APIKey:      p.APIKey,
			TimeoutMS:   p.TimeoutMS,
			Headers:     p.Headers,
			Enabled:     p.Enabled,
			Description: p.Description,
		})
	}
	return seeds
}
// assembleNotification 装配 Notification 上下文（批次 3.5）。
func assembleNotification(db *gorm.DB, auditSvc *auditapp.OperationAuditService) *notifhttp.Handler {
	return notifhttp.NewHandler(notifapp.NewService(
		notifpersistence.NewChannelRepository(db),
		notifpersistence.NewTemplateRepository(db),
		notifpersistence.NewMessageRepository(db),
		notifapp.NewSenderRegistry(nil),
		notifaudit.NewRecorder(auditSvc),
	))
}
