package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// fixtureAlertReader 按样例告警夹具实现 application.AlertReader。
type fixtureAlertReader struct {
	alert application.AlertContext
}

func (f fixtureAlertReader) GetForAnalysis(_ context.Context, _ string, alertID string) (*application.AlertContext, error) {
	if strings.TrimSpace(alertID) != f.alert.ID {
		return nil, fmt.Errorf("replay fixture: unknown alert %q", alertID)
	}
	out := f.alert
	return &out, nil
}

// fixtureMetricEvidence 实现 application.MetricEvidencePort：按键查表返回夹具摘要，
// 键为 "namespace/metric"，缺省 "*" 兜底；未命中时返回 error 状态而非异常，
// 与真实端口的业务降级语义一致。
type fixtureMetricEvidence struct {
	fixtures map[string]MetricFixture
	now      int64
}

func (f fixtureMetricEvidence) Collect(_ context.Context, _ string, q application.MetricEvidenceQuery) (*application.MetricEvidenceResult, error) {
	key := q.Namespace + "/" + q.Metric
	fx, ok := f.fixtures[key]
	if !ok {
		fx, ok = f.fixtures["*"]
	}
	if !ok {
		return &application.MetricEvidenceResult{Status: application.EvidenceStatusError, Reason: "replay fixture: no fixture for " + key}, nil
	}
	return &application.MetricEvidenceResult{
		Status:   application.EvidenceStatusOK,
		Provider: "replay",
		WindowStart: q.From, WindowEnd: q.To, CollectedAt: f.now,
		ResourceID: q.ResourceID, CloudResourceID: q.CloudResourceID,
		Metrics: []application.MetricEvidence{{
			Namespace: q.Namespace, Metric: q.Metric, Unit: fx.Unit,
			First: fx.First, Peak: fx.Peak, PeakAtLocal: fx.PeakAtLocal, Last: fx.Last,
			BreachPoints: fx.BreachPoints, BreachDurationSeconds: fx.BreachDurationSeconds,
			LongestBreachSeconds: fx.LongestBreachSeconds, BreachEpisodes: fx.BreachEpisodes,
		}},
	}, nil
}

// fixtureToolGateway 实现 application.ChatToolGateway：循环内全部工具调用
// 按 tool_code 返回夹具数据，不访问云 API；未知工具按业务拒绝表达。
type fixtureToolGateway struct {
	c *Case
}

func (g fixtureToolGateway) Validate(_ context.Context, req toolgateway.ToolRequest) (*toolgateway.ToolResponse, error) {
	// 回放代表拥有只读诊断权限的用户：证据采集链的权限校验经此网关，
	// 拒绝会导致采集短路、诊断链断裂（回放真实性缺陷修正）。
	// 执行类工具不在其列——replay 不演练写路径。
	switch req.ToolCode {
	case "alarm.analyze", "metrics.query", "accounts.list", "resource.analyze",
		"resources.list", "alert.rules.list", "alert.rules.health":
		return &toolgateway.ToolResponse{Allowed: true, Mode: "replay", Data: map[string]any{
			"fixture": true, "tool": req.ToolCode,
		}}, nil
	case "postgres.activity.query":
		if g.c != nil && g.c.Evidence.PostgresActivity != nil {
			return &toolgateway.ToolResponse{Allowed: true, Mode: "replay", Data: map[string]any{
				"fixture": true, "tool": req.ToolCode,
			}}, nil
		}
		return &toolgateway.ToolResponse{Allowed: false, Reason: "replay fixture: no postgres fixture"}, nil
	default:
		return &toolgateway.ToolResponse{Allowed: false, Reason: "replay fixture: unsupported tool " + req.ToolCode}, nil
	}
}

// memorySessionRepo 是 domain.SessionRepository 的内存实现，仅供回放使用。
type memorySessionRepo struct {
	sessions map[string]*domain.Session
	messages map[string][]domain.Message
}

func newMemorySessionRepo() *memorySessionRepo {
	return &memorySessionRepo{sessions: map[string]*domain.Session{}, messages: map[string][]domain.Message{}}
}

func (r *memorySessionRepo) Create(_ context.Context, session domain.Session) error {
	cp := session
	r.sessions[session.SessionID] = &cp
	return nil
}

func (r *memorySessionRepo) Get(_ context.Context, sessionID string) (*domain.Session, error) {
	s, ok := r.sessions[sessionID]
	if !ok {
		return nil, domain.ErrSessionNotFound
	}
	cp := *s
	return &cp, nil
}

