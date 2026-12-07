package application

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/audit/domain"
)

// 审计归档导出（批次 W1c）：保留清理删除已链化行前，先把行导出为 JSONL
// 归档文件——链证据出库保存，合规部署不再被迫在 retention_days=0 与
// 断链之间二选一（ops/audit-contract.md §8.3）。
//
// 语义要点：
//   - 每行一个 JSON 对象，字段固定；created_at 为 UTC RFC3339Nano，
//     与 entry_hash 输入精度一致，归档校验可原样重算。
//   - 写入先落 <name>.tmp 再 rename——崩溃不留半个"正式"文件；
//     .tmp 残留视为垃圾，扫描端只认 .jsonl。
//   - 导出失败时保留 worker fail-closed 放弃本轮删除：证据优先于清理进度。
//   - 归档文件内容仅含审计行本身，不含密钥/Token（审计 payload 契约本已禁止明文敏感值）。

// archiveRecord 归档行格式（key 序固定仅为可读性，校验端按 key 名解析）。
type archiveRecord struct {
	AuditID      string         `json:"audit_id"`
	UserID       string         `json:"user_id"`
	ResourceType string         `json:"resource_type"`
	ResourceID   string         `json:"resource_id"`
	Action       string         `json:"action"`
	Payload      map[string]any `json:"payload"`
	IP           string         `json:"ip"`
	UserAgent    string         `json:"user_agent"`
	CreatedAt    string         `json:"created_at"`
	ChainSeq     int64          `json:"chain_seq"`
	PrevHash     string         `json:"prev_hash"`
	EntryHash    string         `json:"entry_hash"`
}

func toArchiveRecord(a domain.OperationAudit) archiveRecord {
	payload := a.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	return archiveRecord{
		AuditID: a.ID, UserID: a.UserID, ResourceType: a.ResourceType, ResourceID: a.ResourceID,
		Action: a.Action, Payload: payload, IP: a.IP, UserAgent: a.UserAgent,
		CreatedAt: a.CreatedAt.UTC().Format(time.RFC3339Nano),
		ChainSeq:  a.ChainSeq, PrevHash: a.PrevHash, EntryHash: a.EntryHash,
	}
}

// Archiver 归档导出器：把一批审计行写成一个 JSONL 文件（原子 rename）。
type Archiver struct {
	dir string
}

func NewArchiver(dir string) *Archiver {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	return &Archiver{dir: dir}
}

// Dir 返回归档目录（见证审计 payload 用）。
func (a *Archiver) Dir() string {
	if a == nil {
		return ""
	}
	return a.dir
}

// Export 把 rows 写入归档目录，返回最终文件路径。
// rows 顺序原样落盘（调用方按 id 升序供给，链段在文件内保持 chain_seq 有序）。
func (a *Archiver) Export(rows []domain.OperationAudit, now time.Time) (string, error) {
	if a == nil {
		return "", errors.New("archiver is not configured")
	}
	if len(rows) == 0 {
		return "", errors.New("nothing to export")
	}
	if err := os.MkdirAll(a.dir, 0o750); err != nil {
		return "", fmt.Errorf("create archive dir: %w", err)
	}
	name := fmt.Sprintf("audit-archive-%s-%d.jsonl", now.UTC().Format("20060102T150405Z"), now.UnixNano())
	finalPath := filepath.Join(a.dir, name)
	tmpPath := finalPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return "", fmt.Errorf("create archive file: %w", err)
	}
	w := bufio.NewWriter(f)
	writeErr := func() error {
		for i := range rows {
			line, err := json.Marshal(toArchiveRecord(rows[i]))
			if err != nil {
				return fmt.Errorf("marshal row %s: %w", rows[i].ID, err)
			}
			if _, err := w.Write(line); err != nil {
				return err
			}
			if err := w.WriteByte('\n'); err != nil {
				return err
			}
		}
		if err := w.Flush(); err != nil {
			return err
		}
		return f.Sync()
	}()
	if writeErr != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", writeErr
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("rename archive file: %w", err)
	}
	return finalPath, nil
}

