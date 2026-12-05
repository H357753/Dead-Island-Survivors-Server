// 本文件负责商店：每日次数、购买记录、消耗品与礼包购买。
//
// 商品口径（卡牌/单箱/原值与限购判据）在 shop_item.go 构造时算一次，
// 这里只编排"校验 → 扣费 → 发放 → 记账 → 提交"四步。
package game

import "di7d/server/internal/gamedata"

// PurchaseConsumable 购买消耗品；instant 为 true 时用宝石立即完成。
func (s *Store) PurchaseConsumable(configID string, change int, instant bool) map[string]any {
	inv := s.profileInventory()
	it := inv.itemMap(configID)
	var def *gamedata.Consumable
	if s.Data.Consumables != nil {
		def = s.Data.Consumables.Consumables[configID]
	}
	if it == nil || def == nil {
		return map[string]any{"error": "unknown"}
	}
	if change < 1 {
		change = 1
	}
	unitCoins, unitGems := def.Price(num(it["level"]))
	cost := unitCoins * change
	gemCost := unitGems * change

	bank := s.save("shop_bank.json")
	if instant {
		if inv.balance(GemsGUID) < gemCost {
			return shopErrorResponse(errShopAffordable)
		}
		bank["gems"] = num(bank["gems"]) - gemCost
	} else {
		if inv.balance(CoinGUID) < cost {
			return shopErrorResponse(errShopAffordable)
		}
		bank["coins"] = num(bank["coins"]) - cost
	}
	cur := bankItem(bank, configID)
	cur["amount"] = num(cur["amount"]) + change
	_ = s.writeSave("shop_bank.json", bank)
	return map[string]any{"itemTransactionResponse": s.changedTransaction(configID, CoinGUID, GemsGUID), "playerProfileResponse": s.Profile()}
}

// ConsumeItem 从银行背包扣除指定物品（数量不低于 0）。
func (s *Store) ConsumeItem(configID string, amount int) map[string]any {
	if amount < 1 {
		amount = 1
	}
	bank := s.save("shop_bank.json")
	cur := bankItem(bank, configID)
	cur["amount"] = max(0, num(cur["amount"])-amount)
	_ = s.writeSave("shop_bank.json", bank)
	return map[string]any{"itemTransactionResponse": s.changedTransaction(configID), "playerProfileResponse": s.Profile()}
}

// shopDaily 读取当日商店计数（纯读）。
// 跨营业日的清零由 DailyTick 负责，这里不再写盘。
func (s *Store) shopDaily() map[string]any {
	return s.save("shop_daily.json")
}

// saveShopDaily 写入当日商店计数。
func (s *Store) saveShopDaily(d map[string]any) {
	_ = s.writeSave("shop_daily.json", d)
}

// shopPurchases 读取商店购买记录。
func (s *Store) shopPurchases() map[string]any {
	return s.save("shop_purchases.json")
}

// saveShopPurchases 写入商店购买记录。
func (s *Store) saveShopPurchases(p map[string]any) {
	_ = s.writeSave("shop_purchases.json", p)
}

// PurchaseBundle 处理礼包购买：校验 → 扣费 → 发放 → 记录购买。
func (s *Store) PurchaseBundle(product string) map[string]any {
	it := s.findShopItem(product)
	if it == nil {
		return map[string]any{"itemRewardResponse": s.itemReward([]any{}, []any{}, []any{}), "playerProfileResponse": s.Profile()}
	}
	// 购买依赖当日卡牌/免费箱记录；先确保跨日已重置。
	s.DailyTick()
	daily := s.shopDaily()
	purchases := s.shopPurchases()

	// 一、校验：今日已领过，或超过限购次数。
	if err := it.checkDaily(daily); err != nil {
		return shopErrorResponse(err)
	}
	if err := it.checkPurchaseLimit(purchases); err != nil {
		return shopErrorResponse(err)
	}

	// 二、扣费。背包快照取在扣费之前：卡牌费用按购买前余额判断。
	tx := s.newShopTx()
	if err := it.charge(tx); err != nil {
		return shopErrorResponse(err)
	}

	// 三、发放。任一步失败都不落盘，避免半笔交易。
	if err := it.grant(tx); err != nil {
		return shopErrorResponse(err)
	}

	// 四、记录购买与每日次数，然后一次性提交。
	s.recordPurchase(it, daily, purchases)
	tx.commit()
	return map[string]any{"itemRewardResponse": s.itemReward(tx.rewards, []any{}, []any{}), "playerProfileResponse": s.Profile()}
}

// recordPurchase 记限购与当日次数；没有对应账本时不写盘，避免无谓的 SAVE 日志。
func (s *Store) recordPurchase(it *shopItem, daily, purchases map[string]any) {
	if it.def.PurchaseLimit > 0 {
		purchases[it.def.GUID] = num(purchases[it.def.GUID]) + 1
		s.saveShopPurchases(purchases)
	}
	if it.cardID != "" {
		cards := obj(daily["cards"])
		cards[it.cardID] = 1
		daily["cards"] = cards
	}
	if it.dayLimited {
		free := obj(daily["freeBoxes"])
		free[it.def.GUID] = 1
		daily["freeBoxes"] = free
	}
	if it.cardID != "" || it.dayLimited {
		s.saveShopDaily(daily)
	}
}
