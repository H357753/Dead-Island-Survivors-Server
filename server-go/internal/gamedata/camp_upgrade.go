package gamedata

// CampUpgrades 是营地设施升级（客户端叫 boost）的时长与上限表。
//
// 真值来自客户端 MetaGameGlobalConfig（gamedata/build/gamedesign）：
//
//	MaxBoostLevel        = 2
//	BoostUpgradeConfigs  = [{Rarity 0, 30min}, {1, 60min}, {2, 120min}, {3, 240min}]
//
// 为什么服务端必须有这张表：升级不是"点一下立刻生效"。
// 客户端 BaseGameItem.IsUpgrading => RunningJob != null && StartUpgradeTime.HasValue，
// 完成时刻 = StartUpgradeTime + RunningJob.GetConfig(this).CalculateFinishTime(this)，
// 而 CalculateFinishTime 对可 boost 的营地物品取 BoostUpgradeConfigs[Rarity]。
//
// 服务端曾把 runningJob 恒置 nil，于是客户端认为根本没有升级任务，
// 表现为「升级不需要时间，直接就好了」。
type CampUpgrades struct {
	Notes              []string            `json:"_说明"`
	MaxBoostLevel      int                 `json:"maxBoostLevel"`
	BoostLevelFactor   float64             `json:"boostLevelFactor"`
	BoostUpgradeConfig []BoostUpgradeEntry `json:"boostUpgradeConfigs"`
	// ItemRarities 是陷阱/设施的稀有度（configId → rarity），
	// 升级时长按它查 BoostUpgradeConfig。来自 item_catalog.json 的「陷阱与设施」。
	ItemRarities map[string]int `json:"itemRarities"`
}

// BoostUpgradeEntry 是某一稀有度的升级时长。
type BoostUpgradeEntry struct {
	Rarity              int     `json:"rarity"`
	FinishTimeInMinutes float64 `json:"finishTimeInMinutes"`
}

// FinishMinutes 返回某稀有度升级所需的分钟数。
//
// 找不到该稀有度时返回 0（表示"没有配置"），调用方应据此决定是否拒绝升级，
// 而不是当成"立即完成"——那正是要修的 bug。
func (c *CampUpgrades) FinishMinutes(rarity int) float64 {
	if c == nil {
		return 0
	}
	for i := range c.BoostUpgradeConfig {
		if c.BoostUpgradeConfig[i].Rarity == rarity {
			return c.BoostUpgradeConfig[i].FinishTimeInMinutes
		}
	}
	return 0
}

// MaxLevel 返回 boost 等级上限（客户端 IsMaxLevel => BoostLevel >= MaxLevel）。
func (c *CampUpgrades) MaxLevel() int {
	if c == nil || c.MaxBoostLevel <= 0 {
		return 2 // 原版默认值
	}
	return c.MaxBoostLevel
}

// RarityOf 返回物品的稀有度，查不到按 0（普通）处理。
func (c *CampUpgrades) RarityOf(configID string) int {
	if c == nil {
		return 0
	}
	return c.ItemRarities[configID]
}
