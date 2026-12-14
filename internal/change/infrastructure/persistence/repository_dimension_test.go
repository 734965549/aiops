package persistence

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/change/application"
)

// repository_dimension_test.go 批次 L4c-1：维度快照过滤 SQL 生成钉值（DryRun 免真实库）。
// 关键不变量：三维精确匹配且各自独立 AND，哨兵值 'unknown' 与其他值同等参与匹配。

func TestDimensionFiltersExactMatchAnded(t *testing.T) {
	sql := filterSQL(t, application.Filter{BusinessLine: "支付", Environment: "prod", Cluster: "cn-east-3a"})
	for _, frag := range []string{"business_line = $", "environment = $", "cluster = $"} {
		if !strings.Contains(sql, frag) {
			t.Fatalf("sql missing %q: %s", frag, sql)
		}
	}
	if strings.Contains(sql, "OR") {
		t.Fatalf("dimension filters must not introduce OR groups: %s", sql)
	}
}

func TestDimensionFilterUnknownSentinelMatches(t *testing.T) {
	sql := filterSQL(t, application.Filter{Environment: application.DimensionUnknown})
	if !strings.Contains(sql, "environment = $") {
		t.Fatalf("unknown sentinel must filter verbatim: %s", sql)
	}
}

func TestEmptyDimensionFiltersOmitted(t *testing.T) {
	sql := filterSQL(t, application.Filter{Status: "done"})
	for _, col := range []string{"business_line", "environment = ", "cluster"} {
		if strings.Contains(sql, col) {
			t.Fatalf("empty dimension filter must not constrain %q: %s", col, sql)
		}
	}
}
