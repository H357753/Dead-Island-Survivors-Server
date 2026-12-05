// 本文件是“限时任务”——事件尸群（EventHorde）的唯一实现。
//
// 原版数据（IslandConfig，见 islands.json）：
//
//	eventLocation          ：固定的事件地点（每岛一个）
//	eventSpawnAfterHours   ：岛屿存在多少小时后刷第一波（Island_2 = 30，Island_1/11 = 72）
//	eventStaysHours        ：刷出后停留多少小时（全岛 24）
//	stages[].camps[]       ：事件 Boss 主形态取 tier=3 的 Boss 档任务（Camp_X.4_Boss）
//	stages[].events[]      ：Boss 任务取不到时的回落（Onslaught）
//
// 客户端契约见 docs/协议与数据/接口协议表.md §5.4：
//
//	islandState.eventHordes[].islandHordeResponse 必须是一个完整的 IslandHorde
//	（缺它 IslandState.ConnectWithConfig 会把整条事件尸群删掉）；
//	倒计时由客户端用 spawnedAt + EventHordeStaysForHours 自己算。
//
// 结算：/eventHordes/{id}/win 发 Boss 档奖励（CampMission boss 列）并清掉本次事件、
// 重新开始计时；/lose 只清事件。/eventHordes/spawn|clear 是客户端的调试菜单入口。
package game

import (
	"log"
	"strconv"
	"time"
)

const (
	// eventHordeKey 是存档里“当前这只事件尸群”的键（没有时表示在等下一波）。
	eventHordeKey = "eventHorde"
	// eventAnchorKey 记录“下一波从什么时候开始等”，单位毫秒。
	eventAnchorKey = "eventAnchorAt"
	// eventSeqKey 用于生成稳定且唯一的 objectId（event-i{岛索引}-{序号}）。
	eventSeqKey = "eventSeq"

	// 数据缺失时的兜底值，取自 IslandConfig 的 C# 字段默认值。
	defaultEventSpawnHours = 72
	defaultEventStayHours  = 24
)

// eventSpawnHours 返回第一波事件尸群的等待时长（小时）。
func eventSpawnHours(def map[string]any) int {
	if v := num(def["eventSpawnAfterHours"]); v > 0 {
		return v
	}
	return defaultEventSpawnHours
}

// eventStayHours 返回事件尸群的停留时长（小时）。
func eventStayHours(def map[string]any) int {
	if v := num(def["eventStaysHours"]); v > 0 {
		return v
	}
	return defaultEventStayHours
}

// eventBossConfig 取当前阶段 Boss 档营地任务的 Boss 模块 guid
// （IslandConfig.BossConfigs 里的一项）。
//
// 客户端 IslandHordeView.PickHordeModel 对 hordeLevel=4 的尸群要求 BossConfig 非空，
// 否则只打一行 "Boss with no valid BossConfig!" 且不生成模型；所以事件尸群
// （Onslaught，按 Boss 处理）必须带上 bossHordeModuleGuid。
//
// 必须挑 tier=3 的任务：数据里有 6 条 Easy/Hard 任务也带 bossConfigGuid
// （那是任务自己的头目模块），拿它们渲染事件 Boss 会挂错模型。
func eventBossConfig(def, stage map[string]any) string {
	for _, v := range arr(stage["camps"]) {
		c := obj(v)
		if num(c["tier"]) == 3 && str(c["bossConfigGuid"]) != "" {
			return str(c["bossConfigGuid"])
		}
	}
	for _, v := range arr(def["stages"]) {
		for _, cv := range arr(obj(v)["camps"]) {
			c := obj(cv)
			if num(c["tier"]) == 3 && str(c["bossConfigGuid"]) != "" {
				return str(c["bossConfigGuid"])
			}
		}
	}
	return ""
}

// eventMission 返回当前阶段事件 Boss 的任务配置。
//
// 原版 IslandSpawnConfig.EventHordeMissions 里 Boss 档任务（Camp_X.4_Boss，带
// TestBossConfig）与 Onslaught 并存，主形态是 Boss 任务：按 CampMission boss 档发奖、
// 敌人由 Boss 任务的 HordeGeneratorSettings 生成。本地 camps 里 tier=3 的条目就是
// Boss 任务，直接取它；取不到（教程岛/老数据）才回落到 events 里的 Onslaught。
func eventMission(stage map[string]any) map[string]any {
	for _, v := range arr(stage["camps"]) {
		c := obj(v)
		if num(c["tier"]) == 3 && str(c["guid"]) != "" {
			return c
		}
	}
	var first map[string]any
	for _, v := range arr(stage["events"]) {
		e := obj(v)
		if str(e["guid"]) == "" {
			continue
		}
		if first == nil {
			first = e
		}
	}
	return first
}

