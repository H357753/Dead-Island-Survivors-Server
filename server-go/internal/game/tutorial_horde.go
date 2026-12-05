// 本文件是教程岛的尸群阶段机：按 island_state.stage 下发 H01–H07 中当前该打的一场。
//
// 为什么需要它：教程岛的尸群不走通用引擎（raidHordes/sideMissions 两条路都被
// EnsureRaidHordeCount、processSideMissions 主动跳过），此前没有任何代码在初始化
// 时写入第一股，导致 /islands/my 的 hordes 恒为空数组。而客户端
// IslandTutorialManager.CheckTutorialStep 第一句就是
// HordeCount <= 0 → return -1，于是教程步骤永远匹配不上，新手引导永不启动。
//
// missionConfigId 取自客户端 gamedesign 资产里 IslandMissionConfig 的 _ConfigId
// （见 tools/dump_tutorial_missions.py）；服务端只硬编码过 horde id 与阶段号，
// 缺的正是这张映射。
package game

import (
	"encoding/json"
	"time"
)

// tutorialScene 是教程 7 场战斗共用的场景：资产里 7 个 mission 的 Scene 都是它。
const tutorialScene = "c95d38a3584b7da428ed7d3d7d439b98"

// tutorialRaidHours 是尸群抵达营地后的袭击窗口，与常规岛同口径（48h）。
// 教程里玩家一定会先打完当前这一场，这个窗口实际只影响图标倒计时的显示。
const tutorialRaidHours = 48

// tutorialHordeMetals 是教程岛各档金属奖励的**兜底表**。
//
// 真值现在在 `server/islands.json` 的 `tutorialStages[].rewards`（面板可改）。
// 这张表只在数据缺失时使用（例如老存档工程的 islands.json 还没补 tutorialStages），
// 数值必须与资产 FixedReward 一致。
//
// 曾经这里是唯一来源，导致面板无从下手——教程奖励是硬编码常量，界面上根本改不了。
var tutorialHordeMetals = map[int]int{1: 900, 2: 1000, 3: 1400, 4: 500}

// tutorialMission 是教程一场战斗的配置视图。
type tutorialMission struct {
	horde     string   // 客户端 objectId，也是 attackHorde 的路径参数
	missionID string   // IslandMissionConfig._ConfigId，客户端据此匹配教程步骤
	level     int      // hordeLevel：1~3 普通，4 = Boss（教程不出现）
	mutation  int      // EMutationType：0 Zombie / 1 Mutated / 2 Elite / 3 Boss
	seed      int      // 固定的外观种子，保证重启后同一场尸群长得一样
	rewards   []Reward // 该场通关奖励（来自 islands.json 的 tutorialStages[].rewards）
}

// tutorialMissions 是教程岛的**兜底**配置表。
//
// 真值在 `server/islands.json` 的 `tutorialStages`，用 tutorialMissionsOf() 读取；
// 这张表只在数据缺失时使用。保留它是为了让「islands.json 被误删字段」时
// 教程仍能跑起来，而不是直接空尸群导致客户端退出教程。
//
// 下标即“第几场”（0 基），与 tutorialHordeStage 的阶段号对齐。
var tutorialMissions = []tutorialMission{
	{horde: "horde-a79b32a4", missionID: "422d28e4d13f74b49b2323b43f5875ab", level: 1, mutation: 0, seed: 4101}, // H01_Combat
	{horde: "horde-h02", missionID: "a9877afc6c07d46a7a62fb88fbc335c7", level: 1, mutation: 0, seed: 4102},      // H02_BuildAutoTurret
	{horde: "horde-h03", missionID: "73b6f079dc7686e43a9353ca7bd3aac9", level: 1, mutation: 0, seed: 4103},      // H03_BuildFlamer
	{horde: "horde-h04", missionID: "f151441f79533d244b5a3de167eab9c0", level: 1, mutation: 0, seed: 4104},      // H04_Exploder
	{horde: "horde-h05", missionID: "1896b60a10c184839ae67eb4ba1f7cca", level: 3, mutation: 2, seed: 4105},      // H05_HardHorde
	{horde: "horde-h06", missionID: "c49a1ea3ece8a034eb763a82e027805d", level: 3, mutation: 2, seed: 4106},      // H06_EliteHorde
	{horde: "horde-h07", missionID: "7f4a1cc28885a264cb16856f58640046", level: 3, mutation: 2, seed: 4107},      // H07_Minimap
}

