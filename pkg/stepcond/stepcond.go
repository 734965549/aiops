// Package stepcond 步骤条件表达式（批次 L5e）：闭集声明式 JSON 的解析校验与求值。
//
// 安全姿态（docs/execution-center-review.md §4.3，实施契约 ops/execution-contract.md §3.6）：
//   - 非图灵完备：无 eval、无变量、无字符串插值、无函数调用，语法仅 all/any/not + 叶子比较；
//   - 路径闭集：仅 steps.<step_order>.status 与 steps.<step_order>.output.<field>[.<field>]；
//   - 表达式只影响调度（步骤执行/跳过），永不进入命令构造——与 argv 渲染完全隔离；
//   - 求值错误（类型不匹配/引用未完成步骤）返回 error，调用方按 false 处理并可观测地落账，不静默。
//
// 本包只依赖标准库：runbook 写入期校验与 execution 运行期求值共用同一语法实现，
// 避免两个限界上下文各自镜像语法造成漂移。
package stepcond

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// 语法上限（防止构造病态表达式拖慢调度循环）。
const (
	MaxDepth        = 4
	MaxNodes        = 32
	MaxChildren     = 16
	MaxStringLen    = 256
	MaxFieldSegment = 3
)

// Op 叶子比较算子闭集。
type Op string

const (
	OpEq       Op = "eq"
	OpNeq      Op = "neq"
	OpLt       Op = "lt"
	OpLte      Op = "lte"
	OpGt       Op = "gt"
	OpGte      Op = "gte"
	OpContains Op = "contains"
	OpExists   Op = "exists"
)

var validOps = map[Op]bool{
	OpEq: true, OpNeq: true, OpLt: true, OpLte: true,
	OpGt: true, OpGte: true, OpContains: true, OpExists: true,
}

// 步骤状态字面值（与 execution domain.StepStatus 同步；本包不依赖 domain）。
const (
	StatusSuccess = "success"
	StatusFailed  = "failed"
	StatusSkipped = "skipped"
)

var statusLiterals = map[string]bool{StatusSuccess: true, StatusFailed: true, StatusSkipped: true}

// Path 叶子取值路径。Field 为 nil 表示取 status；否则取 output 下的嵌套字段。
type Path struct {
	StepOrder int
	Field     []string
}

// IsStatus 是否 status 路径。
func (p Path) IsStatus() bool { return len(p.Field) == 0 }

// Leaf 叶子比较。
type Leaf struct {
	Path  Path
	Op    Op
	Value any // string | float64 | bool；exists 为 nil
}

// Node 表达式 AST 节点：All/Any/Not/Leaf 恰有其一非空。
type Node struct {
	All  []*Node
	Any  []*Node
	Not  *Node
	Leaf *Leaf
}

// Parse 解析并校验表达式（写入期 fail-fast 与运行期求值前共用）。
func Parse(raw map[string]any) (*Node, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("condition must be a non-empty object")
	}
	count := 0
	node, err := parseNode(raw, 1, &count)
	if err != nil {
		return nil, err
	}
	return node, nil
}

func parseNode(raw map[string]any, depth int, count *int) (*Node, error) {
	if depth > MaxDepth {
		return nil, fmt.Errorf("condition nesting exceeds %d levels", MaxDepth)
	}
	*count++
	if *count > MaxNodes {
		return nil, fmt.Errorf("condition exceeds %d nodes", MaxNodes)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("condition node must not be empty")
	}
	if v, ok := raw["all"]; ok {
		children, err := parseChildren("all", v, raw, depth, count)
		if err != nil {
			return nil, err
		}
		return &Node{All: children}, nil
	}
	if v, ok := raw["any"]; ok {
		children, err := parseChildren("any", v, raw, depth, count)
		if err != nil {
			return nil, err
		}
		return &Node{Any: children}, nil
	}
	if v, ok := raw["not"]; ok {
		if len(raw) != 1 {
			return nil, fmt.Errorf("\"not\" node must not carry sibling keys")
		}
		child, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("\"not\" operand must be an object")
		}
		inner, err := parseNode(child, depth+1, count)
		if err != nil {
			return nil, err
		}
		return &Node{Not: inner}, nil
	}
	leaf, err := parseLeaf(raw)
	if err != nil {
		return nil, err
	}
	return &Node{Leaf: leaf}, nil
}

