package gamedata

import "math"

// GemCosts 是「花宝石立即完成」的成本曲线表（server/gem_costs.json）。
//
// 真值来自客户端 MonetizationConfig 的三张分段表：
//
//	InstantFinishGemCostsForBoxItems / ...ForInventoryItems / ...ForCampItems
//
// 服务端**必须**自己扣这笔宝石：客户端只在 UI 上显示价格，
// 真正扣费发生在服务端。漏扣的表现是「花宝石立即开箱」白送宝石
// （实测宝石从 5 变 10）。
type GemCosts struct {
	Notes            []string         `json:"_说明"`
	BoxOpen          []GemCostSegment `json:"boxOpen"`
	InventoryUpgrade []GemCostSegment `json:"inventoryUpgrade"`
	CampUpgrade      []GemCostSegment `json:"campUpgrade"`
}

// GemCostSegment 是成本曲线的一段：累计到 ToAmount 个单位，每单位 GemCostPerUnit 颗宝石。
type GemCostSegment struct {
	ToAmount       int     `json:"toAmount"`
	GemCostPerUnit float64 `json:"gemCostPerUnit"`
}

// 三张成本曲线各自的客户端入口（MonetizationConfig）：
//
//	BoxOpen          ← GetCostForMinutesForBoxItems        宝箱立即开启
//	InventoryUpgrade ← GetCostForMinutesForInventoryItems  背包物品升级
//	CampUpgrade      ← GetCostForMinutesForCampItems       营地设施升级
//
// **不能混用**：30 分钟的营地升级在 campUpgrade 上是 30×0.333≈9.99→10 颗，
// 在 boxOpen 上只有 30×0.135≈4.05→5 颗。用错曲线 UI 显示 10、实扣 5。

// CostForBoxMinutes 复刻 GetCostForMinutesForBoxItems（宝箱立即开启）。
func (g *GemCosts) CostForBoxMinutes(minutes int) int {
	if g == nil {
		return 0
	}
	return calculateGemCosts(g.BoxOpen, minutes)
}

// CostForCampMinutes 复刻 GetCostForMinutesForCampItems（营地设施升级）。
func (g *GemCosts) CostForCampMinutes(minutes int) int {
	if g == nil {
		return 0
	}
	return calculateGemCosts(g.CampUpgrade, minutes)
}

// CostForInventoryMinutes 复刻 GetCostForMinutesForInventoryItems（背包物品升级）。
func (g *GemCosts) CostForInventoryMinutes(minutes int) int {
	if g == nil {
		return 0
	}
	return calculateGemCosts(g.InventoryUpgrade, minutes)
}

// calculateGemCosts 是三张表共用的累进算法。
//
//	float sum = 0; int prev = 0;
//	for (seg : curve) {
//	    if (amount <= prev) break;
//	    int upto = min(amount, seg.ToAmount);
//	    sum += (upto - prev) * seg.GemCostPerUnit;
//	    prev = seg.ToAmount;
//	}
//	return max(1, ceil(sum));
//
// 返回值**至少为 1**：原版 Mathf.Max(1, ...)，即使只有几秒也收 1 颗。
func calculateGemCosts(curve []GemCostSegment, amount int) int {
	if len(curve) == 0 || amount <= 0 {
		return 0
	}
	sum := 0.0
	prev := 0
	for i := range curve {
		if amount <= prev {
			break
		}
		upto := amount
		if curve[i].ToAmount < upto {
			upto = curve[i].ToAmount
		}
		if upto > prev {
			sum += float64(upto-prev) * curve[i].GemCostPerUnit
		}
		prev = curve[i].ToAmount
	}
	cost := int(math.Ceil(sum))
	if cost < 1 {
		cost = 1
	}
	return cost
}
