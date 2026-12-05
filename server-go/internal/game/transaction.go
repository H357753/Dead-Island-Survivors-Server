// 本文件负责“物品变化”事务响应的拼装，供商店/营地/宝箱复用。
package game

// itemReward 组装客户端统一使用的“物品奖励/变化”外壳。
//
// 空值一律输出空数组（不能是 null）：客户端把 null 当成缺失字段，
// 会让背包/货币 UI 停留在旧状态。此处集中处理，调用方无需每次写 []any{}。
func (s *Store) itemReward(rewards, changed, removed []any) map[string]any {
	if rewards == nil {
		rewards = []any{}
	}
	if changed == nil {
		changed = []any{}
	}
	if removed == nil {
		removed = []any{}
	}
	return map[string]any{
		"rewardItems":  rewards,
		"changedItems": changed,
		"removedItems": removed,
		"worker":       map[string]any{"workers": s.workerList()},
		"counter": map[string]any{"countersAsList": []any{
			map[string]any{"type": "ZOMBIES_KILLED", "value": num(s.save("bonus_box.json")["kills"])},
		}},
		"playerProfileVersion": 7,
	}
}

// changedTransaction 构造“物品变化”事务响应（changedItems + 工人 + 击杀计数）。
func (s *Store) changedTransaction(guids ...string) map[string]any {
	inv := s.profileInventory()
	changed := []any{}
	for _, g := range guids {
		if it := inv.itemMap(g); it != nil {
			changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.InventoryItem, Assembly-CSharp", "level": it["level"], "boostLevel": it["boostLevel"], "configId": it["configId"], "itemId": it["itemId"], "amount": it["amount"], "cardsAmount": it["cardsAmount"]})
		}
	}
	return s.itemReward(nil, changed, []any{})
}

// EmptyTransaction 返回空的事务响应外壳（无物品变化）。
func (s *Store) EmptyTransaction() map[string]any {
	return s.itemReward(nil, nil, nil)
}

// CampRewardResponse 返回“领取营地奖励”的响应（档案 + 空奖励）。
func (s *Store) CampRewardResponse() map[string]any {
	return map[string]any{"playerProfileResponse": s.Profile(), "itemRewardResponse": s.itemReward(nil, nil, nil)}
}