func parseChildren(kind string, v any, raw map[string]any, depth int, count *int) ([]*Node, error) {
	if len(raw) != 1 {
		return nil, fmt.Errorf("%q node must not carry sibling keys", kind)
	}
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%q operand must be an array", kind)
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%q operand must not be empty", kind)
	}
	if len(list) > MaxChildren {
		return nil, fmt.Errorf("%q operand exceeds %d children", kind, MaxChildren)
	}
	out := make([]*Node, 0, len(list))
	for _, item := range list {
		child, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%q children must be objects", kind)
		}
		n, err := parseNode(child, depth+1, count)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func parseLeaf(raw map[string]any) (*Leaf, error) {
	for k := range raw {
		if k != "path" && k != "op" && k != "value" {
			return nil, fmt.Errorf("unknown condition key %q", k)
		}
	}
	pathRaw, ok := raw["path"].(string)
	if !ok || strings.TrimSpace(pathRaw) == "" {
		return nil, fmt.Errorf("condition leaf requires string \"path\"")
	}
	path, err := parsePath(pathRaw)
	if err != nil {
		return nil, err
	}
	opRaw, ok := raw["op"].(string)
	if !ok || !validOps[Op(opRaw)] {
		return nil, fmt.Errorf("condition leaf op must be one of eq/neq/lt/lte/gt/gte/contains/exists")
	}
	op := Op(opRaw)
	value, hasValue := raw["value"]
	if op == OpExists {
		if hasValue {
			return nil, fmt.Errorf("op exists must not carry value")
		}
		if path.IsStatus() {
			return nil, fmt.Errorf("op exists applies to output paths only")
		}
		return &Leaf{Path: path, Op: op}, nil
	}
	if !hasValue {
		return nil, fmt.Errorf("op %s requires value", op)
	}
	norm, err := normalizeValue(op, path, value)
	if err != nil {
		return nil, err
	}
	return &Leaf{Path: path, Op: op, Value: norm}, nil
}

func normalizeValue(op Op, path Path, v any) (any, error) {
	if path.IsStatus() {
		if op != OpEq && op != OpNeq {
			return nil, fmt.Errorf("status path supports eq/neq only")
		}
		s, ok := v.(string)
		if !ok || !statusLiterals[s] {
			return nil, fmt.Errorf("status value must be one of success/failed/skipped")
		}
		return s, nil
	}
	switch op {
	case OpLt, OpLte, OpGt, OpGte:
		f, ok := toFloat(v)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("op %s requires a numeric value", op)
		}
		return f, nil
	case OpContains:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("op contains requires a string value")
		}
		if len([]rune(s)) > MaxStringLen {
			return nil, fmt.Errorf("string value exceeds %d characters", MaxStringLen)
		}
		return s, nil
	default: // eq/neq
		if f, ok := toFloat(v); ok {
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, fmt.Errorf("numeric value must be finite")
			}
			return f, nil
		}
		switch t := v.(type) {
		case string:
			if len([]rune(t)) > MaxStringLen {
				return nil, fmt.Errorf("string value exceeds %d characters", MaxStringLen)
			}
			return t, nil
		case bool:
			return t, nil
		}
		return nil, fmt.Errorf("op %s requires a string, number or boolean value", op)
	}
}

func parsePath(raw string) (Path, error) {
	parts := strings.Split(strings.TrimSpace(raw), ".")
	if len(parts) < 3 || parts[0] != "steps" {
		return Path{}, fmt.Errorf("path %q must look like steps.<order>.status or steps.<order>.output.<field>", raw)
	}
	order, err := strconv.Atoi(parts[1])
	if err != nil || order < 1 || strconv.Itoa(order) != parts[1] {
		return Path{}, fmt.Errorf("path %q has invalid step order", raw)
	}
	switch parts[2] {
	case "status":
		if len(parts) != 3 {
			return Path{}, fmt.Errorf("path %q: status takes no sub-path", raw)
		}
		return Path{StepOrder: order}, nil
	case "output":
		fields := parts[3:]
		if len(fields) == 0 || len(fields) > MaxFieldSegment {
			return Path{}, fmt.Errorf("path %q must address 1-%d output field segments", raw, MaxFieldSegment)
		}
		for _, f := range fields {
			if !validSegment(f) {
				return Path{}, fmt.Errorf("path %q has invalid field segment %q", raw, f)
			}
		}
		return Path{StepOrder: order, Field: append([]string(nil), fields...)}, nil
	default:
		return Path{}, fmt.Errorf("path %q must address status or output", raw)
	}
}

