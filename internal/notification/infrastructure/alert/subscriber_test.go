package alert

import (
	"context"
	"errors"
	"testing"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	notifapp "github.com/734965549/aiops/internal/notification/application"
	"github.com/734965549/aiops/internal/notification/domain"
)

type fakeSender struct {
	cmds []notifapp.SendCommand
	err  error
}

func (f *fakeSender) Send(_ context.Context, cmd notifapp.SendCommand) (*domain.Message, error) {
	f.cmds = append(f.cmds, cmd)
	return &domain.Message{Status: domain.MessageStatusSuccess}, f.err
}

type fakeLookup struct {
	items []*domain.Message
	err   error
}

func (f *fakeLookup) List(_ context.Context, _ domain.MessageFilter) ([]*domain.Message, int64, error) {
	return f.items, int64(len(f.items)), f.err
}

func firingAlert(occurrence int) *alertdomain.Alert {
	return &alertdomain.Alert{
		ID: "al-1", Name: "CPU High", Severity: alertdomain.AlertSeverity("high"),
		Environment: "prod", ResourceName: "node-1", ApplicationName: "pay",
		OccurrenceCount: occurrence, Status: alertdomain.StatusNew,
	}
}

func TestFiringNotifiesOnFirstOccurrence(t *testing.T) {
	sender := &fakeSender{}
	sub := NewEventSubscriber(sender, &fakeLookup{}, "ch-1", "tpl-1")
	sub.OnAlertFiring(context.Background(), firingAlert(1))
	if len(sender.cmds) != 1 {
		t.Fatalf("expected 1 firing notification, got %d", len(sender.cmds))
	}
	cmd := sender.cmds[0]
	if cmd.SourceType != SourceTypeAlertFiring || cmd.SourceID != "al-1" {
		t.Fatalf("unexpected source: %s/%s", cmd.SourceType, cmd.SourceID)
	}
	if cmd.Vars["alert_name"] != "CPU High" || cmd.Vars["severity"] != "high" {
		t.Fatalf("template vars missing alert fields: %+v", cmd.Vars)
	}
}

func TestFiringSkipsRepeatAndReopen(t *testing.T) {
	sender := &fakeSender{}
	sub := NewEventSubscriber(sender, &fakeLookup{}, "ch-1", "")
	// 重复触发（count>=2）与恢复后重开（同样 count>=2）都不通知——
	// 噪音控制按告警合并摘要，告警记录即生命周期容器。
	sub.OnAlertFiring(context.Background(), firingAlert(2))
	sub.OnAlertFiring(context.Background(), firingAlert(5))
	if len(sender.cmds) != 0 {
		t.Fatalf("repeat occurrences must not notify, got %d", len(sender.cmds))
	}
}

func TestFiringSkipsWhenUnbound(t *testing.T) {
	sender := &fakeSender{}
	sub := NewEventSubscriber(sender, &fakeLookup{}, "", "")
	sub.OnAlertFiring(context.Background(), firingAlert(1))
	if len(sender.cmds) != 0 {
		t.Fatal("unbound subscriber must stay silent")
	}
}

func TestRecoveryNotifiesOncePerLifecycle(t *testing.T) {
	sender := &fakeSender{}
	lookup := &fakeLookup{}
	sub := NewEventSubscriber(sender, lookup, "ch-1", "")
	alert := firingAlert(1)

	sub.OnAlertRecovered(context.Background(), alert)
	if len(sender.cmds) != 1 {
		t.Fatalf("first recovery should notify, got %d", len(sender.cmds))
	}
	if sender.cmds[0].SourceType != SourceTypeAlertRecovered {
		t.Fatalf("unexpected source_type %s", sender.cmds[0].SourceType)
	}

	// flap 场景：同生命周期已有恢复通知记录则跳过。
	lookup.items = []*domain.Message{{SourceType: SourceTypeAlertRecovered, SourceID: "al-1"}}
	sub.OnAlertRecovered(context.Background(), alert)
	if len(sender.cmds) != 1 {
		t.Fatalf("flap re-recovery must be deduped, got %d", len(sender.cmds))
	}
}

func TestRecoveryDedupQueryFailureSkipsNotify(t *testing.T) {
	sender := &fakeSender{}
	// 去重查询失败 fail-closed：噪音控制优先于单条可达性。
	lookup := &fakeLookup{err: errors.New("db down")}
	sub := NewEventSubscriber(sender, lookup, "ch-1", "")
	sub.OnAlertRecovered(context.Background(), firingAlert(1))
	if len(sender.cmds) != 0 {
		t.Fatal("dedup query failure must skip notification (fail-closed)")
	}
}

func TestSendFailureDoesNotPanic(t *testing.T) {
	sender := &fakeSender{err: errors.New("channel unreachable")}
	sub := NewEventSubscriber(sender, &fakeLookup{}, "ch-1", "")
	// 发送失败只写日志——消息记录带 failed 终态，重试 worker 可接管。
	sub.OnAlertFiring(context.Background(), firingAlert(1))
}