// islandStartMs 用岛上最早的一条事件（通常是 Join）当作“岛屿创建时间”。
// 没有事件账本时返回 0，调用方回落到当前时间。
func islandStartMs(p map[string]any) int64 {
	var oldest int64
	for _, v := range islandEventLog(p) {
		ts := int64(num(obj(v)["timeStamp"]))
		if ts <= 0 {
			continue
		}
		if oldest == 0 || ts < oldest {
			oldest = ts
		}
	}
	return oldest
}

// hasBossRaidHorde 判断岛上是否已有 Boss 档营地尸群。
// 营地 Boss 已关闭（原版 BossHordeSpawnCount = 0，Boss 只来自事件尸群）；
// 保留此判定作防御：老存档若还残留 Boss 营地尸群，事件尸群会等它清掉再刷，
// 避免地图上同时出现两枚首领图标。
func hasBossRaidHorde(p map[string]any) bool {
	for _, h := range raidHordes(p) {
		if h.isBoss() {
			return true
		}
	}
	return false
}

// spawnEventHorde 立即生成一只事件尸群，返回是否真的生成了。
// 只负责写 p，落盘由调用方决定（process 里可能还改了别的字段）。
func (s *Store) spawnEventHorde(def, stage map[string]any, p map[string]any, now time.Time) bool {
	mission := eventMission(stage)
	loc := str(def["eventLocation"])
	if mission == nil || loc == "" {
		return false
	}
	seq := num(p[eventSeqKey]) + 1
	p[eventSeqKey] = seq
	mode := num(mission["mode"])
	var rewards []any
	if num(mission["tier"]) == 3 {
		// Boss 任务：奖励走 CampMission boss 档（传说箱 + 幸存者 + 高额钞票/宝石），
		// 这是原版事件 Boss 的主形态（图1），不再是寒酸的 OnslaughtMission。
		rewards = rewardListJSON(s.campMissionRewards(def, 3))
	} else {
		rewards = rewardListJSON(s.islandMissionRewards(def, mode, 0))
		// 事件任务布尔全开：原版客户端只在「奖励里没有任何箱子」时才补 BasicBox
		// （HordeInfoDialog.InitRewardsUI 的 flag2 判断），所以不能再补，否则两个箱子。
		if missionRewardBox(mission) && !hasBoxReward(s, rewards) {
			rewards = append(rewards, basicBoxReward())
		}
	}
	// Boss 模块优先取任务自带的（Boss 任务的 TestBossConfig）；缺了再按阶段兜底。
	boss := str(mission["bossConfigGuid"])
	if boss == "" {
		boss = eventBossConfig(def, stage)
	}
	// scene 与 Boss 模块在生成时锁定：换阶段后当前阶段的事件任务可能已不是
	// 这一条，渲染时再按阶段去查会把这次事件贴到另一个场景上。
	p[eventHordeKey] = map[string]any{
		"id":           "event-i" + strconv.Itoa(num(def["index"])) + "-" + strconv.Itoa(seq),
		"locationId":   loc,
		"missionGuid":  str(mission["guid"]),
		"mode":         mode,
		"scene":        str(mission["scene"]),
		"bossConfigId": boss,
		"spawnedAt":    now.UnixMilli(),
		"participants": []any{},
		"rewards":      rewards,
	}
	return true
}

