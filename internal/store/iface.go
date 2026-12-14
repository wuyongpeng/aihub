package store

import (
	"context"
	"time"

	"aihub/internal/usage"
)

// GatewayStore 是数据面依赖的存储接口。管理后台直接使用 *PG。
type GatewayStore interface {
	Ping(ctx context.Context) error
	Authenticate(ctx context.Context, keyHash string) (*Principal, error)
	UpsertEndUser(ctx context.Context, userID int64, externalID string) (int64, error)
	UpsertSession(ctx context.Context, userID int64, endUserID *int64, externalSessionID string) error
	ResolveModel(ctx context.Context, alias string) (*ResolvedModel, error)
	EffectiveRouting(ctx context.Context, userID int64) (RoutingDecision, error)
	ListModels(ctx context.Context) ([]PublicModel, error)
	CurrentPrice(ctx context.Context, modelID int64, at time.Time) (Price, bool, error)
	Limits(ctx context.Context, userID int64) (Limits, error)
	Spend(ctx context.Context, userID int64) (today, total float64, err error)
	InsertUsage(ctx context.Context, rows []usage.Record) error
}