// tutorialMissionsOf 返回当前生效的教程关卡表：优先数据表，缺失时回落硬编码。
//
// 数据表是 `server/islands.json` 的 `tutorialStages`——面板「配置表 · 岛屿」
// 就是改它。raw 是 islands.json 里教程岛那份 map（islandDefs 的条目）。
func tutorialMissionsOf(raw map[string]any) []tutorialMission {
	list := arr(raw["tutorialStages"])
	if len(list) == 0 {
		return tutorialMissions
	}
	out := make([]tutorialMission, 0, len(list))
	for _, v := range list {
		e := obj(v)
		horde := str(e["horde"])
		if horde == "" {
			continue
		}
		m := tutorialMission{
			horde: horde, missionID: str(e["missionConfigId"]),
			level: num(e["hordeLevel"]), mutation: num(e["mutationType"]),
			seed: num(e["seed"]),
		}
		// hordeLevel=0 必须映射成 1：客户端 switch 遇 0 会报
		// Unexpected HordeLevel! 并返回空模型（原版资产 H01–H04 就写 0）。
		if m.level <= 0 {
			m.level = 1
		}
		for _, rv := range arr(e["rewards"]) {
			r := obj(rv)
			guid := str(r["guid"])
			if guid == "" {
				continue
			}
			m.rewards = append(m.rewards, Reward{
				GUID: guid, Amount: num(r["amount"]), Cards: num(r["numCards"]), Level: num(r["level"]),
			})
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		return tutorialMissions
	}
	return out
}

// roadPosValue 把 JSON 里的数值读成 float64（jsonx 只提供整数版 Num）。
//
// roadPos 是 0~1 的小数（H04 是 0.0、其余 0.5），用 num() 会截断成 0，
// 让所有档都变成"在出生点"。
func roadPosValue(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
	}
	return 0
}

// tutorialRoadPosOf 返回某场教程尸群在路上的位置（0=出生点，1=营地）。
//
// 优先读数据表 tutorialStages[].roadPos，缺失时回落 tutorialHordeRoadPos 常量。
func tutorialRoadPosOf(raw map[string]any, horde string) float64 {
	for _, v := range arr(raw["tutorialStages"]) {
		e := obj(v)
		if str(e["horde"]) != horde {
			continue
		}
		if _, ok := e["roadPos"]; ok {
			return roadPosValue(e["roadPos"])
		}
		break
	}
	if pos, ok := tutorialHordeRoadPos[horde]; ok {
		return pos
	}
	return 0.5
}

// tutorialRewardsForHorde 返回某一档教程尸群应显示的奖励（= 该档的 FixedReward）。
//
// 客户端 HordeInfoDialog.InitRewardsUI 直接遍历 horde.Rewards 渲染奖励栏，
// 所以下发时必须把这一档实际会发的东西放进去，否则界面一片空白。
// 数据源与 WinTutorial 的发放表是同一张（tutorialFixedRewards），
// 保证「界面显示 == 打赢到手」。
func tutorialRewardsForHorde(horde string) []Reward {
	next, ok := tutorialHordeStage[horde]
	if !ok {
		return nil
	}
	return tutorialFixedRewards[next-1]
}

// tutorialStageOf 返回 island_state.stage 的当前值（未开始为 0）。
func (s *Store) tutorialStageOf() int {
	return num(s.save("island_state.json")["stage"])
}

// tutorialHordeRoadPos 是每档教程尸群在路上的位置（0 = 出生点，1 = 营地）。
//
// 真值来自客户端场景里的 IslandTutorialManager.TutorialSteps[].HordeRoadPosition
// （在 OBB 的 assets/prefabs_globals 里，不在 gamedesign），11 个步骤实测：
//
//	H03_BuildFlamer  prio2/3 → 0.5
//	H04_Exploder     prio2/3 → 0.0
//	H05_HardHorde    prio1/2/3 → 0.5
//	H06_EliteHorde   prio1   → 0.5
//	H07_Minimap      prio2   → 0.5
//	（S01 侧任务 → 0.0；列表里没有 H01/H02，说明这两档由服务端位置直接决定）
//
// 这个值只有在 `PlayerProfile.CampLevel <= 1` 时才被客户端消费
// （IslandVisual.OverrideHordePositionForTutorial），而 campLevel 现在
// H01–H04 恒为 1，所以 H03/H04 必然走覆盖分支。
//
// 为什么必须自己下发"在途"：覆盖分支会把 horde.ArrivalTime 改写成
// `now + (1-roadPos)*RoadDuration`、并设置 DestinationLocationId = PlayerCamp。
// 若服务端同时说 `locationId == 营地`（= 已抵达），客户端拿到的是自相矛盾的状态：
// 位置按在途插值、目标却是自己脚下 → 尸群浮在半路。修法是把服务端也切成在途，
// 让两边一致：locationId = 出生点，destinationLocationId = 营地，arrivalTime = 未来。
//
// 键为 horde id（与 tutorialMissions 的 horde 字段同口径）；缺省 0.5。
var tutorialHordeRoadPos = map[string]float64{
	"horde-a79b32a4": 0.5, // H01（列表里没有，取其相邻档的常用值）
	"horde-h02":      0.5, // H02 同为建造关
	"horde-h03":      0.5, // H03_BuildFlamer
	"horde-h04":      0.0, // H04_Exploder —— 唯一在出生点的档
	"horde-h05":      0.5, // H05_HardHorde
	"horde-h06":      0.5, // H06_EliteHorde
	"horde-h07":      0.5, // H07_Minimap
}

