package store

// DefaultUSDCNY 是把美元售价换成人民币时使用的默认汇率。
const DefaultUSDCNY = 7.2

func priceInCNY(p Price, currency string) Price {
	if currency != "USD" {
		return p
	}
	p.Input *= DefaultUSDCNY
	p.Output *= DefaultUSDCNY
	p.CachedInput = scalePtr(p.CachedInput)
	p.CacheWrite = scalePtr(p.CacheWrite)
	p.Reasoning = scalePtr(p.Reasoning)
	return p
}

func scalePtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	n := *v * DefaultUSDCNY
	return &n
}

// ScaleUSD 把美元金额换成人民币。已经是人民币或其他币种时原样返回。
func ScaleUSD(amount float64, currency string) (float64, string) {
	if currency == "USD" {
		return amount * DefaultUSDCNY, "CNY"
	}
	return amount, currency
}

func ScaleUSDPtr(amount *float64, currency string) *float64 {
	if amount == nil || currency != "USD" {
		return amount
	}
	n := *amount * DefaultUSDCNY
	return &n
}