// processEventHordes 维护限时任务的生命周期：等待 → 刷出 → 停留到期 → 重新等待。
//
// 计时锚点优先级：存档里的 eventAnchorAt > 岛上最早事件的时间 > 当前时间。
// 用“岛上最早事件”当锚点，旧存档第一次升级时就能按真实存在时长判断是否该刷，
// 不必再等一个完整的 30/72 小时。
func (s *Store) processEventHordes(configID string, def, stage, p map[string]any, now time.Time) {
	if configID == TutorialIsland {
		return
	}
	nowMs := now.UnixMilli()
	changed := false

	anchor := int64(num(p[eventAnchorKey]))
	if anchor <= 0 {
		anchor = islandStartMs(p)
		if anchor <= 0 {
			anchor = nowMs
		}
		p[eventAnchorKey] = anchor
		changed = true
	}

	// 1) 停留到期：清掉事件，并从“现在”重新计时。
	if e := obj(p[eventHordeKey]); len(e) > 0 {
		spawnedAt := int64(num(e["spawnedAt"]))
		stayMs := int64(eventStayHours(def)) * 3600000
		if spawnedAt <= 0 || nowMs >= spawnedAt+stayMs {
			log.Printf("event horde expired island=%s id=%s", configID, str(e["id"]))
			delete(p, eventHordeKey)
			p[eventAnchorKey] = nowMs
			// 本地 anchor 必须一起更新，否则下面的“到点刷出”会用旧锚点
			// 立刻再刷一只，停留期形同虚设。
			anchor = nowMs
			changed = true
		}
	}

	// 2) 到点刷出：每座岛同时只有一只。
	// 岛上已有 Boss 档营地尸群时先等它结束：事件尸群按 Boss 渲染，
	// 两只首领同时出现会让地图上出现两枚首领图标（用户实测）。
	// 锚点不动，所以营地 Boss 一清掉，下一次轮询就会补刷，不会丢事件。
	if len(obj(p[eventHordeKey])) == 0 && !hasBossRaidHorde(p) {
		waitMs := int64(eventSpawnHours(def)) * 3600000
		if nowMs >= anchor+waitMs {
			if s.spawnEventHorde(def, stage, p, now) {
				log.Printf("event horde spawned island=%s id=%s location=%s",
					configID, str(obj(p[eventHordeKey])["id"]), str(def["eventLocation"]))
				changed = true
			}
		}
	}

	if changed {
		s.saveIslandProgress(configID, p)
	}
}

// eventHordes 组装岛状态的 eventHordes 小节。
// 没有活动事件时必须是 []（客户端 EventHordeUiElement 直接取 [0]）。
func (v *islandView) eventHordes() []any {
	out := []any{}
	e := obj(v.p[eventHordeKey])
	if len(e) == 0 {
		return out
	}
	id, loc := str(e["id"]), str(e["locationId"])
	missionID := str(e["missionGuid"])
	spawnedAt := int64(num(e["spawnedAt"]))
	if id == "" || loc == "" || missionID == "" || spawnedAt <= 0 {
		return out
	}
	// scene 优先用实例里锁定的值：老存档没有该字段时才回落到当前阶段的任务。
	scene := str(e["scene"])
	if scene == "" {
		if mission := eventMission(v.stage); mission != nil {
			scene = str(mission["scene"])
		}
	}
	if scene == "" {
		scene = v.raidScene
	}
	rewards := rewardsFromJSON(arr(e["rewards"]))
	if len(rewards) == 0 {
		rewards = v.s.campMissionRewards(v.def, 3)
	}
	participants := arr(e["participants"])
	if participants == nil {
		participants = []any{}
	}
	stayMs := int64(eventStayHours(v.def)) * 3600000
	// 事件尸群按 Boss 处理。客户端 IslandHordeView.PickHordeModel 对 hordeLevel=4
	// 的尸群要求 BossConfig 非空，否则不出模型；拿不到 Boss 模块时降级成精英（3/2），
	// 而不是下发一只“看不见的 Boss”。
	hordeLevel, mutation := 4, 3
	boss := str(e["bossConfigId"])
	if boss == "" {
		boss = eventBossConfig(v.def, v.stage)
	}
	if boss == "" {
		hordeLevel, mutation = 3, 2
	}
	horde := map[string]any{
		"objectId": id, "locationId": loc,
		"missionConfigId": missionID,
		"hordeSeed":       5000 + num(v.def["index"])*97 + int((spawnedAt/60000)%1000),
		"hordeHealth":     100, "hordeLevel": hordeLevel, "mutationType": mutation,
		"speed": 1, "xp": 10,
		"rewards":          rewardViews(rewards),
		"pathToPlayerCamp": []any{},
		"sceneId":          scene,
		"arrivalTime":      fmtGMT(spawnedAt + stayMs),
		// expiresAt 必须下发：客户端 HordeInfoDialog 用 IslandHorde.ExpiresAt 判断
		// “任务是否还在”，字段缺失会反序列化成 DateTime.MinValue，一打开对话框
		// 就弹 HordeInfoDialog_MissionExpired 并自己关掉。事件任务的 GameMode 是
		// Onslaught，IsSideMission 为真，正好走这条判定。
		"expiresAt":     fmtGMT(spawnedAt + stayMs),
		"mutationGuids": []any{},
	}
	if boss != "" {
		horde["bossHordeModuleGuid"] = boss
	}
	return append(out, map[string]any{
		"objectId": id, "locationId": loc,
		"spawnedAt":           fmtGMT(spawnedAt),
		"participants":        participants,
		"islandHordeResponse": horde,
	})
}

