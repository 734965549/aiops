package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// kubeexec_logpump.go 批次 11：流式输出泵——帧缓冲成行→双层脱敏→日志行落库。
//
// 语义钉扎：
//  1. k8s 帧是任意字节块非行——按换行聚合，超 4KB 强制切行（truncated 标记），
//     结束时 flush 残留；裸帧直写会行爆炸（单字节帧最坏情况）。
//  2. 脱敏与 agent 路径同构：step.OutputRedaction + spec.OutputRedaction 双层叠加。
//  3. lease_id/agent_id 恒空——adapter 路径无 lease 实体，如实空值而非伪造；
//     写入者身份由审计动作（kubeexec_dispatch/result）与步骤 vendor_execution 承载。

const stepLogLineMaxBytes = 4096

type stepLogPump struct {
	specs domain.CommandSpecRepository
	logs  domain.LogStreamRepository
	now   func() time.Time
	task  *domain.Task
	step  *domain.Step
	spec  *domain.CommandSpec

	buffers  map[string]*strings.Builder
	sequence map[string]int
}

// newStepLogPump 构造函数以依赖三件套为参（批次 12 泛化——原绑死 KubeExecWorker
// 但只用其中 specs/logs/now，dbexec worker 复用同一泵语义）。
func newStepLogPump(ctx context.Context, specs domain.CommandSpecRepository, logs domain.LogStreamRepository, now func() time.Time, task *domain.Task, step *domain.Step) *stepLogPump {
	pump := &stepLogPump{
		specs: specs, logs: logs, now: now, task: task, step: step,
		buffers: map[string]*strings.Builder{}, sequence: map[string]int{},
	}
	if spec, err := specs.GetByID(ctx, step.CommandSpecID); err == nil {
		pump.spec = spec
	}
	return pump
}

// handle 帧回调——按流缓冲切行，行就绪即落库。
func (p *stepLogPump) handle(stream string, data []byte) {
	stream = strings.ToLower(strings.TrimSpace(stream))
	if stream != "stdout" && stream != "stderr" {
		stream = "stdout"
	}
	buf, ok := p.buffers[stream]
	if !ok {
		buf = &strings.Builder{}
		p.buffers[stream] = buf
	}
	for len(data) > 0 {
		// 行长保护：缓冲+新数据超限即按上限截断成行。
		room := stepLogLineMaxBytes - buf.Len()
		if room <= 0 {
			p.emit(stream, buf, true)
			buf.Reset()
			room = stepLogLineMaxBytes
		}
		chunk := data
		if len(chunk) > room {
			chunk = data[:room]
		}
		if idx := indexByte(chunk, '\n'); idx >= 0 {
			buf.Write(chunk[:idx])
			p.emit(stream, buf, false)
			buf.Reset()
			data = data[idx+1:]
			continue
		}
		buf.Write(chunk)
		data = data[len(chunk):]
	}
}

// flush 执行结束时倒出各流残留缓冲。
func (p *stepLogPump) flush() {
	for stream, buf := range p.buffers {
		if buf.Len() > 0 {
			p.emit(stream, buf, false)
			buf.Reset()
		}
	}
}

// emit 单行落库：双层脱敏+行号递增+best-effort（写失败仅 warn，不阻断执行流）。
func (p *stepLogPump) emit(stream string, buf *strings.Builder, truncated bool) {
	content := buf.String()
	if content == "" && !truncated {
		return
	}
	content, redacted := RedactOutput(content, p.step.OutputRedaction)
	if p.spec != nil {
		if c2, r2 := RedactOutput(content, p.spec.OutputRedaction); r2 {
			content, redacted = c2, true
		}
	}
	p.sequence[stream]++
	ctx := context.Background()
	now := time.Now()
	if p.now != nil {
		now = p.now()
	}
	entry := &domain.LogStreamEntry{
		LogID: newLogID(), LeaseID: "", TaskID: p.task.ID,
		StepID: p.step.ID, AgentID: "", Stream: stream,
		Sequence: p.sequence[stream], Content: content, Truncated: truncated, Redacted: redacted,
		ObservedAt: now, CreatedAt: now, UpdatedAt: now,
	}
	if err := p.logs.Create(ctx, entry); err != nil {
		logger.From(ctx).Warn("step log write failed",
			logger.String("step_id", p.step.ID), logger.String("stream", stream), logger.Error(err))
	}
}

func indexByte(b []byte, c byte) int {
	for i := range b {
		if b[i] == c {
			return i
		}
	}
	return -1
}