func (r *memorySessionRepo) ListByUser(_ context.Context, userID string, limit int) ([]domain.Session, error) {
	out := []domain.Session{}
	for _, s := range r.sessions {
		if s.UserID == userID {
			out = append(out, *s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r *memorySessionRepo) AppendMessage(_ context.Context, message domain.Message, touch domain.SessionTouch) error {
	s, ok := r.sessions[message.SessionID]
	if !ok {
		return domain.ErrSessionNotFound
	}
	r.messages[message.SessionID] = append(r.messages[message.SessionID], message)
	s.UpdatedAt = touch.UpdatedAt
	if touch.Title != "" {
		s.Title = touch.Title
	}
	if touch.Context != nil {
		s.Context = *touch.Context
	}
	return nil
}

func (r *memorySessionRepo) ListMessages(_ context.Context, sessionID string, limit int) ([]domain.Message, error) {
	msgs := append([]domain.Message(nil), r.messages[sessionID]...)
	if limit > 0 && len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	return msgs, nil
}

func (r *memorySessionRepo) ListRecentMessages(ctx context.Context, sessionID string, limit int) ([]domain.Message, error) {
	return r.ListMessages(ctx, sessionID, limit)
}

func (r *memorySessionRepo) GetMessage(_ context.Context, sessionID, messageID string) (*domain.Message, error) {
	for _, m := range r.messages[sessionID] {
		if m.MessageID == messageID {
			cp := m
			return &cp, nil
		}
	}
	return nil, domain.ErrMessageNotFound
}

func (r *memorySessionRepo) SetFeedback(_ context.Context, sessionID, messageID string, feedback domain.Feedback, updatedAt time.Time) error {
	msgs := r.messages[sessionID]
	for i := range msgs {
		if msgs[i].MessageID == messageID {
			msgs[i].Feedback = feedback
			_ = updatedAt
			return nil
		}
	}
	return domain.ErrMessageNotFound
}

func (r *memorySessionRepo) SetStatus(_ context.Context, sessionID string, status domain.SessionStatus, updatedAt time.Time) error {
	s, ok := r.sessions[sessionID]
	if !ok {
		return domain.ErrSessionNotFound
	}
	s.Status = status
	s.UpdatedAt = updatedAt
	return nil
}

func (r *memorySessionRepo) Delete(_ context.Context, sessionID string) error {
	if _, ok := r.sessions[sessionID]; !ok {
		return domain.ErrSessionNotFound
	}
	delete(r.sessions, sessionID)
	delete(r.messages, sessionID)
	return nil
}

func (r *memorySessionRepo) FindUserMessageByClientID(_ context.Context, sessionID, clientMessageID string) (*domain.Message, error) {
	for _, m := range r.messages[sessionID] {
		if m.ClientMessageID == clientMessageID && m.Role == domain.RoleUser {
			cp := m
			return &cp, nil
		}
	}
	return nil, nil
}

func (r *memorySessionRepo) FindAssistantAnswer(_ context.Context, sessionID, userMessageID string) (*domain.Message, error) {
	seen := false
	for _, m := range r.messages[sessionID] {
		if seen && m.Role == domain.RoleAssistant {
			cp := m
			return &cp, nil
		}
		if m.MessageID == userMessageID {
			seen = true
		}
	}
	return nil, nil
}

// fixturePostgresEvidence 实现 application.PostgresEvidencePort：
// 返回样例中的会话/等待事件/TopSQL 夹具，不访问 RDS/DAS。
type fixturePostgresEvidence struct {
	fx *PostgresFixture
}

func (f fixturePostgresEvidence) Collect(_ context.Context, _ string, q application.PostgresEvidenceQuery) (*application.PostgresEvidenceResult, error) {
	if f.fx == nil {
		return &application.PostgresEvidenceResult{Status: application.EvidenceStatusError, Reason: "replay fixture: no postgres fixture"}, nil
	}
	sessions, err := decodePostgresSessions(f.fx.Sessions)
	if err != nil {
		return nil, err
	}
	result := &application.PostgresEvidenceResult{
		Status: application.EvidenceStatusOK, Provider: "replay",
		InstanceID: q.InstanceID, WindowStart: q.From, WindowEnd: q.To,
		Sessions: sessions, SessionTotalCount: int32(len(sessions)),
	}
	return result, nil
}

// decodePostgresSessions 把 YAML 友好的 map 结构转成强类型会话记录。
func decodePostgresSessions(raw []map[string]any) ([]application.PostgresSession, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("encode postgres fixture sessions: %w", err)
	}
	out := []application.PostgresSession{}
	if err := json.Unmarshal(buf, &out); err != nil {
		return nil, fmt.Errorf("decode postgres fixture sessions: %w", err)
	}
	return out, nil
}

// fixturePostgresStore 实现 application.PostgresEvidenceStore：
// 内存记账，验证引擎确实持久化了快照；不落地任何敏感内容。
type fixturePostgresStore struct {
	savedPostgres int
	savedLock     int
	savedDBLog    int
	savedAppLog   int
}

func (s *fixturePostgresStore) SavePostgres(_ context.Context, _ application.PostgresEvidenceQuery, evidence *application.PostgresEvidenceResult) error {
	if evidence != nil && evidence.Status == application.EvidenceStatusOK {
		s.savedPostgres++
	}
	return nil
}

func (s *fixturePostgresStore) SavePostgresLock(_ context.Context, _ application.PostgresEvidenceQuery, evidence *application.PostgresLockEvidenceResult) error {
	if evidence != nil {
		s.savedLock++
	}
	return nil
}

func (s *fixturePostgresStore) SavePostgresDBLog(_ context.Context, _ application.PostgresEvidenceQuery, evidence *application.PostgresDBLogEvidenceResult) error {
	if evidence != nil {
		s.savedDBLog++
	}
	return nil
}

func (s *fixturePostgresStore) SaveApplicationLog(_ context.Context, _ application.PostgresEvidenceQuery, evidence *application.ApplicationLogEvidenceResult) error {
	if evidence != nil {
		s.savedAppLog++
	}
	return nil
}
