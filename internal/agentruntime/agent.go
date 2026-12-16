package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Config 代理运行配置。
type Config struct {
	ServerURL         string
	AgentID           string
	MediumID          string
	RegisterToken     string
	TokenFile         string
	Version           string
	Capabilities      []string
	HeartbeatInterval time.Duration
	LeaseInterval     time.Duration
	DryRun            bool
	AllowedWorkDirs   []string
}

func (c Config) withDefaults() Config {
	if c.HeartbeatInterval <= 0 {
		c.HeartbeatInterval = 15 * time.Second
	}
	if c.LeaseInterval <= 0 {
		c.LeaseInterval = 5 * time.Second
	}
	if c.Version == "" {
		c.Version = "0.1.0"
	}
	return c
}

// tokenState token 文件持久化内容（0600；明文 token 仅存在于文件与内存）。
type tokenState struct {
	AgentID    string `json:"agent_id"`
	MediumID   string `json:"medium_id"`
	AgentToken string `json:"agent_token"`
}

// Agent 独立执行代理：register/复用 token → heartbeat 循环 → lease 轮询 → 本地执行 → 回传。
// 崩溃恢复语义（经确认登记）：进程重启不恢复执行中命令，租约过期由服务端 worker 回收重派，
// 命令可能被重复执行；token 失效（401）时 v1 不自动重注册，需人工删除 token 文件重新注册。
type Agent struct {
	cfg    Config
	client *Client
	logger *log.Logger
	mu     sync.Mutex
	busy   bool
}

func NewAgent(cfg Config, logger *log.Logger) *Agent {
	if logger == nil {
		logger = log.New(os.Stdout, "[agent] ", log.LstdFlags)
	}
	cfg = cfg.withDefaults()
	return &Agent{
		cfg:    cfg,
		client: NewClient(cfg.ServerURL, cfg.AgentID, cfg.MediumID, cfg.Version),
		logger: logger,
	}
}

// Run 主循环；ctx 取消后优雅退出（执行中的命令随 ctx 取消被 kill）。
func (a *Agent) Run(ctx context.Context) error {
	if err := a.ensureRegistered(ctx); err != nil {
		return err
	}
	a.logger.Printf("registered as %s on medium %s (dry_run=%v)", a.client.AgentID, a.client.MediumID, a.cfg.DryRun)
	if err := a.sendHeartbeat(ctx); err != nil {
		a.logger.Printf("initial heartbeat failed: %v", err)
	}

	heartbeatCtx, stopHeartbeat := context.WithCancel(ctx)
	defer stopHeartbeat()
	go a.heartbeatLoop(heartbeatCtx)

	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		leased, err := a.client.Lease(ctx)
		if err != nil {
			if isAuthError(err) {
				return fmt.Errorf("agent token rejected; delete token file %q and re-register: %w", a.cfg.TokenFile, err)
			}
			a.logger.Printf("lease failed: %v", err)
			if !sleepOrDone(ctx, a.cfg.LeaseInterval) {
				return nil
			}
			continue
		}
		if leased.TaskID == "" || leased.Command == nil {
			if !sleepOrDone(ctx, a.cfg.LeaseInterval) {
				return nil
			}
			continue
		}
		a.executeLease(ctx, leased)
	}
}

func (a *Agent) ensureRegistered(ctx context.Context) error {
	if state, err := loadTokenFile(a.cfg.TokenFile); err == nil && state.AgentToken != "" {
		a.client.AgentID = state.AgentID
		a.client.MediumID = state.MediumID
		a.client.SetAgentToken(state.AgentToken)
		return nil
	}
	if strings.TrimSpace(a.cfg.MediumID) == "" {
		return errors.New("--medium-id is required for first registration")
	}
	if strings.TrimSpace(a.cfg.RegisterToken) == "" {
		return errors.New("register token required (--register-token or AIOPS_AGENT_REGISTER_TOKEN)")
	}
	result, err := a.client.Register(ctx, a.cfg.RegisterToken, a.cfg.Capabilities)
	if err != nil {
		return fmt.Errorf("register failed: %w", err)
	}
	a.client.AgentID = result.AgentID
	a.client.MediumID = result.MediumID
	a.client.SetAgentToken(result.AgentToken)
	state := tokenState{AgentID: result.AgentID, MediumID: result.MediumID, AgentToken: result.AgentToken}
	if err := saveTokenFile(a.cfg.TokenFile, state); err != nil {
		return fmt.Errorf("persist token file failed: %w", err)
	}
	return nil
}

