// ai-mock-provider 是 AI E2E 用的脚本化 OpenAI 兼容模型服务。
//
// 它只监听 loopback，按用户问题中的标记返回自由文本回答或原生工具调用（native tool_calls）：
//   - MOCK_TOOL_LOOP：首轮调用 alarm.analyze + metrics.query，后续轮返回正常回答；
//   - MOCK_TOOL_DENY：首轮以空参数调用 execution.tasks.propose（批次 L5h 且提议端口装配时，
//     服务端按闭集 Schema 返回 invalid_argument；端口未装配时才按 Loop 未开放工具拒绝），后续轮返回回答；
//   - MOCK_TOOL_INFINITE：先调用 alarm.analyze、之后每轮调用不同时间窗口的 metrics.query，
//     用于验证 Agent Loop 4 轮取数 + 无工具收尾调用仍要求工具时的耗尽降级；
//   - MOCK_TOOL_RULES：从标记后的 JSON 读取账号/命名空间/指标参数，首轮同时调用
//     alert.rules.list 与 metrics.query，用于规则体检 E2E；
//   - MOCK_TOOL_DISCOVERY：从标记后的 JSON 读取账号，首轮调用 accounts.list 与
//     resources.list，用于上下文发现 E2E；
//   - MOCK_STREAM_429：首次返回 429（Retry-After: 1），用于验证退避重试；
//   - MOCK_STREAM_429_ALWAYS：每次返回 429，响应体含 quota resets in 2h；
//   - MOCK_STREAM_PARTIAL：输出一段内容后断开连接，用于验证部分保留；
//   - MOCK_STREAM_SLOW：慢速输出（约 45s），用于验证流式不再使用 30s 总超时；
//   - [SLOW]：延迟响应，用于验证流式取消。
//
// 三条模型消费路径按 system prompt 区分（协议形状不同，不可混淆）：
//   - chat v2（唯一对话内核）：要么发起 native tool_calls 要么输出自由文本正文，
//     平台不解析 JSON 信封；轮次判定无状态化——请求中出现 role=tool 消息即
//     表示工具结果已返回，下一轮直接输出最终回答；
//   - analyze-alert（system 含「告警分析助手」）：仍消费结构化 answer JSON；
//   - 巡检分析（system 含「巡检分析器」）：从输入提取 evidence_id/check 生成
//     合法 findings JSON。
//
// 该工具仅供 scripts/e2e-ai-*.ps1 在 dev 环境使用，不参与生产构建。
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	evidenceIDPattern    = regexp.MustCompile(`"evidence_id"\s*:\s*"([^"]+)"`)
	evidenceCheckPattern = regexp.MustCompile(`"check"\s*:\s*"([^"]+)"`)
)

// chatAnswerText 是 chat v2 路径的默认自由文本回答（v2 无 JSON 信封，
// 正文原样展示给用户并落库为 summary）。
const chatAnswerText = "E2E 模拟回答：已基于当前只读观测完成分析。建议核对近期变更并观察关键指标 10 分钟，影响范围以实际告警为准。"

// rulesAnswerText 必须携带「规则体检」「指标证据」标记词——e2e-ai-rules.ps1
// 据此断言模型确实读到了规则与指标证据后的回答。
const rulesAnswerText = "E2E 规则体检：已读取告警规则与指标证据。规则阈值需要结合趋势复核，建议核对阈值与破限点并继续观察 10 分钟。"

// analysisAnswerJSON 是 analyze-alert 路径的结构化回答（该路径仍消费 JSON 信封）。
const analysisAnswerJSON = `{"summary":"E2E 模拟回答：已基于当前只读观测完成分析。","evidence":["mock-evidence"],"impact":["影响范围以实际告警为准"],"recommendations":["核对近期变更","观察关键指标 10 分钟"],"risk_level":"low","require_confirm":false,"actions":[],"rollback":"无变更动作","uncertainties":[],"insufficient_context":false}`

