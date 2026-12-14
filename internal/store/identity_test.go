package store

import (
	"context"
	"testing"

	"aihub/internal/cryptox"
)

func TestProviderSlugForChineseName(t *testing.T) {
	if got := ProviderSlug("豆包方舟（火山引擎）"); got != "provider" {
		t.Fatalf("name slug %s", got)
	}
	if got := ProviderSlugFor("豆包方舟（火山引擎）", "https://ark.cn-beijing.volces.com/api/v3"); got != "doubao" {
		t.Fatalf("doubao slug %s", got)
	}
	if got := ProviderSlugFor("通义千问（百炼兼容模式）", "https://dashscope.aliyuncs.com"); got != "qwen" {
		t.Fatalf("qwen slug %s", got)
	}
	if got := ProviderSlugFor("DeepSeek", "https://api.deepseek.com"); got != "deepseek" {
		t.Fatalf("deepseek slug %s", got)
	}
}

func TestBackfillProviderSlugsRenamesDoubao(t *testing.T) {
	ctx := context.Background()
	box, err := cryptox.New("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	pg, err := NewPG(ctx, "postgres://aigw:aigw@127.0.0.1:5432/aigw?sslmode=disable", box)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(pg.Close)
	if err := pg.Ping(ctx); err != nil {
		t.Skip(err)
	}
	if err := pg.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	var providerID, modelID int64
	if err := pg.Pool().QueryRow(ctx, `
		INSERT INTO providers (name, slug, protocol_family, base_url, path_prefix, upstream_key_enc, status)
		VALUES ('豆包方舟（火山引擎）', 'provider', 'openai', 'https://ark.cn-beijing.volces.com', '/api/v3', '\x00', 'active')
		RETURNING id
	`).Scan(&providerID); err != nil {
		t.Fatal(err)
	}
	if err := pg.Pool().QueryRow(ctx, `
		INSERT INTO models (alias, public_id, provider_id, upstream_model, vendor, model_name, display_name, client_protocols, status)
		VALUES ('provider/doubao-seedance-2-5-flash-261115', 'provider/doubao-seedance-2-5-flash-261115', $1, 'doubao-seedance-2-5-flash-261115', 'doubao', 'doubao-seedance-2-5-flash-261115', 'provider/doubao-seedance-2-5-flash-261115', '{chat}', 'active')
		RETURNING id
	`, providerID).Scan(&modelID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM models WHERE id=$1`, modelID)
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id=$1`, providerID)
	})

	n, err := pg.BackfillProviderSlugs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("renamed %d", n)
	}
	var slug, publicID string
	if err := pg.Pool().QueryRow(ctx, `SELECT slug FROM providers WHERE id=$1`, providerID).Scan(&slug); err != nil {
		t.Fatal(err)
	}
	if err := pg.Pool().QueryRow(ctx, `SELECT public_id FROM models WHERE id=$1`, modelID).Scan(&publicID); err != nil {
		t.Fatal(err)
	}
	if slug != "doubao" || publicID != "doubao/doubao-seedance-2-5-flash-261115" {
		t.Fatalf("slug %s public id %s", slug, publicID)
	}
	if again, err := pg.BackfillProviderSlugs(ctx); err != nil || again != 0 {
		t.Fatalf("second backfill %d %v", again, err)
	}
}
