package gamedata

// Island 是一座岛的静态定义，来自原版资产的 IslandConfig。
//
// 任务链（stages）是嵌套最深的表：每座岛若干阶段，每阶段有营地任务、
// 侧任务、事件任务与营地升级奖励。面板只做字段级读取与展示，
// 不重排任务链——那是 gamedata 生成器的活，手改会被下次生成覆盖。
type Island struct {
	Name                       string         `json:"name"`
	Index                      int            `json:"index"`
	Goal                       int            `json:"goal"`
	StartMetal                 int            `json:"startMetal"`
	Rewards                    IslandRewards  `json:"rewards"`
	CampLocation               string         `json:"campLocation"`
	AllCamps                   []string       `json:"allCamps"`
	SideLocations              []SideLocation `json:"sideLocations"`
	SpawnLocations             []string       `json:"spawnLocations"`
	CampSpawns                 []string       `json:"campSpawns"`
	EventLocation              string         `json:"eventLocation"`
	EventStaysHours            int            `json:"eventStaysHours"`
	EventSpawnAfterHours       int            `json:"eventSpawnAfterHours"`
	SideMissionHordeSpawnCount int            `json:"sideMissionHordeSpawnCount"`
	SideMissionExpiresMinutes  float64        `json:"sideMissionExpiresMinutes"`

	// 侧任务清掉后该地点重新可刷的间隔（分钟），原版 SideMissionRespawnTimeInMinutes，全岛 240。
	// 刷新逻辑在 horde.go 的 sideMissionRespawnDelay 里按 map 读；这里建模是为了让表往返不丢字段。
	SideMissionRespawnMinutes float64 `json:"sideMissionRespawnMinutes"`

	Stages                       []Stage `json:"stages"`
	CampHordeSpawnCount          int     `json:"campHordeSpawnCount"`
	CampHordeMaximumCount        int     `json:"campHordeMaximumCount"`
	SideMissionHordeMaximumCount int     `json:"sideMissionHordeMaximumCount"`

	// TutorialStages 是教程岛（Island_GameEntry）H01–H07 七场战斗的通关奖励。
	//
	// 只有教程岛使用；普通岛为空。把它放进数据表而不是 Go 常量，是为了让面板
	// 「配置表 · 岛屿」页能逐关改数值——教程岛的奖励原先硬编码在
	// game/tutorial_horde.go 的 tutorialHordeMetals 与 battle.go 的
	// tutorialFixedRewards 里，两份必须手工保持一致，面板也能无从下手。
	//
	// 数组下标 i 对应 H0(i+1)；每项的 rewards 就是该关的 FixedReward 视图
	// （资源填 amount、物品填 numCards，与 campLevelRewards 同一形状）。
	TutorialStages []TutorialStage `json:"tutorialStages"`
}

// TutorialStage 是教程岛一场战斗的通关奖励。
//
// 与 Stage 分开建模而不是复用 Stage：教程关没有 survivorsNeeded / camps / sides
// 这些概念，硬塞进 Stage 会让「第几阶段」与「第几场」两套语义混在一个结构里。
type TutorialStage struct {
	// Horde 是该场的客户端 objectId（H01 是 horde-a79b32a4，其余 horde-h02…horde-h07），
	// 也是对 attackHorde 的路径参数。
	Horde string `json:"horde"`
	// Name 是面板展示名（H01_Combat 之类），只用于界面，不参与逻辑。
	Name string `json:"name"`
	// MissionConfigID 是 IslandMissionConfig._ConfigId，客户端据此匹配教程步骤。
	MissionConfigID string `json:"missionConfigId"`
	// RoadPos 是该场尸群在路上位置的比例（0 = 出生点，1 = 营地），
	// 对应场景里 IslandTutorialManager.TutorialSteps[].HordeRoadPosition。
	RoadPos float64 `json:"roadPos"`
	// HordeLevel 是模型档位（1~3 普通/精英，4 = Boss）；原版资产里 H01–H04 写 0，
	// 服务端必须映射成 1（客户端遇 0 报 Unexpected HordeLevel! 且不出模型）。
	HordeLevel int `json:"hordeLevel"`
	// MutationType 是弹窗难度文字的依据（0 Easy / 1、2 Normal / 3 VeryHard），
	// 与 HordeLevel（模型）和奖励档位都无关。
	MutationType int `json:"mutationType"`
	// Seed 是固定外观种子，保证重启后同一场尸群长得一样。
	Seed    int          `json:"seed"`
	Rewards []ItemAmount `json:"rewards"`
}

