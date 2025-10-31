package server

import (
	"testing"

	"narrative-hunter/internal/database"
)

func TestParseTreasureListPayload(t *testing.T) {
	payload := []byte(`{
		"data": [
			{
				"target_token": " 0x123 ",
				"chain": " bsc ",
				"token1_symbol": " AVL "
			},
			{
				"target_token": "",
				"chain": "eth",
				"token1_symbol": "NULL"
			}
		]
	}`)

	tokens, err := parseTreasureListPayload(payload)
	if err != nil {
		t.Fatalf("parseTreasureListPayload 返回错误: %v", err)
	}

	if len(tokens) != 1 {
		t.Fatalf("期望返回 1 个 token, 实际为 %d", len(tokens))
	}

	token := tokens[0]
	if token.TokenID != "0x123" {
		t.Fatalf("期望 token_id 为 0x123, 实际为 %s", token.TokenID)
	}
	if token.Chain != "bsc" {
		t.Fatalf("期望 chain 为 bsc, 实际为 %s", token.Chain)
	}
	if token.Symbol != "AVL" {
		t.Fatalf("期望 symbol 为 AVL, 实际为 %s", token.Symbol)
	}
}

func TestMergeTokenIdentities(t *testing.T) {
	primary := []database.TokenIdentity{
		{TokenID: "0x123", Chain: "bsc"},
	}
	extra := []database.TokenIdentity{
		{TokenID: "0x123", Chain: "bsc", Symbol: "AVL"},
		{TokenID: "0x456", Chain: "eth", Symbol: "DEF"},
	}

	merged := mergeTokenIdentities(primary, extra)
	if len(merged) != 2 {
		t.Fatalf("期望合并后返回 2 个 token, 实际为 %d", len(merged))
	}

	if merged[0].Symbol != "AVL" {
		t.Fatalf("期望第一个 token symbol 被更新为 AVL, 实际为 %s", merged[0].Symbol)
	}

	if merged[1].TokenID != "0x456" || merged[1].Chain != "eth" || merged[1].Symbol != "DEF" {
		t.Fatalf("期望新增 token (0x456, eth, DEF), 实际为 %+v", merged[1])
	}
}
