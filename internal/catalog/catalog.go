// Package catalog 保存主流厂商的公开模型价格，作为上游没有返回报价时的参考成本。
// 价格来自厂商公开定价页，更新日期见 prices.json 的 updated_at，不是实时价格。
package catalog

import (
	_ "embed"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
)

//go:embed prices.json
var raw []byte

// 计费单位。文本模型按每百万 token，语音模型按音频小时或每万字符。
const (
	UnitTokens = "per_million_tokens"
	UnitHour   = "per_hour"
	UnitChars  = "per_10k_characters"
)

type ModelPrice struct {
	Model       string   `json:"model"`
	Unit        string   `json:"unit,omitempty"`
	Input       float64  `json:"input"`
	CachedInput *float64 `json:"cached_input,omitempty"`
	Output      float64  `json:"output"`
	Note        string   `json:"note,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
}

type Vendor struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Host     string       `json:"host"`
	Currency string       `json:"currency"`
	Unit     string       `json:"unit"`
	Source   string       `json:"source"`
	Note     string       `json:"note,omitempty"`
	Models   []ModelPrice `json:"models"`
}

type Catalog struct {
	UpdatedAt string   `json:"updated_at"`
	Vendors   []Vendor `json:"vendors"`
}

// PriceMatch 是某个上游模型在目录里命中的价格。
type PriceMatch struct {
	VendorID   string `json:"vendor_id"`
	VendorName string `json:"vendor_name"`
	Currency   string `json:"currency"`
	Source     string `json:"source"`
	ModelPrice
}

var (
	loadOnce sync.Once
	loaded   *Catalog
	loadErr  error
)

func Load() (*Catalog, error) {
	loadOnce.Do(func() {
		var c Catalog
		if err := json.Unmarshal(raw, &c); err != nil {
			loadErr = err
			return
		}
		loaded = &c
	})
	return loaded, loadErr
}

// normalize 把模型名统一成小写，并用连字符替代点号，便于忽略版本分隔符的差异。
func normalize(model string) string {
	return strings.ToLower(strings.TrimSpace(strings.ReplaceAll(model, ".", "-")))
}

// Free 表示厂商当前不收费，例如限时免费。
func (m *PriceMatch) Free() bool {
	return m.Input == 0 && m.Output == 0
}

// Match 按上游模型名查找参考价。精确匹配优先，其次允许带日期或版本后缀，
// 例如 doubao-seed-2.1-pro-260115 命中 doubao-seed-2.1-pro。
func Match(model string) *PriceMatch {
	return match(model, nil)
}

// MatchFor 按上游模型名和供应商地址查找参考价。地址能对应到某家厂商时只在这家厂商里找，
// 因为同一个模型名在不同厂商的价格不同。
func MatchFor(model, baseURL string) *PriceMatch {
	c, err := Load()
	if err != nil {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return match(model, nil)
	}
	var vendors []Vendor
	for _, v := range c.Vendors {
		if strings.EqualFold(v.Host, u.Hostname()) {
			vendors = append(vendors, v)
		}
	}
	if len(vendors) == 0 {
		return match(model, nil)
	}
	return match(model, vendors)
}

func match(model string, vendors []Vendor) *PriceMatch {
	c, err := Load()
	if err != nil {
		return nil
	}
	if vendors == nil {
		vendors = c.Vendors
	}
	name := normalize(model)
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if name == "" {
		return nil
	}
	var best *PriceMatch
	for _, vendor := range vendors {
		for _, price := range vendor.Models {
			for _, key := range append([]string{price.Model}, price.Aliases...) {
				k := normalize(key)
				if name != k && !strings.HasPrefix(name, k+"-") {
					continue
				}
				if best == nil || len(k) > len(best.Model) {
					if price.Unit == "" {
						price.Unit = vendor.Unit
					}
					best = &PriceMatch{VendorID: vendor.ID, VendorName: vendor.Name, Currency: vendor.Currency, Source: vendor.Source, ModelPrice: price}
				}
			}
		}
	}
	return best
}