// inspectionFindingsTemplate 巡检分析场景的合法 findings 输出：
// category/evidence_refs 由 prompt 输入真实提取，保证服务端校验通过。
const inspectionFindingsTemplate = `{"findings":[{"category":%q,"risk_level":"high","summary":"E2E 模拟巡检发现：指标峰值越限","detail":"mock provider 基于输入证据摘要生成","affected_services":[],"evidence_refs":[%q],"confidence":0.8,"uncertainty":"mock 输出仅供链路验证","recommendations":[{"title":"核对峰值时段","reason":"E2E 模拟建议","suggested_action":"人工排查"}]}]}`

type discoveryScenarioParams struct {
	AccountID string `json:"account_id"`
}

type ruleScenarioParams struct {
	AccountID  string            `json:"account_id"`
	Region     string            `json:"region"`
	Namespace  string            `json:"namespace"`
	Metric     string            `json:"metric"`
	Dimensions map[string]string `json:"dimensions"`
	From       int64             `json:"from"`
	To         int64             `json:"to"`
	Period     int               `json:"period"`
}

// chatMessage Content 为 any：纯文本消息是字符串，多模态 user 消息是
// content parts 数组（text + image_url，批次 X7 图片链路 E2E 需要捕获原始形状）。
// tool_calls/tool_call_id 原样透传，保证 /__debug/last-request 捕获完整性。
type chatMessage struct {
	Role       string `json:"role"`
	Content    any    `json:"content"`
	ToolCalls  any    `json:"tool_calls,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
}

type chatRequest struct {
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream,omitempty"`
	// Tools 是 native 协议下发的工具定义，原样捕获供调试端点断言。
	Tools any `json:"tools,omitempty"`
}

// mockToolCall 是 mock 决定发起的一次原生工具调用。
type mockToolCall struct {
	Name string
	Args string
}

// mockDecision 是一轮补全的决策：要么工具调用回合，要么最终文本回合。
type mockDecision struct {
	Calls []mockToolCall
	Text  string
}

type completionUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type wireToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type completionMessage struct {
	Role      string         `json:"role"`
	Content   string         `json:"content"`
	ToolCalls []wireToolCall `json:"tool_calls,omitempty"`
}

type completionResponse struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Choices []struct {
		Index        int               `json:"index"`
		Message      completionMessage `json:"message"`
		FinishReason string            `json:"finish_reason"`
	} `json:"choices"`
	Usage completionUsage `json:"usage"`
}

func main() {
	addr := flag.String("addr", "127.0.0.1:18081", "listen address")
	slow := flag.Duration("slow", 5*time.Second, "delay for prompts containing [SLOW]")
	flag.Parse()

	state := &scenarioState{seen: map[string]int{}}
	mux := newMockMux(state, slow)

	log.Printf("ai mock provider listening on http://%s", *addr)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}

// newMockMux 组装 mock 的 HTTP 路由（main 与测试共用）。
func newMockMux(state *scenarioState, slow *time.Duration) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("/__debug/last-request", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		req, ok := state.lastChatRequest()
		if !ok {
			http.Error(w, "no request captured", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(req)
	})
	mux.HandleFunc("/__debug/json-hash", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			http.Error(w, "invalid JSON body", http.StatusBadRequest)
			return
		}
		canonical, err := json.Marshal(value)
		if err != nil {
			http.Error(w, "invalid JSON value", http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256(canonical)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"canonical": string(canonical), "sha256": hex.EncodeToString(sum[:]),
		})
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req chatRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		state.captureChatRequest(req)
		prompt := joinPrompt(req.Messages)
		// 限流/断流场景在模型调用前直接处理，便于稳定触发。
		if strings.Contains(prompt, "MOCK_STREAM_429_ALWAYS") {
			writeRateLimited(w, "quota resets in 2h", "1")
			return
		}
		if strings.Contains(prompt, "MOCK_STREAM_429") && state.markOnce("stream_429") {
			writeRateLimited(w, "quota resets in 1s", "1")
			return
		}
		if strings.Contains(prompt, "MOCK_STREAM_PARTIAL") && state.markOnce("stream_partial") {
			serveInterruptedStream(w)
			return
		}
		if strings.Contains(prompt, "[SLOW]") {
			select {
			case <-time.After(*slow):
			case <-r.Context().Done():
				return
			}
		}
		decision, scenario := decideResponse(req.Messages)
		log.Printf("completion served: scenario=%s tool_calls=%d stream=%t prompt_runes=%d", scenario, len(decision.Calls), req.Stream, len([]rune(prompt)))

		if req.Stream {
			if strings.Contains(prompt, "MOCK_STREAM_SLOW") {
				serveStreamDecision(w, r, decision, 3*time.Second)
				return
			}
			serveStreamDecision(w, r, decision, 0)
			return
		}
		writeCompletion(w, decision)
	})
	return mux
}

