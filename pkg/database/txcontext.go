package database

import (
	"context"

	"gorm.io/gorm"
)

// txContextKey 是跨模块事务传播的 context 键（W1c）。
// 模块化单体内跨上下文写合并事务的标准机制：编排方开启事务并把 tx
// 放入 ctx，下游仓储经 TxOrDB 解析加入同一事务（GORM 嵌套 Transaction
// 退化为 SAVEPOINT，语义正确）。未携带 tx 时行为与现状完全一致。

type txContextKey struct{}

// ContextWithTx 返回携带事务的 ctx。
func ContextWithTx(ctx context.Context, tx *gorm.DB) context.Context {
	return context.WithValue(ctx, txContextKey{}, tx)
}

// TxOrDB 解析当前上下文应使用的 DB 句柄：ctx 携带事务时返回 tx，
// 否则返回 fallback。仓储写路径用此替代固定 db 句柄即可参与编排方事务。
func TxOrDB(ctx context.Context, fallback *gorm.DB) *gorm.DB {
	if ctx == nil {
		return fallback
	}
	if tx, ok := ctx.Value(txContextKey{}).(*gorm.DB); ok && tx != nil {
		return tx
	}
	return fallback
}