// ArchiveScanner 归档文件链校验扫描器：实现 ChainScanner，
// 使 VerifyChain 不做任何特判即可校验出库证据。
//
// 排序与去重语义：
//   - 仅 chain_seq>0 的行参与链校验（未链化存量行归档留档但不入链，与库内口径一致）。
//   - 同一 (chain_seq, entry_hash) 重复行去重——保留 worker 删除失败重试会跨文件
//     产生重复段，重复本身不是篡改证据。
//   - 同一 chain_seq 不同 entry_hash 的行全部保留——链分叉证据，交给 VerifyChain 报断点。
type ArchiveScanner struct {
	rows []domain.OperationAudit
}

// LoadArchiveScanner 读取归档路径（单个 .jsonl 文件或目录）并构建扫描器。
// 目录模式扫描全部 audit-archive-*.jsonl；行在内存按 chain_seq 排序——
// 诚实边界：超大规模归档需分段验证（目录可分子集），见契约 §8.3。
func LoadArchiveScanner(path string) (*ArchiveScanner, error) {
	files, err := archiveFiles(path)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no archive files found at %s", path)
	}
	var all []domain.OperationAudit
	for _, f := range files {
		rows, err := parseArchiveFile(f)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
	}
	chained := make([]domain.OperationAudit, 0, len(all))
	for _, r := range all {
		if r.ChainSeq > 0 {
			chained = append(chained, r)
		}
	}
	sort.SliceStable(chained, func(i, j int) bool {
		if chained[i].ChainSeq != chained[j].ChainSeq {
			return chained[i].ChainSeq < chained[j].ChainSeq
		}
		return chained[i].EntryHash < chained[j].EntryHash
	})
	// 去重 identical (chain_seq, entry_hash)：删除失败重试产生的跨文件重复段。
	deduped := chained[:0]
	for i, r := range chained {
		if i > 0 && r.ChainSeq == chained[i-1].ChainSeq && r.EntryHash == chained[i-1].EntryHash {
			continue
		}
		deduped = append(deduped, r)
	}
	return &ArchiveScanner{rows: deduped}, nil
}

func archiveFiles(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{path}, nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		files = append(files, filepath.Join(path, e.Name()))
	}
	sort.Strings(files)
	return files, nil
}

func parseArchiveFile(path string) ([]domain.OperationAudit, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []domain.OperationAudit
	reader := bufio.NewReader(f)
	lineNo := 0
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			lineNo++
			var rec archiveRecord
			if uerr := json.Unmarshal(line, &rec); uerr != nil {
				return nil, fmt.Errorf("%s:%d: invalid archive line: %w", path, lineNo, uerr)
			}
			row, cerr := rec.toDomain()
			if cerr != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, cerr)
			}
			out = append(out, row)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r archiveRecord) toDomain() (domain.OperationAudit, error) {
	created, err := time.Parse(time.RFC3339Nano, r.CreatedAt)
	if err != nil {
		return domain.OperationAudit{}, fmt.Errorf("invalid created_at %q: %w", r.CreatedAt, err)
	}
	payload := r.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	return domain.OperationAudit{
		ID: r.AuditID, UserID: r.UserID, ResourceType: r.ResourceType, ResourceID: r.ResourceID,
		Action: r.Action, Payload: payload, IP: r.IP, UserAgent: r.UserAgent,
		CreatedAt: created.UTC(), ChainSeq: r.ChainSeq, PrevHash: r.PrevHash, EntryHash: r.EntryHash,
	}, nil
}

// ListChained 实现 ChainScanner：内存分页服务，语义与仓储一致（chain_seq 严格大于 afterSeq 升序）。
func (s *ArchiveScanner) ListChained(_ context.Context, afterSeq int64, limit int) ([]domain.OperationAudit, error) {
	if s == nil {
		return nil, errors.New("archive scanner is not configured")
	}
	out := make([]domain.OperationAudit, 0, limit)
	for _, r := range s.rows {
		if r.ChainSeq <= afterSeq {
			continue
		}
		out = append(out, r)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}
