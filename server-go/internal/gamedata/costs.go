package gamedata

// Upgrades 是"抽卡升级"的花费表：每件物品每级消耗多少卡与金币。
type Upgrades struct {
	Notes string                  `json:"_说明"`
	Items map[string]*UpgradeItem `json:"items"`
}

type UpgradeItem struct {
	Name   string         `json:"name"`
	Rarity int            `json:"rarity"`
	Type   int            `json:"type"`
	Levels []UpgradeLevel `json:"levels"`
}

type UpgradeLevel struct {
	Cards int `json:"cards"`
	Coins int `json:"coins"`
}

// LevelCost 返回升到 level 级的花费；越界返回零值（调用方按免费处理）。
func (u *UpgradeItem) LevelCost(level int) UpgradeLevel {
	if level < 0 || level >= len(u.Levels) {
		return UpgradeLevel{}
	}
	return u.Levels[level]
}

// Traps 是陷阱建造价（钢材），按等级统一。
type Traps struct {
	Notes string               `json:"_说明"`
	Traps map[string]*TrapCost `json:"traps"`
}

type TrapCost struct {
	Name  string `json:"name"`
	Metal int    `json:"metal"`
}

// MetalCost 返回某陷阱的建造成本；未知陷阱返回 0，由调用方决定是否用默认值。
func (t *Traps) MetalCost(guid string) int {
	if t == nil {
		return 0
	}
	if c, ok := t.Traps[guid]; ok {
		return c.Metal
	}
	return 0
}

// Consumables 是消耗品的购买/补充价格，按物品等级取下标。
type Consumables struct {
	Notes       []string               `json:"_说明"`
	Consumables map[string]*Consumable `json:"consumables"`
}

type Consumable struct {
	Name  string `json:"name"`
	Coins []int  `json:"coins"`
	Gems  []int  `json:"gems"`
}

// Price 返回某等级的金币/宝石价格；越界按最后一档。
func (c *Consumable) Price(level int) (coins, gems int) {
	if len(c.Coins) == 0 && len(c.Gems) == 0 {
		return 0, 0
	}
	if level < 0 {
		level = 0
	}
	if level >= len(c.Coins) {
		level = len(c.Coins) - 1
	}
	if level < len(c.Coins) {
		coins = c.Coins[level]
	}
	if level < len(c.Gems) {
		gems = c.Gems[level]
	}
	return coins, gems
}
