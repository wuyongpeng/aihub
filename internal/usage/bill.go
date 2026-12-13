package usage

// Price 是请求开始时锁定的价格版本。指针字段为空表示该版本没有配置对应价格。
type Price struct {
	ID          int64
	Input       float64
	Output      float64
	CachedInput *float64
	CacheWrite  *float64
	Reasoning   *float64
}

// Charge 是一次请求的费用。未参与计费的分项保持 nil。
type Charge struct {
	Total           *float64
	CachedInputCost *float64
	CacheWriteCost  *float64
	ReasoningCost   *float64
}

// ChargeUsage 先按输入价和输出价计算。
// 缓存读取价、推理价只有在价格已配置且上游返回了对应 token 时，才替换输入或输出里的那一段，避免重复计费。
// 缓存写入价在同样条件下额外计入，不从输入里扣减。
func ChargeUsage(inTok, outTok, cached, cacheWrite, reasoning *int64, price Price) Charge {
	var c Charge
	base := Cost(inTok, outTok, price.Input, price.Output)
	if base == nil {
		return c
	}
	total := *base
	if cached != nil && price.CachedInput != nil && inTok != nil && *cached >= 0 && *cached <= *inTok {
		c.CachedInputCost = amount(*cached, *price.CachedInput)
		total += float64(*cached) * (*price.CachedInput - price.Input) / 1_000_000
	}
	if reasoning != nil && price.Reasoning != nil && outTok != nil && *reasoning >= 0 && *reasoning <= *outTok {
		c.ReasoningCost = amount(*reasoning, *price.Reasoning)
		total += float64(*reasoning) * (*price.Reasoning - price.Output) / 1_000_000
	}
	if cacheWrite != nil && price.CacheWrite != nil && *cacheWrite >= 0 {
		c.CacheWriteCost = amount(*cacheWrite, *price.CacheWrite)
		total += *c.CacheWriteCost
	}
	c.Total = &total
	return c
}

func amount(tokens int64, price float64) *float64 {
	v := float64(tokens) * price / 1_000_000
	return &v
}