// tutorialRoadDurationHours 是教程路段的默认时长（小时）。
//
// 客户端算覆盖后的抵达时间用 `MetaGameGlobalConfig.RoadDurationInHours`；
// 服务端只负责给一个"未来"的时间点让尸群处于在途状态，具体插值由客户端按
// 自己的 RoadDuration 重算，所以这里的值只影响服务端自算的 arrivalTime：
// 取原版默认 6 小时，与常规岛一致。
const tutorialRoadDurationHours = 6

// tutorialHordes 组装教程岛当前该打的尸群视图。
//
// 只下发一股：客户端 IslandTutorialManager.NextHorde 直接取 Hordes[0]，
// 多给会让它拿错目标。教程全部 7 场打完后返回空列表，客户端据此收尾。
//
// 铁律：**stage 1–7 任何一档都必须恰好有一股**。曾在 H02/H03（建造关）试过
// 置空，想让客户端先显示建造界面，结果 CheckTutorialStep 拿到 HordeCount<=0
// 直接 return -1，教程整个收尾、玩家被扔回岛屿。尸群是客户端识别"教程第几步"
// 的唯一凭据，缺了就退出教程，比"直接开战"更糟。
func (v *islandView) tutorialHordes() []any {
	if v.current != TutorialIsland {
		return []any{}
	}
	stage := v.s.tutorialStageOf()
	idx := stage - 1
	if idx < 0 {
		idx = 0 // 未开始（stage 0）也要下发第一场，否则客户端无尸群可打
	}
	// 关卡表优先取 islands.json 的 tutorialStages（面板可改），缺失时回落硬编码。
	mList := tutorialMissionsOf(v.def)
	if idx >= len(mList) {
		return []any{} // 7 场打完，教程结束
	}
	m := mList[idx]
	camp := str(v.def["campLocation"])

	// 奖励必须下发：客户端 HordeInfoDialog.InitRewardsUI 直接遍历 horde.Rewards，
	// 空数组时奖励栏一片空白（"僵尸群未显示奖励"）。数据来自该关的 rewards。
	rewardList := rewardViews(m.rewards)

	// 按该档的 roadPos 决定"在途"还是"已抵达"：
	//   pos >= 1 → 已抵达（locationId 即营地，无 destination）
	//   pos <  1 → 在途（locationId = 出生点，destination = 营地，arrival 在未来）
	//
	// 出生点取教程岛第一个 spawnLocation：教程岛的 road 是 出生点→营地，
	// 客户端 OverrideHordePositionForTutorial 只改 Destination/ArrivalTime，
	// 不动 LocationId，所以服务端必须给对起点，否则尸群会从营地出发又走回营地。
	pos := tutorialRoadPosOf(v.def, m.horde)
	spawn := spawnLocationOf(v.def)
	remaining := float64(tutorialRoadDurationHours) * (1 - pos)
	if remaining <= 0 {
		remaining = 0.05 // 贴着营地但不等于 0，避免被算成已抵达
	}
	// 路段剩余时间 → 抵达时刻。起点用 1 秒前，便于客户端插值时已"走了一点"。
	departAt := v.now.Add(-time.Second)
	arriveAt := departAt.Add(time.Duration(remaining * float64(time.Hour)))

	out := map[string]any{
		"objectId": m.horde, "locationId": spawn,
		"playerCampLocationToAttack": camp,
		"destinationLocationId":      camp,
		"missionConfigId":            m.missionID, "hordeSeed": m.seed,
		"hordeHealth": 100, "hordeLevel": m.level, "mutationType": m.mutation,
		"speed": 1, "xp": 10, "rewards": rewardList, "pathToPlayerCamp": []any{},
		"sceneId": tutorialScene, "mutationGuids": []any{},
		"arrivalTime": fmtGMT(arriveAt.UnixMilli()),
		"expiresAt":   fmtGMT(arriveAt.UnixMilli() + tutorialRaidHours*3600000),
	}
	// 与常规岛一致：hordeLevel>=4 才需要 Boss 模块，教程没有 Boss，故不写该键。
	return []any{out}
}

// spawnLocationOf 取岛屿定义的第一个出生点；缺失时回落到 campLocation。
//
// 教程岛 islands.json 里有 spawnLocations[]，第一个就是教程行的起点。
func spawnLocationOf(def map[string]any) string {
	if list := arr(def["spawnLocations"]); len(list) > 0 {
		if id := str(obj(list[0])["id"]); id != "" {
			return id
		}
		if id := str(list[0]); id != "" {
			return id
		}
	}
	return str(def["campLocation"])
}