// writeCompletion 写非流式响应：工具回合 content 为空并携带 tool_calls，
// 文本回合 content 为最终回答（native 响应解析与文本协议不同——
// content 为空但 tool_calls 非空是合法工具调用回合）。
func writeCompletion(w http.ResponseWriter, decision mockDecision) {
	message := completionMessage{Role: "assistant", Content: decision.Text}
	finishReason := "stop"
	if len(decision.Calls) > 0 {
		message.Content = ""
		message.ToolCalls = buildWireToolCalls(decision.Calls)
		finishReason = "tool_calls"
	}
	resp := completionResponse{
		ID:     "chatcmpl-aiops-e2e",
		Object: "chat.completion",
		Usage:  completionUsage{PromptTokens: 100, CompletionTokens: 100, TotalTokens: 200},
	}
	resp.Choices = append(resp.Choices, struct {
		Index        int               `json:"index"`
		Message      completionMessage `json:"message"`
		FinishReason string            `json:"finish_reason"`
	}{Index: 0, Message: message, FinishReason: finishReason})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func buildWireToolCalls(calls []mockToolCall) []wireToolCall {
	out := make([]wireToolCall, 0, len(calls))
	for i, call := range calls {
		args := strings.TrimSpace(call.Args)
		if args == "" {
			args = "{}"
		}
		wire := wireToolCall{ID: fmt.Sprintf("call_%d", i), Type: "function"}
		wire.Function.Name = call.Name
		wire.Function.Arguments = args
		out = append(out, wire)
	}
	return out
}

func writeRateLimited(w http.ResponseWriter, message, retryAfter string) {
	w.Header().Set("Content-Type", "application/json")
	if retryAfter != "" {
		w.Header().Set("Retry-After", retryAfter)
	}
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": message}})
}

// serveInterruptedStream 输出一段内容后直接关闭连接，模拟生成中断。
// v2 纯文本口径：分片就是正文片段，不再是 JSON 信封残片。
func serveInterruptedStream(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	flusher, _ := w.(http.Flusher)
	_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"部分回答内容（流中断前）"}}]}`+"\n\n")
	if flusher != nil {
		flusher.Flush()
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		panic(http.ErrAbortHandler)
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	_ = conn.Close()
}

// serveStreamDecision 写流式响应：工具回合按 index 分片下发 tool_calls
// （首个分片携带 id/name/完整 arguments，平台按 index 重组），
// 文本回合沿用 reasoning_content + content 分片。
func serveStreamDecision(w http.ResponseWriter, r *http.Request, decision mockDecision, delay time.Duration) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, _ := w.(http.Flusher)
	send := func(payload any) bool {
		raw, err := json.Marshal(payload)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	chunk := func(delta map[string]any) bool {
		return send(map[string]any{
			"id": "chatcmpl-aiops-e2e", "object": "chat.completion.chunk",
			"choices": []any{map[string]any{"index": 0, "delta": delta}},
		})
	}
	finish := func(reason string) bool {
		return send(map[string]any{
			"id": "chatcmpl-aiops-e2e", "object": "chat.completion.chunk",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]string{}, "finish_reason": reason}},
			"usage":   map[string]int{"prompt_tokens": 100, "completion_tokens": 100, "total_tokens": 200},
		})
	}
	done := func() {
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}

	if len(decision.Calls) > 0 {
		for i, call := range buildWireToolCalls(decision.Calls) {
			if r.Context().Err() != nil {
				return
			}
			if !chunk(map[string]any{"tool_calls": []any{map[string]any{
				"index":    i,
				"id":       call.ID,
				"type":     "function",
				"function": map[string]string{"name": call.Function.Name, "arguments": call.Function.Arguments},
			}}}) {
				return
			}
		}
		if !finish("tool_calls") {
			return
		}
		done()
		return
	}

	if !chunk(map[string]any{"reasoning_content": "正在核对上下文与只读观测。"}) {
		return
	}
	runes := []rune(decision.Text)
	const contentChunkRunes = 24
	for start := 0; start < len(runes); start += contentChunkRunes {
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		if r.Context().Err() != nil {
			return
		}
		end := start + contentChunkRunes
		if end > len(runes) {
			end = len(runes)
		}
		if !chunk(map[string]any{"content": string(runes[start:end])}) {
			return
		}
	}
	if !finish("stop") {
		return
	}
	done()
}

type scenarioState struct {
	mu   sync.Mutex
	seen map[string]int
	last *chatRequest
}

func (s *scenarioState) captureChatRequest(req chatRequest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	req.Messages = append([]chatMessage(nil), req.Messages...)
	s.last = &req
}

func (s *scenarioState) lastChatRequest() (chatRequest, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		return chatRequest{}, false
	}
	out := *s.last
	out.Messages = append([]chatMessage(nil), s.last.Messages...)
	return out, true
}

// markOnce 返回 key 是否首次命中，用于限流/断流场景只触发一次。
func (s *scenarioState) markOnce(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen[key]++
	return s.seen[key] == 1
}

// weaveEdgesResponse 生成编织场景的动态响应：从 user prompt 的 resources 数组
// 取前两个资源 id 产出一对 depends_on 边（confidence/reasoning 齐全的结构化输出）。
// 若输入包含 vpc_id 引用关系，额外产出一条 located_in 边——W-fix-4 起该边按构造
// 被查询期派生覆盖，服务端 pair 强制抑制为 already_present 不持久化：
// E2E 由此转为覆盖 W-fix-4 的派生抑制路径（verified 级 live 覆盖随修复按设计消亡——
// 凡字段匹配可 verified 的边恒为派生副本，verified 的真实增量路径只剩会话/trace
// 证据，由单测/集成矩阵承载）。
func weaveEdgesResponse(messages []chatMessage) string {
	for _, message := range messages {
		if message.Role != "user" {
			continue
		}
		text := messageTextContent(message.Content)
		idx := strings.Index(text, "\n")
		if idx < 0 {
			continue
		}
		var input struct {
			Resources []struct {
				ID      string            `json:"id"`
				Type    string            `json:"type"`
				CloudID string            `json:"cloud_id"`
				Labels  map[string]string `json:"labels"`
			} `json:"resources"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(text[idx+1:])), &input); err != nil {
			continue
		}
		if len(input.Resources) == 0 {
			return `{"edges":[]}`
		}
		type edge struct {
			Source     string  `json:"source"`
			Target     string  `json:"target"`
			Type       string  `json:"type"`
			Confidence float64 `json:"confidence"`
			Reasoning  string  `json:"reasoning"`
		}
		edges := []edge{}
		// vpc_id 精确引用对：ecs 的 labels.vpc_id 命中另一资源的 cloud_id 时，
		// 产出 located_in——W-fix-3 起投影携带 cloud_id，mock 与真实模型一样
		// 具备精确匹配能力；无精确命中时回退 type=vpc 启发式（fake scaffold 形态稳定）。
		vpcID := ""
		vpcRef := ""
		sourceID := ""
		cloudIndex := map[string]string{}
		fallbackVpcID := ""
		for _, res := range input.Resources {
			if res.CloudID != "" {
				cloudIndex[res.CloudID] = res.ID
			}
			if res.Type == "vpc" && fallbackVpcID == "" {
				fallbackVpcID = res.ID
			}
		}
		for _, res := range input.Resources {
			if res.Type == "vpc" {
				continue
			}
			ref, ok := res.Labels["vpc_id"]
			if !ok || sourceID != "" {
				continue
			}
			if target, hit := cloudIndex[ref]; hit {
				sourceID = res.ID
				vpcID = target
				vpcRef = ref
			}
		}
		if vpcID == "" {
			vpcID = fallbackVpcID
		}
		if sourceID == "" {
			for _, res := range input.Resources {
				if res.Type == "vpc" {
					continue
				}
				if _, ok := res.Labels["vpc_id"]; ok && vpcID != "" {
					sourceID = res.ID
					vpcRef = res.Labels["vpc_id"]
					break
				}
			}
		}
		if sourceID != "" && vpcID != "" {
			edges = append(edges, edge{Source: sourceID, Target: vpcID, Type: "located_in", Confidence: 0.9, Reasoning: "vpc_id 引用 " + vpcRef})
		}
		if len(input.Resources) >= 2 {
			first := input.Resources[0]
			second := input.Resources[1]
			if first.ID != sourceID || second.ID != vpcID {
				edges = append(edges, edge{Source: first.ID, Target: second.ID, Type: "depends_on", Confidence: 0.3, Reasoning: "mock 类型搭配推断"})
			}
		}
		out, err := json.Marshal(map[string]any{"edges": edges})
		if err != nil {
			return `{"edges":[]}`
		}
		return string(out)
	}
	return `{"edges":[]}`
}