func validSegment(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// Refs 返回表达式引用的全部 step_order（去重升序）——写入期据此校验"仅可引用祖先步骤"。
func (n *Node) Refs() []int {
	set := map[int]bool{}
	n.collectRefs(set)
	out := make([]int, 0, len(set))
	for o := range set {
		out = append(out, o)
	}
	sort.Ints(out)
	return out
}

func (n *Node) collectRefs(set map[int]bool) {
	if n == nil {
		return
	}
	if n.Leaf != nil {
		set[n.Leaf.Path.StepOrder] = true
		return
	}
	for _, c := range n.All {
		c.collectRefs(set)
	}
	for _, c := range n.Any {
		c.collectRefs(set)
	}
	n.Not.collectRefs(set)
}

// StepView 求值时被引用步骤的只读视图。
type StepView struct {
	Status string
	Output map[string]any
}

// Resolver 按 step_order 解析被引用步骤；第二返回值 false 表示步骤不存在。
type Resolver func(order int) (StepView, bool)

// Eval 求值。不短路——任何子节点的求值错误都会向上冒泡，保证错误恒可观测。
func Eval(n *Node, resolve Resolver) (bool, error) {
	if n == nil {
		return false, fmt.Errorf("empty condition")
	}
	switch {
	case n.Leaf != nil:
		return evalLeaf(n.Leaf, resolve)
	case n.All != nil:
		return evalGroup(n.All, resolve, true)
	case n.Any != nil:
		return evalGroup(n.Any, resolve, false)
	case n.Not != nil:
		v, err := Eval(n.Not, resolve)
		if err != nil {
			return false, err
		}
		return !v, nil
	}
	return false, fmt.Errorf("empty condition node")
}

func evalGroup(children []*Node, resolve Resolver, all bool) (bool, error) {
	result := all
	var firstErr error
	for _, c := range children {
		v, err := Eval(c, resolve)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		if all {
			result = result && v
		} else {
			result = result || v
		}
	}
	if firstErr != nil {
		return false, firstErr
	}
	return result, nil
}

func evalLeaf(l *Leaf, resolve Resolver) (bool, error) {
	view, ok := resolve(l.Path.StepOrder)
	if !ok {
		return false, fmt.Errorf("step %d referenced by condition does not exist", l.Path.StepOrder)
	}
	if !statusLiterals[view.Status] {
		return false, fmt.Errorf("step %d referenced by condition has not completed (status=%s)", l.Path.StepOrder, view.Status)
	}
	if l.Path.IsStatus() {
		eq := view.Status == l.Value.(string)
		if l.Op == OpNeq {
			return !eq, nil
		}
		return eq, nil
	}
	actual, present := lookup(view, l.Path.Field)
	if l.Op == OpExists {
		return present, nil
	}
	// 缺席（含引用 skipped 步骤输出的级联场景）：比较恒 false，不视为错误。
	if !present {
		return false, nil
	}
	switch l.Op {
	case OpEq:
		return equal(actual, l.Value), nil
	case OpNeq:
		return !equal(actual, l.Value), nil
	case OpLt, OpLte, OpGt, OpGte:
		a, ok := toFloat(actual)
		if !ok {
			return false, fmt.Errorf("op %s requires a numeric output field, got %s", l.Op, kind(actual))
		}
		b := l.Value.(float64)
		switch l.Op {
		case OpLt:
			return a < b, nil
		case OpLte:
			return a <= b, nil
		case OpGt:
			return a > b, nil
		default:
			return a >= b, nil
		}
	case OpContains:
		want := l.Value.(string)
		switch t := actual.(type) {
		case string:
			return strings.Contains(t, want), nil
		case []any:
			for _, item := range t {
				if s, ok := item.(string); ok && s == want {
					return true, nil
				}
			}
			return false, nil
		case []string:
			for _, s := range t {
				if s == want {
					return true, nil
				}
			}
			return false, nil
		}
		return false, fmt.Errorf("op contains requires a string or array output field, got %s", kind(actual))
	}
	return false, fmt.Errorf("unsupported op %s", l.Op)
}

func lookup(view StepView, fields []string) (any, bool) {
	if view.Status == StatusSkipped || view.Output == nil {
		return nil, false
	}
	var cur any = view.Output
	for _, f := range fields {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		next, ok := m[f]
		if !ok {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

func equal(actual, expected any) bool {
	if a, ok := toFloat(actual); ok {
		b, ok := expected.(float64)
		return ok && a == b
	}
	switch t := actual.(type) {
	case string:
		b, ok := expected.(string)
		return ok && t == b
	case bool:
		b, ok := expected.(bool)
		return ok && t == b
	}
	return false
}

func toFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case int:
		return float64(t), true
	case int32:
		return float64(t), true
	case int64:
		return float64(t), true
	case uint:
		return float64(t), true
	case uint32:
		return float64(t), true
	case uint64:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	}
	return 0, false
}

func kind(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case []any, []string:
		return "array"
	case map[string]any:
		return "object"
	case nil:
		return "null"
	}
	if _, ok := toFloat(v); ok {
		return "number"
	}
	return "unknown"
}
