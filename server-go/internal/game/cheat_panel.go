// 面板调试用的手动增减入口：只生成/删除条目，不写盘。
//
// 面板进程与服务端进程共享同一份 islands_progress.json，双方各自「读-改-写」；
// 若在这里自己写盘，会与服务端下一次轮询的写回竞争。因此这些方法只改调用方
// 传进来的进度对象 p，由面板统一备份、写入并返回最新视图。
package game

// CheatAddRaidHorde 生成一只营地尸群并追加到 p，返回新条目。
//
// kind: "loot"（简单档战利品尸群）| "survivor"（困难档幸存者尸群）。
// 手动添加绕过「夜间免袭击」，否则调试时基本刷不出来。
func (s *Store) CheatAddRaidHorde(configID string, p map[string]any, kind string) (map[string]any, bool) {
	def := obj(s.islandDefs()[configID])
	if len(def) == 0 {
		return nil, false
	}
	if kind == "" {
		kind = "loot"
	}
	if kind != "loot" && kind != "survivor" {
		return nil, false
	}
	h, ok := s.newRaidHordeOpt(configID, def, p, s.now(), kind, "", false, true)
	if !ok {
		return nil, false
	}
	entry := h.mapOut()
	p["raidHordes"] = append(arr(p["raidHordes"]), entry)
	return entry, true
}

// CheatAddSideMission 在当前阶段挑一个空闲侧任务地点，按 mode 生成实例。
//
// mode 取值同客户端 MissionGameMode：1 重启设施 / 2 限时突袭 / 3 营救幸存者 /
// 4 收集补给；传 0 表示不挑类型。同地点已有存活任务或正在冷却时跳过。
func (s *Store) CheatAddSideMission(configID string, p map[string]any, mode int) (map[string]any, bool) {
	def := obj(s.islandDefs()[configID])
	if len(def) == 0 {
		return nil, false
	}
	stage := obj(arr(def["stages"])[campStageIndex(def, p)])
	active := arr(p["sideMissions"])
	usedLocs := map[string]bool{}
	usedSlots := map[int]bool{}
	for _, v := range active {
		e := obj(v)
		usedLocs[str(e["locationId"])] = true
		usedSlots[num(e["slot"])] = true
	}
	cooling := map[string]bool{}
	for _, v := range arr(p["sideCooldowns"]) {
		cooling[str(obj(v)["locationId"])] = true
	}
	for _, v := range arr(stage["sides"]) {
		side := obj(v)
		loc := str(side["locationId"])
		if loc == "" || str(side["guid"]) == "" || usedLocs[loc] || cooling[loc] {
			continue
		}
		if mode > 0 && num(side["mode"]) != mode {
			continue
		}
		slot := sideMissionSlot(def, loc)
		if slot < 0 || usedSlots[slot] {
			slot = nextFreeSlot(usedSlots)
		}
		entry := s.sideMissionEntry(def, slot, side, s.now())
		p["sideMissions"] = append(active, entry)
		return entry, true
	}
	return nil, false
}

// CheatRemoveSideMission 按 slot 删掉一个侧任务实例（不进冷却：手动删除等于清掉这次）。
func (s *Store) CheatRemoveSideMission(p map[string]any, slot int) bool {
	list := arr(p["sideMissions"])
	kept := make([]any, 0, len(list))
	removed := false
	for _, v := range list {
		if !removed && num(obj(v)["slot"]) == slot {
			removed = true
			continue
		}
		kept = append(kept, v)
	}
	if !removed {
		return false
	}
	p["sideMissions"] = kept
	return true
}