// decideResponse 决定本轮响应。chat v2 轮次判定无状态化：
// 请求中 role=tool 消息的数量就是已完成的工具回合数——
// 首轮（无 tool 消息）按场景标记发起工具调用，后续轮返回最终回答；
// 同一会话重复执行同一场景不受计数器漂移影响。
func decideResponse(messages []chatMessage) (mockDecision, string) {
	// 服务端 user prompt 是 JSON 包装体（question/context/observations），
	// 标记与参数在 question 原文里；从解码后的原文提取，避免 JSON 转义
	// （{\"account_id\":...}）破坏参数解析。注意 joinPrompt 会把 system prompt
	// 与 user prompt 拼在一起，整体不再是合法 JSON，必须逐条消息解析。
	prompt := joinPrompt(messages)
	target := prompt
	for _, message := range messages {
		var body struct {
			Question string `json:"question"`
		}
		if err := json.Unmarshal([]byte(messageTextContent(message.Content)), &body); err == nil && strings.TrimSpace(body.Question) != "" {
			target = body.Question
			break
		}
	}
	// 拓扑编织场景（adr-huawei-native-first-sync W3）：user prompt 是
	// "请推断…输出 JSON：\n{resources/existing_edges/evidence_candidates}" 包装。
	// 解析资源清单动态产出边——引用真实输入 id 的合法输出才能走完
	// 验证/定级/持久化全链路；无法解析时退回空边集（合法回答）。
	if strings.Contains(prompt, "你是企业 CMDB 的拓扑编织器") {
		return mockDecision{Text: weaveEdgesResponse(messages)}, "topology_weave"
	}
	if strings.Contains(prompt, "你是企业运维平台的巡检分析器") {
		evID := "ev-unknown"
		if m := evidenceIDPattern.FindStringSubmatch(prompt); m != nil {
			evID = m[1]
		}
		check := "metrics.cpu"
		if m := evidenceCheckPattern.FindStringSubmatch(prompt); m != nil {
			check = m[1]
		}
		return mockDecision{Text: fmt.Sprintf(inspectionFindingsTemplate, check, evID)}, "inspection_analysis"
	}
	// analyze-alert 路径仍消费结构化 answer JSON（与 chat v2 自由文本区分）。
	if strings.Contains(prompt, "你是企业运维平台的告警分析助手") {
		return mockDecision{Text: analysisAnswerJSON}, "analyze_alert"
	}
	toolRounds := countToolMessages(messages)
	if strings.Contains(target, "MOCK_TOOL_INFINITE") {
		if toolRounds == 0 {
			return mockDecision{Calls: []mockToolCall{{Name: "alarm.analyze"}}}, "infinite"
		}
		from := int64(1700000000) + int64(toolRounds-1)*3600
		return mockDecision{Calls: []mockToolCall{{
			Name: "metrics.query",
			Args: fmt.Sprintf(`{"from":%d,"to":%d}`, from, from+3600),
		}}}, "infinite"
	}
	if idx := strings.Index(target, "MOCK_TOOL_DISCOVERY"); idx >= 0 {
		if toolRounds > 0 {
			return mockDecision{Text: chatAnswerText}, "answer_after_discovery"
		}
		var params discoveryScenarioParams
		decoder := json.NewDecoder(strings.NewReader(target[idx+len("MOCK_TOOL_DISCOVERY"):]))
		// 允许标记后不带参数（环境尚无账号）：EOF 按空参数处理。
		if err := decoder.Decode(&params); err != nil && err != io.EOF {
			log.Printf("discovery scenario params invalid: %v", err)
			return mockDecision{Text: chatAnswerText}, "discovery_params_invalid"
		}
		return mockDecision{Calls: []mockToolCall{
			{Name: "accounts.list"},
			{Name: "resources.list", Args: fmt.Sprintf(`{"account_id":%q,"resource_type":"rds","limit":5}`, params.AccountID)},
		}}, "discovery"
	}
	if idx := strings.Index(target, "MOCK_TOOL_RULES"); idx >= 0 {
		if toolRounds > 0 {
			return mockDecision{Text: rulesAnswerText}, "answer_after_rules"
		}
		var params ruleScenarioParams
		decoder := json.NewDecoder(strings.NewReader(target[idx+len("MOCK_TOOL_RULES"):]))
		if err := decoder.Decode(&params); err != nil {
			log.Printf("rules scenario params invalid: %v", err)
			return mockDecision{Text: chatAnswerText}, "rules_params_invalid"
		}
		if params.Period <= 0 {
			params.Period = 86400
		}
		dimensions, err := json.Marshal(params.Dimensions)
		if err != nil || len(params.Dimensions) == 0 {
			dimensions = []byte("{}")
		}
		rulesArgs, _ := json.Marshal(map[string]any{
			"account_id": params.AccountID, "region": params.Region, "namespace": params.Namespace, "limit": 10,
		})
		metricArgs, _ := json.Marshal(map[string]any{
			"account_id": params.AccountID, "region": params.Region, "namespace": params.Namespace,
			"metric": params.Metric, "dimensions": json.RawMessage(dimensions),
			"from": params.From, "to": params.To, "period": params.Period,
		})
		return mockDecision{Calls: []mockToolCall{
			{Name: "alert.rules.list", Args: string(rulesArgs)},
			{Name: "metrics.query", Args: string(metricArgs)},
		}}, "rules"
	}
	if strings.Contains(target, "MOCK_TOOL_DENY") {
		if toolRounds > 0 {
			return mockDecision{Text: chatAnswerText}, "answer_after_deny"
		}
		return mockDecision{Calls: []mockToolCall{{Name: "execution.tasks.propose"}}}, "deny"
	}
	if strings.Contains(target, "MOCK_TOOL_LOOP") {
		if toolRounds > 0 {
			return mockDecision{Text: chatAnswerText}, "answer_after_loop"
		}
		return mockDecision{Calls: []mockToolCall{{Name: "alarm.analyze"}, {Name: "metrics.query"}}}, "loop"
	}
	return mockDecision{Text: chatAnswerText}, "answer"
}