// CheatSpawnEventHorde 对应客户端调试菜单的 /eventHordes/spawn：立刻刷一只。
func (s *Store) CheatSpawnEventHorde() map[string]any {
	cfg := s.CurrentIsland()
	def := obj(s.islandDefs()[cfg])
	if len(def) == 0 {
		return s.Island()
	}
	v := s.newIslandView(cfg)
	now := v.now
	if len(obj(v.p[eventHordeKey])) == 0 && s.spawnEventHorde(v.def, v.stage, v.p, now) {
		if num(v.p[eventAnchorKey]) <= 0 {
			v.p[eventAnchorKey] = now.UnixMilli()
		}
		s.saveIslandProgress(cfg, v.p)
	}
	return s.Island()
}

// ClearEventHorde 对应 /eventHordes/clear：清掉当前事件并重新计时。
func (s *Store) ClearEventHorde() map[string]any {
	cfg := s.CurrentIsland()
	s.updateIslandProgress(cfg, func(p map[string]any) bool {
		if len(obj(p[eventHordeKey])) == 0 {
			return false
		}
		delete(p, eventHordeKey)
		p[eventAnchorKey] = s.now().UnixMilli()
		return true
	})
	return s.Island()
}

// WinEventHorde 结算限时任务胜利：发 OnslaughtMission 奖励、清事件、重新计时。
func (s *Store) WinEventHorde(id string, killedZombies int) map[string]any {
	cfg := s.CurrentIsland()
	s.addZombieKills(killedZombies)
	p := s.loadIslandProgress(cfg)
	e := obj(p[eventHordeKey])
	if str(e["id"]) == "" || str(e["id"]) != id {
		// 事件已经结束/被清掉：按“没有奖励”处理，但响应形状不能变。
		return s.battlePayload([]any{})
	}
	def := obj(s.islandDefs()[cfg])
	rewards := rewardsFromJSON(arr(e["rewards"]))
	if len(rewards) == 0 {
		rewards = s.campMissionRewards(def, 3)
	}
	out := s.grantRewards(rewards)
	p["metal"] = num(p["metal"]) + metalInRewards(rewards)
	rescued := survivorsInRewards(rewards)
	if rescued > 0 {
		p["survivors"] = num(p["survivors"]) + rescued
		bumpSurvivorsPeak(p)
	}
	now := s.now()
	loc := str(e["locationId"])
	s.appendIslandEvent(p, map[string]any{
		"id": "evt-" + id + "-battle-win", "type": eventBattle,
		"timeStamp": now.UnixMilli(), "locationId": loc, "hordeId": id,
		"battleResult": 0, "playerProfileId": s.playerID(),
	})
	if rescued > 0 {
		s.appendIslandEvent(p, map[string]any{
			"id": "evt-" + id + "-survivors", "type": eventSurvivorAmountChanged,
			"timeStamp": now.UnixMilli(), "locationId": loc,
			"amountChange": rescued, "playerProfileId": s.playerID(),
		})
	}
	delete(p, eventHordeKey)
	p[eventAnchorKey] = now.UnixMilli()
	s.saveIslandProgress(cfg, p)
	log.Printf("event horde win id=%s rewards=%d", id, len(out))
	return s.battlePayload(out)
}

// LoseEventHorde 结算限时任务失败：不发奖，事件照样结束并重新计时。
func (s *Store) LoseEventHorde(id string, killedZombies int) map[string]any {
	cfg := s.CurrentIsland()
	s.addZombieKills(killedZombies)
	p := s.loadIslandProgress(cfg)
	e := obj(p[eventHordeKey])
	if str(e["id"]) == "" || str(e["id"]) != id {
		return s.battlePayload([]any{})
	}
	now := s.now()
	loc := str(e["locationId"])
	s.appendIslandEvent(p, map[string]any{
		"id": "evt-" + id + "-battle-lose", "type": eventBattle,
		"timeStamp": now.UnixMilli(), "locationId": loc, "hordeId": id,
		"battleResult": 1, "playerProfileId": s.playerID(),
	})
	delete(p, eventHordeKey)
	p[eventAnchorKey] = now.UnixMilli()
	s.saveIslandProgress(cfg, p)
	log.Printf("event horde lose id=%s", id)
	return s.battlePayload([]any{})
}
