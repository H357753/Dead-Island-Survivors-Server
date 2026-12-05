package gamedata

import "strconv"

// Boxes 是抽卡箱表：箱子定义、按岛的卡池、每岛的可用卡牌。
type Boxes struct {
	Notes       []string               `json:"_说明"`
	Boxes       map[string]*Box        `json:"boxes"`
	Pools       map[string][][2]string `json:"pools"`       // "稀有度:岛序" → [名称, GUID]
	IslandCards map[string][]string    `json:"islandCards"` // 岛序 → 该岛可出的卡牌 GUID
}

// Box 是一个箱子档位族；levels 的下标对应岛屿档位。
type Box struct {
	Name        string     `json:"name"`
	OpenType    int        `json:"openType"`
	HoursToOpen float64    `json:"hoursToOpen"`
	Slots       int        `json:"slots"`
	CardType    int        `json:"cardType"`
	Levels      []BoxLevel `json:"levels"`

	// FixedRewards 是箱子的**固定奖励**（原版 ItemPoolOverwrites），不参与抽卡。
	//
	// 教程箱 GachaBox_GameEntry_H02..H07 全部属于这一类：每开一次固定给这几样，
	// 而不是随机抽。例：H02 固定给 Currency_Gems×5 + Trap_Flamer 卡×1 +
	// ShipPart_DefenseSystem 卡×1——「H02 应得喷火器」就是这条。
	//
	// 全库有 14 个箱子带该字段（教程箱、Starter_Magic、SkipTutorial、
	// Legendary_PendulumOnly 等），其余箱子为空、走 Rarities 抽卡。
	FixedRewards []BoxFixedReward `json:"fixedRewards"`
}

// BoxFixedReward 是箱子的一条固定奖励：资源填 Amount、物品填 NumCards。
type BoxFixedReward struct {
	Item   string `json:"item"`
	GUID   string `json:"guid"`
	Amount int    `json:"amount"`
	Cards  int    `json:"numCards"`
}

// BoxLevel 是某一档的产出配置。
type BoxLevel struct {
	TotalCards int           `json:"totalCards"`
	Rarities   []BoxRarity   `json:"rarities"`
	Resources  []BoxResource `json:"resources"`
	PriceGems  int           `json:"priceGems"`
}

type BoxRarity struct {
	Rarity int     `json:"rarity"`
	Min    int     `json:"min"`
	Max    int     `json:"max"`
	Pct    float64 `json:"pct"`
}

type BoxResource struct {
	Item string `json:"item"`
	GUID string `json:"guid"`
	Min  int    `json:"min"`
	Max  int    `json:"max"`
}

// LevelFor 返回指定档位，越界时夹到最后一档。
//
// 客户端会把 Island_11 的两个变体（11/12）夹到 10，服务端必须用同一规则，
// 否则开箱会少发或越界。
func (b *Box) LevelFor(level int) *BoxLevel {
	if len(b.Levels) == 0 {
		return nil
	}
	if level < 0 {
		level = 0
	}
	if level >= len(b.Levels) {
		level = len(b.Levels) - 1
	}
	return &b.Levels[level]
}

// Pool 返回某稀有度在某座岛的候选卡牌。
func (b *Boxes) Pool(rarity, islandIndex int) [][2]string {
	return b.Pools[strconv.Itoa(rarity)+":"+strconv.Itoa(islandIndex)]
}
