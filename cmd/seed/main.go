// Command seed 写入演示数据：管理员、普通用户、模型和近 7 天的调用记录。
// 重复执行会先清掉这些演示行再重建，并重置管理员密码。
package main

import (
	"context"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"time"

	"aihub/internal/apierr"
	"aihub/internal/auth"
	"aihub/internal/config"
	"aihub/internal/cryptox"
	"aihub/internal/store"
	"aihub/internal/usage"

	"golang.org/x/crypto/bcrypt"
)

func main() {
	configPath := flag.String("config", "config.yaml", "config file")
	envPath := flag.String("env", "dev/demo.env", "where to write API keys")
	flag.Parse()
	cfg, err := config.Load(*configPath)
	if err != nil {
		fatal(err)
	}
	box, err := cryptox.New(cfg.Security.MasterKey)
	if err != nil {
		fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pg, err := store.NewPG(ctx, cfg.Database.DSN, box)
	if err != nil {
		fatal(err)
	}
	defer pg.Close()
	if err := pg.Migrate(ctx); err != nil {
		fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("admin123"), bcrypt.DefaultCost)
	if err != nil {
		fatal(err)
	}
	if err := pg.CreateAdmin(ctx, "admin", string(hash)); err != nil {
		fatal(err)
	}
	userHash, err := bcrypt.GenerateFromPassword([]byte("user123"), bcrypt.DefaultCost)
	if err != nil {
		fatal(err)
	}
	if err := pg.CreateAdmin(ctx, "user", string(userHash)); err != nil {
		fatal(err)
	}
	if err := reset(ctx, pg); err != nil {
		fatal(err)
	}

	userID, err := pg.AccountID(ctx, "user")
	if err != nil {
		fatal(err)
	}
	adminID, err := pg.AccountID(ctx, "admin")
	if err != nil {
		fatal(err)
	}
	if _, err := pg.UpdateAccount(ctx, store.Account{ID: userID, Status: "active", RPMLimit: 600, TPMLimit: 200000, Concurrency: 20}); err != nil {
		fatal(err)
	}
	if _, err := pg.UpdateAccount(ctx, store.Account{ID: adminID, Status: "active", RPMLimit: 300, TPMLimit: 100000, Concurrency: 10}); err != nil {
		fatal(err)
	}
	userKey, err := makeKey(ctx, pg, userID, "默认")
	if err != nil {
		fatal(err)
	}
	if _, err := makeKey(ctx, pg, userID, "旧密钥"); err != nil {
		fatal(err)
	}
	keys, err := pg.ListTokens(ctx, userID)
	if err != nil {
		fatal(err)
	}
	for _, k := range keys {
		if k.Name == "旧密钥" {
			if err := pg.RevokeToken(ctx, k.ID); err != nil {
				fatal(err)
			}
		}
	}
	adminKey, err := makeKey(ctx, pg, adminID, "默认")
	if err != nil {
		fatal(err)
	}

	openai, err := pg.CreateProvider(ctx, store.ProviderInput{
		Name: "mock-openai", ProtocolFamily: "openai", SupportsResponses: true,
		SupportedEndpoints: []string{"chat", "responses"},
		BaseURL: "http://127.0.0.1:9090", UpstreamKey: "sk-mock-openai",
		TimeoutFirstByteMs: 30000, TimeoutIdleMs: 60000, TimeoutTotalMs: 300000, Status: "active",
	})
	if err != nil {
		fatal(err)
	}
	backup, err := pg.CreateProvider(ctx, store.ProviderInput{
		Name: "mock-openai-backup", ProtocolFamily: "openai", SupportsResponses: false,
		SupportedEndpoints: []string{"chat"},
		BaseURL: "http://127.0.0.1:9090", UpstreamKey: "sk-mock-backup",
		TimeoutFirstByteMs: 30000, TimeoutIdleMs: 60000, TimeoutTotalMs: 300000, Status: "active",
	})
	if err != nil {
		fatal(err)
	}
	anthropic, err := pg.CreateProvider(ctx, store.ProviderInput{
		Name: "mock-anthropic", ProtocolFamily: "anthropic",
		SupportedEndpoints: []string{"messages"},
		BaseURL: "http://127.0.0.1:9090", UpstreamKey: "sk-mock-anthropic",
		TimeoutFirstByteMs: 30000, TimeoutIdleMs: 60000, TimeoutTotalMs: 300000, Status: "active",
	})
	if err != nil {
		fatal(err)
	}

	type priced struct {
		alias   string
		in, out float64
	}
	specs := []struct {
		in    store.ModelInput
		price priced
	}{
		{store.ModelInput{Alias: "eva-chat", ClientProtocols: []string{"chat"}, Status: "active", Routes: []store.ModelRoute{
			{ProviderID: openai.ID, UpstreamModel: "gpt-4o-mini", Priority: 10, Status: "active"},
		}}, priced{"eva-chat", 0.15, 0.60}},
		{store.ModelInput{Alias: "eva-pro", ClientProtocols: []string{"chat", "responses"}, Status: "active", Routes: []store.ModelRoute{
			{ProviderID: openai.ID, UpstreamModel: "gpt-4o", Priority: 10, Status: "active"},
		}}, priced{"eva-pro", 2.50, 10.00}},
		{store.ModelInput{Alias: "eva-legacy", ClientProtocols: []string{"responses"}, Status: "active", Routes: []store.ModelRoute{
			{ProviderID: backup.ID, UpstreamModel: "gpt-3.5-turbo", Priority: 10, Status: "active"},
		}}, priced{"eva-legacy", 0.50, 1.50}},
		{store.ModelInput{Alias: "mega-sonnet", ClientProtocols: []string{"messages"}, Status: "active", Routes: []store.ModelRoute{
			{ProviderID: anthropic.ID, UpstreamModel: "claude-3-5-sonnet", Priority: 10, Status: "active"},
		}}, priced{"mega-sonnet", 3.00, 15.00}},
		{store.ModelInput{Alias: "eva-failover", ClientProtocols: []string{"chat"}, Status: "active", Routes: []store.ModelRoute{
			{ProviderID: openai.ID, UpstreamModel: "fail-500", Priority: 10, Status: "active"},
			{ProviderID: backup.ID, UpstreamModel: "gpt-4o-mini", Priority: 20, Status: "active"},
		}}, priced{"eva-failover", 0.15, 0.60}},
	}
	oldAt := time.Now().Add(-90 * 24 * time.Hour)
	curAt := time.Now().Add(-8 * 24 * time.Hour)
	for _, sp := range specs {
		m, err := pg.CreateModel(ctx, sp.in)
		if err != nil {
			fatal(err)
		}
		if _, err := pg.AddPrice(ctx, m.ID, store.ModelPrice{InputPrice: sp.price.in * 1.4, OutputPrice: sp.price.out * 1.4, EffectiveAt: oldAt, EffectiveUntil: &curAt}); err != nil {
			fatal(err)
		}
		if _, err := pg.AddPrice(ctx, m.ID, store.ModelPrice{InputPrice: sp.price.in, OutputPrice: sp.price.out, EffectiveAt: curAt}); err != nil {
			fatal(err)
		}
	}

	userPeople := seedUsers(ctx, pg, userID, []string{"alice", "bob", "carol", "dave"})
	adminPeople := seedUsers(ctx, pg, adminID, []string{"erin", "frank", "grace", "helen"})
	rows := buildRecords(userID, adminID, userPeople, adminPeople)
	if err := pg.InsertUsage(ctx, rows); err != nil {
		fatal(err)
	}
	_, err = pg.Pool().Exec(ctx, `
		UPDATE sessions s SET
			first_seen_at = COALESCE((
				SELECT MIN(created_at) FROM usage_records u
				WHERE u.user_id = s.user_id AND u.session_id = s.external_session_id
			), s.first_seen_at),
			last_seen_at = COALESCE((
				SELECT MAX(created_at) FROM usage_records u
				WHERE u.user_id = s.user_id AND u.session_id = s.external_session_id
			), s.last_seen_at)
	`)
	if err != nil {
		fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(*envPath), 0o755); err != nil {
		fatal(err)
	}
	body := fmt.Sprintf("USER_KEY=%s\nADMIN_KEY=%s\n", userKey, adminKey)
	if err := os.WriteFile(*envPath, []byte(body), 0o600); err != nil {
		fatal(err)
	}
	fmt.Printf("admin  http://127.0.0.1:8080   admin / admin123\n")
	fmt.Printf("user   %s\n", userKey)
	fmt.Printf("admin  %s\n", adminKey)
	fmt.Printf("wrote  %s  (%d usage records)\n", *envPath, len(rows))
}

func makeKey(ctx context.Context, pg *store.PG, userID int64, name string) (string, error) {
	plain, prefix, hash, err := auth.NewKey()
	if err != nil {
		return "", err
	}
	if _, err := pg.InsertToken(ctx, userID, name, prefix, hash); err != nil {
		return "", err
	}
	return plain, nil
}

type person struct {
	id       int64
	ext      string
	sessions []string
}

func seedUsers(ctx context.Context, pg *store.PG, userID int64, names []string) []person {
	var out []person
	for _, name := range names {
		id, err := pg.UpsertEndUser(ctx, userID, name)
		if err != nil {
			fatal(err)
		}
		var sessions []string
		for _, n := range []string{"s1", "s2"} {
			sid := fmt.Sprintf("%s-%s", name, n)
			if err := pg.UpsertSession(ctx, userID, &id, sid); err != nil {
				fatal(err)
			}
			sessions = append(sessions, sid)
		}
		out = append(out, person{id: id, ext: name, sessions: sessions})
	}
	return out
}

func reset(ctx context.Context, pg *store.PG) error {
	stmts := []string{
		`DELETE FROM usage_records WHERE request_id LIKE 'demo-%'`,
		`DELETE FROM sessions WHERE user_id IN (SELECT id FROM admin_users WHERE username IN ('admin', 'user'))`,
		`DELETE FROM end_users WHERE user_id IN (SELECT id FROM admin_users WHERE username IN ('admin', 'user'))`,
		`DELETE FROM tokens WHERE user_id IN (SELECT id FROM admin_users WHERE username IN ('admin', 'user'))`,
		`UPDATE routing_policies SET default_model_id = NULL
		 WHERE default_model_id IN (
		   SELECT id FROM models
		   WHERE alias IN ('eva-chat', 'eva-pro', 'eva-legacy', 'mega-sonnet', 'eva-failover')
		      OR provider_id IN (SELECT id FROM providers WHERE name IN ('mock-openai', 'mock-openai-backup', 'mock-anthropic'))
		 )`,
		`DELETE FROM models
		 WHERE alias IN ('eva-chat', 'eva-pro', 'eva-legacy', 'mega-sonnet', 'eva-failover')
		    OR provider_id IN (SELECT id FROM providers WHERE name IN ('mock-openai', 'mock-openai-backup', 'mock-anthropic'))`,
		`DELETE FROM providers WHERE name IN ('mock-openai', 'mock-openai-backup', 'mock-anthropic')`,
	}
	for _, q := range stmts {
		if _, err := pg.Pool().Exec(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

type modelSpec struct {
	alias, provider, upstream string
	inPrice, outPrice         float64
	owner                     string
	protocol                  string
}

func buildRecords(userID, adminID int64, userPeople, adminPeople []person) []usage.Record {
	rng := rand.New(rand.NewSource(20261213))
	catalog := []modelSpec{
		{"eva-chat", "mock-openai", "gpt-4o-mini", 0.15, 0.60, "user", "chat"},
		{"eva-pro", "mock-openai", "gpt-4o", 2.50, 10.00, "user", "responses"},
		{"eva-legacy", "mock-openai-backup", "gpt-3.5-turbo", 0.50, 1.50, "user", "responses"},
		{"eva-failover", "mock-openai-backup", "gpt-4o-mini", 0.15, 0.60, "user", "chat"},
		{"mega-sonnet", "mock-anthropic", "claude-3-5-sonnet", 3.00, 15.00, "admin", "messages"},
	}
	now := time.Now()
	startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	var rows []usage.Record
	for i := 0; i < 420; i++ {
		sp := catalog[i%len(catalog)]
		if i < 24 {
			sp = catalog[3]
		}
		ownerID := userID
		people := userPeople
		if sp.owner == "admin" {
			ownerID = adminID
			people = adminPeople
		}
		who := people[rng.Intn(len(people))]
		rec := usage.Record{
			RequestID:     fmt.Sprintf("demo-%04d", i),
			Protocol:      sp.protocol,
			UserID:        &ownerID,
			EndUserID:     &who.id,
			SessionID:     who.sessions[rng.Intn(len(who.sessions))],
			ModelAlias:    sp.alias,
			Provider:      sp.provider,
			UpstreamModel: sp.upstream,
			IsStream:      rng.Intn(100) < 78,
			Status:        "success",
			HTTPStatus:    200,
			FinishReason:  "stop",
			CreatedAt:     pickTime(rng, now, startOfDay),
		}
		if sp.alias == "eva-failover" {
			rec.RetryCount = 1
			rec.UpstreamRequestID = "mock-chat"
		}
		inTok := int64(80 + rng.Intn(1800))
		outTok := int64(20 + rng.Intn(700))
		if rng.Intn(12) == 0 {
			rec.FinishReason = "length"
		}
		applyOutcome(rng, &rec, inTok, outTok)
		if rec.Status == "success" || (rec.InputTokens != nil && rec.OutputTokens != nil) {
			rec.InputPrice = f64(sp.inPrice)
			rec.OutputPrice = f64(sp.outPrice)
			rec.Cost = usage.Cost(rec.InputTokens, rec.OutputTokens, sp.inPrice, sp.outPrice)
		}
		rec.TotalDurationMs = durationFor(rng, rec)
		rows = append(rows, rec)
	}
	return rows
}

func applyOutcome(rng *rand.Rand, rec *usage.Record, inTok, outTok int64) {
	roll := rng.Intn(100)
	switch {
	case roll < 74:
		rec.InputTokens = &inTok
		rec.OutputTokens = &outTok
		rec.TotalTokens = usage.I64(inTok + outTok)
		gw := int64(40 + rng.Intn(280))
		up := gw - int64(10+rng.Intn(25))
		if up < 8 {
			up = 8
		}
		content := up + int64(4+rng.Intn(40))
		rec.GatewayTTFTMs = &gw
		rec.UpstreamTTFTMs = &up
		rec.UpstreamFirstContent = &content
		if rec.IsStream {
			avg := int64(8 + rng.Intn(30))
			max := avg + int64(rng.Intn(80))
			rec.ChunkGapAvgMs = &avg
			rec.ChunkGapMaxMs = &max
		}
	case roll < 82:
		fail(rec, apierr.UpstreamError, false)
	case roll < 86:
		fail(rec, apierr.UpstreamTimeoutFirstByte, false)
	case roll < 89:
		fail(rec, apierr.UpstreamTimeoutIdle, true)
		gw := int64(50 + rng.Intn(200))
		rec.GatewayTTFTMs = &gw
		rec.UpstreamTTFTMs = &gw
	case roll < 92:
		fail(rec, apierr.UpstreamTimeoutTotal, true)
	case roll < 96:
		fail(rec, apierr.RateLimitExceeded, false)
		rec.Provider = ""
		rec.UpstreamModel = ""
	case roll < 98:
		fail(rec, apierr.ClientDisconnected, true)
		rec.ClientDisconnected = true
		rec.FinishReason = "cancelled"
		rec.InputTokens = &inTok
	default:
		if roll == 98 {
			fail(rec, apierr.ProviderCircuitOpen, false)
		} else {
			fail(rec, apierr.ProtocolNotSupportedForModel, false)
			rec.Provider = ""
			rec.UpstreamModel = ""
		}
	}
}

func fail(rec *usage.Record, code string, keepTiming bool) {
	rec.Status = "error"
	rec.ErrorCode = code
	rec.HTTPStatus = apierr.Status(code)
	rec.FinishReason = ""
	if !keepTiming {
		rec.GatewayTTFTMs = nil
		rec.UpstreamTTFTMs = nil
		rec.UpstreamFirstContent = nil
	}
}

func durationFor(rng *rand.Rand, rec usage.Record) int64 {
	switch rec.ErrorCode {
	case apierr.UpstreamTimeoutFirstByte:
		return 30000 + int64(rng.Intn(500))
	case apierr.UpstreamTimeoutIdle:
		return 60000 + int64(rng.Intn(2000))
	case apierr.UpstreamTimeoutTotal:
		return 300000
	case apierr.ClientDisconnected:
		return int64(200 + rng.Intn(4000))
	case "":
		base := int64(120)
		if rec.GatewayTTFTMs != nil {
			base = *rec.GatewayTTFTMs
		}
		return base + int64(80+rng.Intn(2500))
	default:
		return int64(5 + rng.Intn(80))
	}
}

func pickTime(rng *rand.Rand, now, startOfDay time.Time) time.Time {
	if rng.Intn(100) < 58 {
		span := now.Sub(startOfDay)
		if span < time.Second {
			span = time.Second
		}
		return startOfDay.Add(time.Duration(rng.Int63n(int64(span))))
	}
	days := 1 + rng.Intn(6)
	return startOfDay.Add(-time.Duration(days)*24*time.Hour + time.Duration(rng.Intn(20))*time.Hour + time.Duration(rng.Intn(3600))*time.Second)
}

func f64(v float64) *float64 { return &v }

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