func loadTokenFile(path string) (*tokenState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var state tokenState
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, err
	}
	return &state, nil
}

func saveTokenFile(path string, state tokenState) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil && filepath.Dir(path) != "." {
		return err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	// 0600：token 等同凭据，仅属主可读写（Windows 上权限语义弱化，部署目标为 Linux）。
	// 原子写：同目录临时文件+rename——崩溃不会产生截断的 token 文件
	// （轮换投递依赖文件完整性，截断即锁定需人工重注册）。
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".agent-token-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

func (a *Agent) sendHeartbeat(ctx context.Context) error {
	a.mu.Lock()
	running, free := 0, 1
	if a.busy {
		running, free = 1, 0
	}
	a.mu.Unlock()
	resp, err := a.client.Heartbeat(ctx, running, free)
	if err != nil {
		return err
	}
	if resp != nil && resp.RotatedToken != "" {
		a.applyRotatedToken(resp)
	}
	return nil
}

func (a *Agent) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(a.cfg.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := a.sendHeartbeat(ctx); err != nil {
				a.logger.Printf("heartbeat failed: %v", err)
			}
		}
	}
}

// applyRotatedToken 批次 10：拾取服务端下发的轮换 token。
// 顺序语义：先持久化再切换内存——崩溃则内存回退旧 token（宽限内仍可用，
// 服务端节流窗口后重投递）；反之若先切换内存后持久化失败，重启即锁定。
// 日志只记录轮换事实与到期时间，token 明文永不入日志。
func (a *Agent) applyRotatedToken(resp *HeartbeatResponse) {
	state := tokenState{AgentID: a.client.AgentID, MediumID: a.client.MediumID, AgentToken: resp.RotatedToken}
	if err := saveTokenFile(a.cfg.TokenFile, state); err != nil {
		a.logger.Printf("token rotation persist failed (will retry on server re-delivery): %v", err)
		return
	}
	a.client.SetAgentToken(resp.RotatedToken)
	a.logger.Printf("agent token rotated; expires_at=%d", resp.TokenExpiresAt)
}

// executeLease 同步执行单个租约并回传；单槽语义（busy 期间 free_slots=0）。
func (a *Agent) executeLease(ctx context.Context, leased *LeaseResult) {
	a.mu.Lock()
	a.busy = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.busy = false
		a.mu.Unlock()
	}()

	a.logger.Printf("leased task %s step %s: argv=%v timeout=%ds",
		leased.TaskID, leased.StepID, leased.Command.Argv, leased.Command.TimeoutSeconds)

	workDir, dirErr := a.resolveWorkDir(leased.Command.WorkingDir)
	if dirErr != nil {
		a.report(ctx, leased, "failed", -1, dirErr.Error(), time.Now(), time.Now())
		return
	}

	// 批次 J3：执行期后台续租（契约 §7.2）。确定性租约丢失即取消在途命令——
	// 步骤可能已重派他 agent，继续执行只会扩大崩溃恢复语义外的重复执行窗口。
	execCtx, execCancel := context.WithCancel(ctx)
	defer execCancel()
	stopRenew := make(chan struct{})
	var leaseLost atomic.Bool
	go a.leaseRenewLoop(execCtx, leased, execCancel, &leaseLost, stopRenew)
	defer close(stopRenew)

	var result ExecResult
	if a.cfg.DryRun {
		result = ExecResult{ExitCode: 0, StartedAt: time.Now()}
		time.Sleep(200 * time.Millisecond)
		result.FinishedAt = time.Now()
		_ = a.sendLog(ctx, leased, "stdout", 1, "[dry-run] command not executed: "+strings.Join(leased.Command.Argv, " ")+"\n", false)
	} else {
		seq := map[string]int{"stdout": 0, "stderr": 0}
		var seqMu sync.Mutex
		sink := sinkFunc(func(stream, content string, truncated bool) error {
			seqMu.Lock()
			seq[stream]++
			n := seq[stream]
			seqMu.Unlock()
			return a.client.AppendLog(execCtx, leased.TaskID, leased.LeaseID, leased.StepID, stream, n, content, truncated)
		})
		result = RunCommand(execCtx, leased.Command.Argv, leased.Command.TimeoutSeconds, workDir, sink)
	}

	status := "success"
	summary := fmt.Sprintf("exit code %d", result.ExitCode)
	switch {
	case leaseLost.Load():
		// 租约丢失被 kill：如实上报 failed；服务端大概率按租约失效拒绝，best-effort。
		status = "failed"
		summary = "lease lost during execution; command killed"
	case result.TimedOut:
		status = "failed"
		summary = result.Err.Error()
	case result.Err != nil && result.ExitCode == -1:
		status = "failed"
		summary = result.Err.Error()
	case result.ExitCode != 0:
		// 非零退出码仍上报 factual status=success，由服务端按 allowed_exit_codes 判定（契约 §7.4）。
		summary = fmt.Sprintf("exit code %d", result.ExitCode)
	}
	a.report(ctx, leased, status, result.ExitCode, summary, result.StartedAt, result.FinishedAt)
}

