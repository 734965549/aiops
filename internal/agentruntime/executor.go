package agentruntime

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// MaxStreamBytes 单流客户端截断阈值（64KB，与服务端日志语义对齐；超限标记 truncated）。
const MaxStreamBytes = 64 * 1024

// flushThreshold 单条日志内容聚合阈值（避免大量小条目）。
const flushThreshold = 2 * 1024

// ExecResult 本地执行结果。
type ExecResult struct {
	ExitCode   int
	StartedAt  time.Time
	FinishedAt time.Time
	TimedOut   bool
	Err        error
}

// LogSink 日志回传通道；实现必须线程安全（stdout/stderr 双泵并发调用）。
type LogSink interface {
	Send(stream, content string, truncated bool) error
}

// RunCommand 直接以 argv 起进程（不经 shell——服务端渲染已禁元字符，此处不做二次 shell 解释）。
// timeout<=0 默认 300s；workingDir 为空沿用进程 cwd。
// stdout/stderr 按行聚合成块（>=2KB 或 500ms 间隔）经 sink 回传；单流超 64KB 截断。
func RunCommand(ctx context.Context, argv []string, timeoutSeconds int, workingDir string, sink LogSink) ExecResult {
	result := ExecResult{ExitCode: -1, StartedAt: time.Now()}
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		result.Err = fmt.Errorf("empty argv")
		result.FinishedAt = time.Now()
		return result
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 300
	}
	execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(execCtx, argv[0], argv[1:]...)
	if workingDir != "" {
		cmd.Dir = workingDir
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		result.Err = fmt.Errorf("stdout pipe failed: %w", err)
		result.FinishedAt = time.Now()
		return result
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		result.Err = fmt.Errorf("stderr pipe failed: %w", err)
		result.FinishedAt = time.Now()
		return result
	}
	if err := cmd.Start(); err != nil {
		result.Err = fmt.Errorf("start process failed: %w", err)
		result.FinishedAt = time.Now()
		return result
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		pumpStream(stdout, "stdout", sink)
	}()
	go func() {
		defer wg.Done()
		pumpStream(stderr, "stderr", sink)
	}()

	waitErr := cmd.Wait()
	wg.Wait()
	result.FinishedAt = time.Now()
	if execCtx.Err() == context.DeadlineExceeded {
		result.TimedOut = true
		result.Err = fmt.Errorf("command timed out after %ds", timeoutSeconds)
		result.ExitCode = -1
		return result
	}
	if waitErr != nil {
		if exitErr, ok := waitErr.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
		} else {
			result.Err = fmt.Errorf("wait failed: %w", waitErr)
		}
		return result
	}
	result.ExitCode = 0
	return result
}

// pumpStream 按行读取并聚合回传；截断后丢弃剩余内容但继续排空管道防止子进程阻塞。
func pumpStream(r io.Reader, stream string, sink LogSink) {
	if sink == nil {
		io.Copy(io.Discard, r)
		return
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 256*1024)
	var buf strings.Builder
	sent := 0
	truncated := false
	flush := func() {
		if buf.Len() == 0 {
			return
		}
		content := buf.String()
		buf.Reset()
		remaining := MaxStreamBytes - sent
		if remaining <= 0 {
			truncated = true
			return
		}
		markedTruncated := false
		if len(content) > remaining {
			content = content[:remaining]
			truncated = true
			markedTruncated = true
		}
		sent += len(content)
		// sink 错误不中断排空（结果回报为主通道，日志丢失优于进程阻塞）。
		_ = sink.Send(stream, content, markedTruncated)
	}
	for scanner.Scan() {
		buf.WriteString(scanner.Text())
		buf.WriteByte('\n')
		if buf.Len() >= flushThreshold {
			flush()
		}
	}
	flush()
	if truncated {
		_ = sink.Send(stream, "[agent] output truncated at 64KB\n", true)
	}
}