// countToolMessages 统计请求中的 tool 角色消息数——每条对应一次已完成的
// 工具调用结果回传（含被拒绝的调用，wire 协议要求每个 tool_call 都有结果消息）。
func countToolMessages(messages []chatMessage) int {
	count := 0
	for _, message := range messages {
		if message.Role == "tool" {
			count++
		}
	}
	return count
}

func joinPrompt(messages []chatMessage) string {
	parts := make([]string, 0, len(messages))
	for _, message := range messages {
		parts = append(parts, messageTextContent(message.Content))
	}
	return strings.Join(parts, "\n")
}

// messageTextContent 提取消息文本：纯文本原样；多模态 content parts 数组
// 提取 text 部分并以 [image_url] 占位标记图片（批次 X7 图片链路 E2E——
// 场景标记匹配不受图片影响，图片形状经 /__debug/last-request 断言）。
func messageTextContent(content any) string {
	switch v := content.(type) {
	case nil:
		return ""
	case string:
		return v
	case []any:
		texts := make([]string, 0, len(v))
		for _, part := range v {
			obj, ok := part.(map[string]any)
			if !ok {
				continue
			}
			switch obj["type"] {
			case "text":
				if text, ok := obj["text"].(string); ok {
					texts = append(texts, text)
				}
			case "image_url":
				texts = append(texts, "[image_url]")
			}
		}
		return strings.Join(texts, "\n")
	}
	return ""
}
