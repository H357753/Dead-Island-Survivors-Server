package gamedata

import "strconv"

// Config 对应 islands_config.json 的全局平衡参数。
//
// 这些值只影响服务端行为；其中一部分在客户端也有对应资产
// （如 RoadDurationInHours），改了必须同步 gamedata，否则客户端推演的
// 行军位置会和服务端的 ETA 对不上。面板对这些字段要给出显式提示。
type Config struct {
	Notes []string `json:"_说明"`

	RaidHours                            int              `json:"raidHours"`                 // 尸群抵达后的袭击窗口
	RoadHours                            int              `json:"roadHours"`                 // 单段行军时长，必须等于客户端 RoadDurationInHours
	RaidProtectionHours                  int              `json:"raidProtectionHours"`       // 被袭击后的保护时长
	NightRaidStartHour                   int              `json:"nightRaidStartHour"`        // 夜间免袭击起（含）
	NightRaidEndHour                     int              `json:"nightRaidEndHour"`          // 夜间免袭击止（不含）
	RaidFactors                          RaidFactors      `json:"raidFactors"`               // 按尸群等级的掠夺比例
	KillSurvivorPerHordeLevel            map[string]int   `json:"killSurvivorPerHordeLevel"` // 无人防守时按等级杀死的幸存者数
	HordeSpeedMultipliers                SpeedMultipliers `json:"hordeSpeedMultipliers"`     // Slow/Normal/Fast 行军速度倍率
	PollingIntervalInSeconds             int              `json:"pollingIntervalInSeconds"`  // 下发给客户端的轮询间隔
	MaxHordeRewardsPerDay                int              `json:"maxHordeRewardsPerDay"`     // 每日尸群奖励上限，0 或超大表示不限
	MaxIslandEvents                      int              `json:"maxIslandEvents"`           // islands/my 只下发的最新事件条数
	EventLogLimit                        int              `json:"eventLogLimit"`             // 事件账本保留条数
	SpawnOnlyOneMovingHordePerSpawnPoint bool             `json:"spawnOnlyOneMovingHordePerSpawnPoint"`
	HordeIdleInHours                     int              `json:"hordeIdleInHours"`               // 尸群抵达路点后的停留时长
	MutationDurationInHours              int              `json:"mutationDurationInHours"`        // 变异持续时长
	HordeCloseToCampValue                float64          `json:"hordeCloseToCampValue"`          // 判定"逼近营地"的行程进度阈值
	BonusBoxMaxAmount                    int              `json:"bonusBoxMaxAmount"`              // 手提箱所需击杀数
	BonusBoxOpensPerDay                  int              `json:"bonusBoxOpensPerDay"`            // 手提箱每日次数
	BonusBoxTriggerCooldownInHours       int              `json:"bonusBoxTriggerCooldownInHours"` // 手提箱触发冷却
}

type RaidFactors struct {
	Level1 float64 `json:"level1"`
	Level2 float64 `json:"level2"`
	Level3 float64 `json:"level3"`
	Boss   float64 `json:"boss"`
}

type SpeedMultipliers struct {
	Slow   float64 `json:"slow"`
	Normal float64 `json:"normal"`
	Fast   float64 `json:"fast"`
}

// KillSurvivors 返回某个尸群等级杀死的人数。
// 表里没有该等级或值非法时回落到发行版约定：Boss(4) 2 人，其余 1 人。
func (c *Config) KillSurvivors(level int) int {
	if c != nil {
		if n, ok := c.KillSurvivorPerHordeLevel[strconv.Itoa(level)]; ok && n > 0 {
			return n
		}
	}
	if level >= 4 {
		return 2
	}
	return 1
}

// RaidFactor 返回某个尸群等级的掠夺比例；缺省 1。
func (c *Config) RaidFactor(level int) float64 {
	if c == nil {
		return 1
	}
	switch level {
	case 1:
		return c.RaidFactors.Level1
	case 2:
		return c.RaidFactors.Level2
	case 3:
		return c.RaidFactors.Level3
	case 4:
		return c.RaidFactors.Boss
	}
	return 1
}

// SpeedMultiplier 把客户端/资产里的慢中快三档映射成倍率。
func (c *Config) SpeedMultiplier(speed int) float64 {
	if c == nil {
		return 1
	}
	switch speed {
	case 0:
		return c.HordeSpeedMultipliers.Slow
	case 2:
		return c.HordeSpeedMultipliers.Fast
	}
	return c.HordeSpeedMultipliers.Normal
}

// IsNightRaid 判断某个本地小时是否落在夜间免袭击窗口。
// 窗口允许跨零点（如 23 到 8）。
func (c *Config) IsNightRaid(hour int) bool {
	if c == nil {
		return false
	}
	start, end := c.NightRaidStartHour, c.NightRaidEndHour
	if start == end {
		return false
	}
	if start < end {
		return hour >= start && hour < end
	}
	return hour >= start || hour < end
}