// renewInterval 续租节奏：min(lease_ttl/2, 30s)、下限 1s；ttl<=0（旧服务端缺字段）回退 60s。
func renewInterval(leaseTTLSeconds int) time.Duration {
	if leaseTTLSeconds <= 0 {
		return 60 * time.Second
	}
	interval := time.Duration(leaseTTLSeconds/2) * time.Second
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	if interval < time.Second {
		interval = time.Second
	}
	return interval
}

// leaseRenewLoop 执行期续租循环：节奏 min(lease_ttl/2, 30s)，旧服务端缺字段回退 60s。
// 瞬时失败（网络/5xx）不 kill、下一 tick 重试；确定性租约丢失 cancel 执行 ctx。
func (a *Agent) leaseRenewLoop(execCtx context.Context, leased *LeaseResult, execCancel context.CancelFunc, leaseLost *atomic.Bool, stop <-chan struct{}) {
	interval := renewInterval(leased.LeaseTTLSeconds)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-execCtx.Done():
			return
		case <-ticker.C:
		}
		renewCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_, err := a.client.RenewLease(renewCtx, leased.TaskID, leased.LeaseID, leased.StepID)
		cancel()
		if err == nil {
			continue
		}
		if IsLeaseLostError(err) {
			a.logger.Printf("lease %s lost during execution of task %s; killing command", leased.LeaseID, leased.TaskID)
			leaseLost.Store(true)
			execCancel()
			return
		}
		a.logger.Printf("lease renew transient failure for task %s: %v", leased.TaskID, err)
	}
}

func (a *Agent) report(ctx context.Context, leased *LeaseResult, status string, exitCode int, summary string, startedAt, finishedAt time.Time) {
	// report 用独立超时，不受命令执行 ctx 取消影响（命令被 kill 后仍需回报结果）。
	reportCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.client.ReportResult(reportCtx, leased.TaskID, leased.LeaseID, leased.StepID, status, exitCode, summary, startedAt, finishedAt); err != nil {
		a.logger.Printf("report result failed for task %s: %v", leased.TaskID, err)
		return
	}
	a.logger.Printf("reported task %s: report_status=%s exit_code=%d (server judges step outcome by allowed_exit_codes)", leased.TaskID, status, exitCode)
}

func (a *Agent) sendLog(ctx context.Context, leased *LeaseResult, stream string, seq int, content string, truncated bool) error {
	return a.client.AppendLog(ctx, leased.TaskID, leased.LeaseID, leased.StepID, stream, seq, content, truncated)
}

// resolveWorkDir 工作目录白名单：lease 未指定 → 进程 cwd（空串表示）；
// 指定时必须命中 --allowed-workdirs 其一，否则显式失败（防止服务端模板被篡改后任意目录执行）。
func (a *Agent) resolveWorkDir(workingDir string) (string, error) {
	workingDir = strings.TrimSpace(workingDir)
	if workingDir == "" {
		return "", nil
	}
	for _, allowed := range a.cfg.AllowedWorkDirs {
		if strings.TrimSpace(allowed) == workingDir {
			return workingDir, nil
		}
	}
	return "", fmt.Errorf("working_dir %q not in agent allowed-workdirs whitelist", workingDir)
}

func isAuthError(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status == 401 || apiErr.Code == "UNAUTHENTICATED" || apiErr.Code == "UNAUTHORIZED"
	}
	return false
}

func sleepOrDone(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type sinkFunc func(stream, content string, truncated bool) error

func (f sinkFunc) Send(stream, content string, truncated bool) error {
	return f(stream, content, truncated)
}
