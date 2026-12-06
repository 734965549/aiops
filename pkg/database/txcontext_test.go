package database

import (
	"context"
	"testing"

	"gorm.io/gorm"
)

func TestTxOrDBResolution(t *testing.T) {
	fallback := &gorm.DB{}
	tx := &gorm.DB{}
	if got := TxOrDB(context.Background(), fallback); got != fallback {
		t.Fatal("no tx in ctx must resolve fallback")
	}
	ctx := ContextWithTx(context.Background(), tx)
	if got := TxOrDB(ctx, fallback); got != tx {
		t.Fatal("tx in ctx must win over fallback")
	}
	if got := TxOrDB(nil, fallback); got != fallback {
		t.Fatal("nil ctx must resolve fallback")
	}
}