// IslandRewards 按任务类型分组的奖励表。
// 键是 CampMission / ReactivateMission / LootMission / SurvivorMission /
// OnslaughtMission / BossKill，值是每种物品的四档数量。
type IslandRewards map[string][]Reward

type Reward struct {
	Item   string `json:"item"`
	GUID   string `json:"guid"`
	Level  int    `json:"level"` // 物品等级，0 表示不指定（箱子按岛索引定档）
	Easy   int    `json:"easy"`
	Medium int    `json:"medium"`
	Hard   int    `json:"hard"`
	Boss   int    `json:"boss"`
}

type SideLocation struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Scene string `json:"scene"`
}

// Stage 是一座岛的一个阶段（关卡）。
type Stage struct {
	ZombieLevel      int          `json:"zombieLevel"`
	SurvivorsNeeded  int          `json:"survivorsNeeded"`
	MetalGoal        int          `json:"metalGoal"`
	TrapLimit        int          `json:"trapLimit"`
	Camps            []Camp       `json:"camps"`
	Sides            []Side       `json:"sides"`
	Events           []Event      `json:"events"`
	CampLevelRewards []ItemAmount `json:"campLevelRewards"`
	HordeNormalGuid  string       `json:"hordeNormalGuid"`
	HordeNormalLevel int          `json:"hordeNormalLevel"`
}

// Camp 是营地任务链上的一环：Easy < Hard < Boss 由 tier 区分。
type Camp struct {
	Key            string    `json:"key"`
	Step           int       `json:"step"`
	Tier           int       `json:"tier"`
	GUID           string    `json:"guid"`
	Name           string    `json:"name"`
	HordeLevel     int       `json:"hordeLevel"`
	HordeSpeed     int       `json:"hordeSpeed"`
	BossConfigGuid string    `json:"bossConfigGuid"`
	Scene          string    `json:"scene"`
	Variants       []Variant `json:"variants"`
	Weight         int       `json:"weight"`
	TestSeed       int       `json:"testSeed"`
	BoxReward      bool      `json:"boxReward"` // 胜利时额外给一个基础箱（原版 ShouldRewardBox）
}

// Variant 是营地尸群的组成变体（丧尸类型与强度）。
type Variant struct {
	GUID       string `json:"guid"`
	Name       string `json:"name"`
	Suffix     string `json:"suffix"`
	ZombieType string `json:"zombieType"`
	HordeLevel int    `json:"hordeLevel"`
	HordeSpeed int    `json:"hordeSpeed"`
	Scene      string `json:"scene"`
}

// Side 是侧任务：mode 区分重启(1)/救援(3)/战利品(4)/猛烈突袭(2)。
type Side struct {
	GUID       string `json:"guid"`
	Name       string `json:"name"`
	Mode       int    `json:"mode"`
	Tier       int    `json:"tier"`
	Scene      string `json:"scene"`
	LocMatch   string `json:"locMatch"`
	LocationID string `json:"locationId"`
}

// Event 是限时事件任务。
type Event struct {
	GUID      string `json:"guid"`
	Name      string `json:"name"`
	Mode      int    `json:"mode"`
	Scene     string `json:"scene"`
	BoxReward bool   `json:"boxReward"` // 胜利时额外给一个基础箱（原版 ShouldRewardBox）
}

// ItemAmount 是"物品 + 数量 + 卡数"的通用奖励项。
type ItemAmount struct {
	Item     string `json:"item"`
	GUID     string `json:"guid"`
	Amount   int    `json:"amount"`
	NumCards int    `json:"numCards"`
}

// StageFor 返回指定阶段；越界返回 nil。
func (i *Island) StageFor(index int) *Stage {
	if index < 0 || index >= len(i.Stages) {
		return nil
	}
	return &i.Stages[index]
}

// RewardFor 返回某类任务在指定档位的奖励数量。
// tier: 0=Easy 1=Medium 2=Hard 3=Boss。
func (i *Island) RewardFor(kind string, tier int, itemGUID string) int {
	for _, r := range i.Rewards[kind] {
		if r.GUID != itemGUID {
			continue
		}
		switch tier {
		case 0:
			return r.Easy
		case 1:
			return r.Medium
		case 2:
			return r.Hard
		case 3:
			return r.Boss
		}
	}
	return 0
}
