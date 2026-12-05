package gamedata

// CardUnlocks 是每张卡牌首次解锁的岛屿索引（0-based，0=教程岛）。
//
// 开箱时只放行"解锁岛序 <= 箱子所在岛序"的卡牌，所以这张表决定
// 每个档位能开出什么，改错会直接污染卡池。
type CardUnlocks struct {
	Notes []string       `json:"_说明"`
	Cards map[string]int `json:"cards"`
}

// Unlocked 判断某张卡在某座岛是否已解锁。
func (c *CardUnlocks) Unlocked(cardGUID string, islandIndex int) bool {
	if c == nil {
		return false
	}
	idx, ok := c.Cards[cardGUID]
	return ok && idx <= islandIndex
}

// MaxIndex 返回表里的最高解锁岛序；空表返回 -1。
func (c *CardUnlocks) MaxIndex() int {
	max := -1
	for _, v := range c.Cards {
		if v > max {
			max = v
		}
	}
	return max
}

// Achievement 是一条成就定义：tracker 决定进度来源，tiers 逐级发放。
type Achievement struct {
	ConfigID string            `json:"configId"`
	Name     string            `json:"name"`
	Tracker  string            `json:"tracker"`
	Tiers    []AchievementTier `json:"tiers"`
}

type AchievementTier struct {
	Threshold int                 `json:"threshold"`
	Value     int                 `json:"value"`
	Rewards   []AchievementReward `json:"rewards"`
}

type AchievementReward struct {
	ConfigID string `json:"configId"`
	ItemName string `json:"itemName"`
	Amount   int    `json:"amount"`
	NumCards int    `json:"numCards"`
}
