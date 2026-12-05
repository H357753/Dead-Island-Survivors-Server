// 本文件是 IslandFor 的各小节：尸群、事件、营地与踢人投票。
// 全部只读 islandView 的快照，不落盘（推进世界在 island.go 的 processWorld）。
package game

import (
	"strconv"
	"time"
)

// hordes 组装客户端的 hordes 列表：尸群 + 侧任务。
//
// 教程岛走独立阶段机（tutorial_horde.go）：它的尸群既不在 raidHordes 里
// 也不该由侧任务生成，这里必须先分流，否则教程岛永远下发空数组，
// 客户端会认为「岛上没有可打的东西」而跳整个新手引导。
func (v *islandView) hordes() []any {
	if v.current == TutorialIsland {
		return v.tutorialHordes()
	}
	out := []any{}
	raidHours := v.s.config().RaidHours
	if raidHours <= 0 {
		raidHours = 48
	}
	for _, hd := range raidHordes(v.p) {
		out = append(out, v.raidHordeOut(hd, int64(raidHours)))
	}
	for _, val := range arr(v.p["sideMissions"]) {
		e := obj(val)
		locID := str(e["locationId"])
		scene := ""
		if side := v.sideByLoc[locID]; side != nil {
			scene = str(side["scene"])
		}
		expiresAt := int64(num(e["expiresAt"]))
		if expiresAt <= 0 {
			expiresAt = v.now.Add(v.s.sideMissionDuration(v.def)).UnixMilli()
		}
		arrival := fmtGMT(expiresAt)
		// 奖励在生成时已经按“任务类型 × 档位”锁定（islands.json 的
		// IslandMissionRewards）；老存档缺这段时按同一口径现算，保证
		// 界面图标与打赢后实际到手的东西一致。
		rewards := rewardsFromJSON(arr(e["rewards"]))
		if len(rewards) == 0 {
			mode, tier := num(e["mode"]), num(e["tier"])
			if side := sideEntryMission(v.stage, e); side != nil && mode == 0 {
				mode, tier = num(side["mode"]), num(side["tier"])
			}
			rewards = v.s.islandMissionRewards(v.def, mode, tier)
		}
		out = append(out, map[string]any{
			"objectId": "side-i" + strconv.Itoa(num(e["slot"])), "locationId": locID,
			"missionConfigId": str(e["missionGuid"]), "hordeSeed": 3000 + num(e["slot"]),
			"hordeHealth": 100, "hordeLevel": 1, "mutationType": 0, "speed": 1, "xp": 10,
			"rewards":          rewardViews(rewards),
			"pathToPlayerCamp": []any{}, "sceneId": scene,
			"arrivalTime": arrival, "expiresAt": arrival, "mutationGuids": []any{},
		})
	}
	return out
}

