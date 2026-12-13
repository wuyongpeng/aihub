package usage

import "testing"

func TestChargeLeavesCacheOutWhenPriceMissing(t *testing.T) {
	in, out, cached := int64(100), int64(40), int64(30)
	c := ChargeUsage(&in, &out, &cached, nil, nil, Price{Input: 1, Output: 2})
	if c.CachedInputCost != nil || c.Total == nil {
		t.Fatalf("%+v", c)
	}
	want := (100*1 + 40*2) / 1e6
	if *c.Total != want {
		t.Fatalf("total %v", *c.Total)
	}
}

func TestChargeReplacesCachedSliceAndReasoningSlice(t *testing.T) {
	in, out, cached, reasoning := int64(100), int64(40), int64(30), int64(10)
	cachePrice, reasonPrice := 0.1, 8.0
	c := ChargeUsage(&in, &out, &cached, nil, &reasoning, Price{
		Input: 1, Output: 2, CachedInput: &cachePrice, Reasoning: &reasonPrice,
	})
	// 70*1 + 30*0.1 + 30*2 + 10*8
	want := 70*1 + 30*0.1 + 30*2 + 10*8
	want = want / 1e6
	if c.Total == nil || *c.Total != want {
		t.Fatalf("total %v want %v", c.Total, want)
	}
	if c.CachedInputCost == nil || c.ReasoningCost == nil {
		t.Fatalf("%+v", c)
	}
}

func TestChargeUnknownTokensStayNil(t *testing.T) {
	c := ChargeUsage(nil, nil, nil, nil, nil, Price{Input: 1, Output: 2})
	if c.Total != nil {
		t.Fatal(c.Total)
	}
}