// raidHordeOut 把一股存档尸群转成客户端视图。
//
// 关键契约：arrivalTime 是“当前路段终点”而不是最终营地。客户端用
// 1-(arrivalTime-now)/RoadDuration 插值位置；若直接给最终到达时间，
// 多路段尸群会在前几条路上原地不动、最后一段瞬移。
//
// raidHours 是袭击窗口的**小时数**（HordeRaidInHours），不是毫秒：
// 客户端按 `arrivalTime + raidHours` 倒计时，这里必须换算成毫秒再加。
func (v *islandView) raidHordeOut(hd Horde, raidHours int64) map[string]any {
	rewards := []any{}
	for _, r := range hd.Rewards {
		rewards = append(rewards, map[string]any{"itemConfigId": r.GUID, "amount": r.Amount, "numCards": r.Cards, "level": 0})
	}
	location := hd.Spawn
	remaining := []any{}
	nextDest := ""
	legArrival := hd.ArrivalAt
	arrived := hd.arrivedAt(v.now.UnixMilli())
	route := v.s.roadPath(v.current, hd.Spawn, hd.Target)
	if arrived {
		location = hd.Target
	} else if len(route) > 0 {
		// 客户端只接受 locationId 与 destinationLocationId 直连的道路。
		// 这里下发“当前路段”，其余节点作为预测路径用于画红色箭头。
		// 段长取这股尸群自己的节奏，避免改 roadHours 时半路尸群跳段。
		segmentMs := v.s.hordeLegDuration(hd, route)
		idx := 0
		if segmentMs > 0 && hd.DepartureAt > 0 {
			idx = int((v.now.UnixMilli() - hd.DepartureAt) / segmentMs.Milliseconds())
		}
		if idx < 0 {
			idx = 0
		}
		if idx > len(route)-1 {
			idx = len(route) - 1
		}
		if idx > 0 {
			location = route[idx-1]
		}
		nextDest = route[idx]
		for _, id := range route[idx+1:] {
			remaining = append(remaining, id)
		}
		legArrival = hd.DepartureAt + int64(idx+1)*segmentMs.Milliseconds()
	} else {
		nextDest = hd.Target
	}
	mission := campMissionForStage(v.def, v.p, hd.MissionConfigID, hd.Kind)
	missionID := str(mission["guid"])
	if missionID == "" {
		missionID = hd.MissionConfigID
	}
	// MutationType 跟随任务难度（并决定世界图标）：
	// 0=EASY/金属，1=NORMAL/幸存者，2=HARD/金属，3=BOSS。
	mutation := num(mission["tier"])
	if mutation < 0 || mutation > 3 {
		mutation = 0
	}
	level := num(mission["hordeLevel"])
	if level <= 0 {
		level = 1
	}
	boss := str(mission["bossConfigGuid"])
	// hordeLevel=4 但拿不到 Boss 模块时，客户端只打一行
	// "Boss with no valid BossConfig!" 并不生成模型：宁降级成精英，
	// 也不下发一只看不见的 Boss。
	if level >= 4 && boss == "" {
		level, mutation = 3, 2
	}
	out := map[string]any{
		"objectId": hd.ID, "locationId": location, "playerCampLocationToAttack": hd.Target,
		"missionConfigId": missionID, "hordeSeed": hd.HordeSeed, "hordeHealth": 100,
		"hordeLevel": level, "mutationType": mutation, "speed": 1, "xp": 10,
		"rewards": rewards, "pathToPlayerCamp": remaining, "sceneId": v.raidScene,
		"arrivalTime": fmtGMT(legArrival), "mutationGuids": []any{},
	}
	if level >= 4 && boss != "" {
		out["bossHordeModuleGuid"] = boss
	}
	if !arrived {
		if nextDest == "" {
			nextDest = hd.Target
		}
		out["destinationLocationId"] = nextDest
	}
	// 袭击窗口：无论是否抵达都要给。已抵达的尸群正是客户端要显示
	// "还剩多久营地被袭"的时刻，缺这个字段它会渲染成无倒计时的占位图标。
	// 起点必须是**最终**抵达时间 hd.ArrivalAt，不是当前路段终点。
	out["expiresAt"] = fmtGMT(hd.ArrivalAt + raidHours*3600000)
	return out
}

// events（islandEvents）已搬到 events.go：那里是账本、渲染与分页的唯一实现。

// camps 组装 playerCamps：玩家营地 + 好友营地，并把好友营地地点补进 locations。
func (v *islandView) camps() []any {
	own := map[string]any{
		"objectId": "camp-" + v.s.playerID(), "locationId": str(v.def["campLocation"]),
		"playerProfileId": v.s.playerID(),
	}
	if ms := int64(num(v.p["raidBlockedUntil"])); ms > 0 {
		// 必须 RFC1123 GMT：客户端 RaidBlockedUntil 是 DateTime，
		// 而 Json.cs 全局注册的 HttpDateTimeConvertor 只认 RFC1123，
		// ISO 串会被静默解析成 MinValue（袭击保护永远不生效）。
		own["raidBlockedUntil"] = fmtGMT(ms)
	}
	out := []any{own}
	for _, val := range arr(v.p["friendCamps"]) {
		c := obj(val)
		if str(c["locationId"]) == "" || str(c["playerProfileId"]) == "" {
			continue
		}
		out = append(out, map[string]any{
			"objectId":        "camp-" + str(c["playerProfileId"]),
			"locationId":      str(c["locationId"]),
			"playerProfileId": str(c["playerProfileId"]),
		})
		v.locs.add(str(c["locationId"]))
	}
	return out
}

// kickVotes 为每个好友营地暴露一个短期的 STARTED 投票。
//
// 原版 KickVote 由客户端的踢人按钮创建；单人岛上这个按钮没有入口，
// 这里主动下发，让原版投票弹窗（含踢人按钮）仍可被本地服务器触发。
func (v *islandView) kickVotes() []any {
	out := []any{}
	validUntil := fmtGMT(v.now.Add(time.Hour).UnixMilli())
	for _, val := range arr(v.p["friendCamps"]) {
		c := obj(val)
		id := str(c["playerProfileId"])
		if id == "" {
			continue
		}
		out = append(out, map[string]any{
			"playerProfileId": id,
			"validUntil":      validUntil,
			"voteState":       "STARTED",
			"votes":           map[string]any{},
		})
	}
	return out
}
