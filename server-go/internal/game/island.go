// 本文件负责岛屿切换与岛屿世界状态的入口（IslandFor）。
//
// IslandFor 只做编排：构造一次世界快照（islandView）→ 推进世界（侧任务/尸群到达/袭击结算）
// → 依次取各小节（island_sections.go）→ 拼响应。
// 尸群与袭击规则见 horde.go，奖励结算见 battle.go。
package game

import (
	"encoding/json"
	"log"
	"strconv"
	"time"

	"di7d/server/internal/applog"
)

// Island 返回当前岛的动态世界状态，是 IslandFor 的便捷入口。
//
// 起始钢材要在这里同步兜底一次：客户端 Island.Client.Config 已有值时不发
// createJoin（见 .memory/MEMORY.md，教程预置摆件也是因此才挂到 Profile 上），
// 那条路径上服务端只能靠 islands/my 察觉「玩家已经在这座岛上了」；
// 而 islands/my 的处理函数会先调 EnsureRaidHordeCount 给岛补尸群，
// 那一步就会写出没有 metal 的进度条目，所以必须赶在它之前。
//
// 挂 Island() 而不是 IslandFor()：Island() 取的一定是当前岛，
// 而 IslandFor() 也被 finish/v2 的下一岛预览用过——那只是预览，
// 玩家可能根本不点进岛，不能因为它就把钢材落盘（见 IslandPreview）。
func (s *Store) Island() map[string]any {
	current := str(s.save("current_island.json")["configId"])
	if current == "" {
		current = TutorialIsland
	}
	s.grantStartMetalIfFirst(current)
	return s.IslandFor(current)
}

// islandView 是一座岛在一次请求内的世界快照。
//
// 组装与“推进世界”共用同一份 def/progress/stage，避免各处重复读盘、
// 也避免处理函数改完进度后各小节看到不同的旧值。
type islandView struct {
	s       *Store
	current string
	def     map[string]any
	p       map[string]any
	now     time.Time

	stage     map[string]any            // 当前营地阶段（决定营地场景与侧任务地点）
	raidScene string                    // 尸群袭击营地时客户端播放的场景
	sideByLoc map[string]map[string]any // 侧任务地点 → 阶段侧任务配置
	locs      *locationList
}

// locationList 是按出现顺序去重的地点列表（客户端只认 configId）。
type locationList struct {
	items []any
	seen  map[string]bool
}

// newLocationList 创建空地点列表（输出必须是 []，不能是 null）。
func newLocationList() *locationList {
	return &locationList{items: []any{}, seen: map[string]bool{}}
}

// add 追加一个地点；空 id 与重复 id 忽略。
func (l *locationList) add(id string) {
	if id == "" || l.seen[id] {
		return
	}
	l.seen[id] = true
	l.items = append(l.items, map[string]any{"configId": id})
}

// newIslandView 读取岛屿定义与进度，并算出当前阶段。
func (s *Store) newIslandView(current string) *islandView {
	defs := s.islandDefs()
	def := obj(defs[current])
	p := s.loadIslandProgress(current)
	now := s.now()

	locs := newLocationList()
	locs.add(str(def["campLocation"]))
	for _, v := range arr(def["allCamps"]) {
		locs.add(str(v))
	}
	for _, v := range arr(def["spawnLocations"]) {
		locs.add(str(v))
	}
	for _, v := range arr(def["sideLocations"]) {
		locs.add(str(obj(v)["id"]))
	}
	// 事件尸群（限时任务）的固定地点。
	locs.add(str(def["eventLocation"]))
	// 道路中间节点也必须下发：客户端 IslandHorde.Connect 用
	// IslandState.Locations 解析 destinationLocationId，解析不到时
	// DestinationLocation 为 null（HasDestination=false），
	// IslandHordeView 就只能把尸群钉在当前节点上（不插值、不画红线）。
	if roads := s.Data.Roads[current]; roads != nil {
		for _, r := range roads.Roads {
			locs.add(r.A)
			locs.add(r.B)
		}
	}

	stages := arr(def["stages"])
	stageIdx := campStageIndex(def, p)
	if stageIdx >= len(stages) {
		stageIdx = max(0, len(stages)-1)
	}
	stage := map[string]any{}
	if len(stages) > 0 {
		stage = obj(stages[stageIdx])
	}
	camps := arr(stage["camps"])
	raidScene := ""
	if len(camps) > 0 {
		raidScene = str(obj(camps[0])["scene"])
	}
	sideByLoc := map[string]map[string]any{}
	for _, v := range arr(stage["sides"]) {
		e := obj(v)
		sideByLoc[str(e["locationId"])] = e
	}

	return &islandView{
		s: s, current: current, def: def, p: p, now: now,
		stage: stage, raidScene: raidScene, sideByLoc: sideByLoc, locs: locs,
	}
}

// currentStage 返回当前阶段的 SpawnConfig（与 islandView.stage 同一口径）。
// 结算路径（WinHorde / 事件尸群）拿不到 islandView，用它补阶段配置。
func currentStage(def, p map[string]any) map[string]any {
	stages := arr(def["stages"])
	idx := campStageIndex(def, p)
	if idx < 0 || idx >= len(stages) {
		return map[string]any{}
	}
	return obj(stages[idx])
}

// processWorld 推进世界：侧任务到期/补刷、限时事件尸群、尸群到达、袭击结算。
// 顺序不能调换——袭击结算依赖到达处理后的尸群列表。
//
// 教程岛的尸群由 tutorial_horde.go 的阶段机独占，通用引擎的四步全部跳过：
// 侧任务补刷会往岛上塞 H01 之外的怪，袭击结算会扣教程岛的幸存者，
// 两者都会打乱客户端的教程脚本。事件尸群与袭击两条本就有教程岛分支，
// 这里统一在入口拦掉，避免以后新增步骤时漏加判断。
func (v *islandView) processWorld() {
	if v.current == TutorialIsland {
		return
	}
	v.s.processSideMissions(v.current, v.def, v.stage, v.p, v.now)
	v.s.processEventHordes(v.current, v.def, v.stage, v.p, v.now)
	v.s.processRaidArrivals(v.current, v.def, v.p, v.now)
	v.s.processRaidAttacks(v.current, v.def, v.p, v.now)
}

// IslandFor 生成某座岛的完整世界状态：地点、尸群（含当前路段与倒计时）、
// 营地、事件与邀请。字段契约见 docs/协议与数据/接口协议表.md。
//
// 它只用于「玩家真的在这座岛上」的读取路径（islands/my、createJoin 的响应）；
// 别的岛的信息预览必须走 IslandPreview，否则 processWorld 会把进度写出来。
func (s *Store) IslandFor(current string) map[string]any {
	v := s.newIslandView(current)
	v.processWorld()
	return v.snapshot()
}

// IslandPreview 生成某座岛的**只读预览**，不推进世界、不写任何存档。
//
// 用于 /islands/finish/v2 的 islandResponse：客户端只拿它做「下一座岛」的
// 信息面板预览（AutoForwardToIsland），真正进岛要等玩家点进岛的 createJoin。
// 早先这里直接调 IslandFor，于是 finish/v2 顺手把下一座岛的进度条目写了出来
// （sideMissions / eventAnchorAt），等 createJoin 真正换岛时
// grantStartMetalIfFirst 判定「已经来过」，起始钢材一颗都不发。
func (s *Store) IslandPreview(current string) map[string]any {
	return s.newIslandView(current).snapshot()
}

// snapshot 把 islandView 拼成响应体。调用方决定要不要先 processWorld。
func (v *islandView) snapshot() map[string]any {
	hordes := v.hordes()
	events := v.events()
	camps := v.camps()
	kickVotes := v.kickVotes()
	eventHordes := v.eventHordes()

	return map[string]any{
		"islandId": "island-" + v.current[:12], "configId": v.current,
		"entityVersion": v.now.UnixMilli(), "currentLevel": 1,
		"locations": v.locs.items, "hordes": hordes, "playerCamps": camps,
		"messagePings": []any{}, "islandEvents": events, "kickVotes": kickVotes,
		"eventHordes": eventHordes, "friendInvites": v.s.validIslandInvites(),
	}
}

// SetCurrentIsland 写入当前岛 configId。
func (s *Store) SetCurrentIsland(configID string) error {
	b, err := json.Marshal(map[string]any{"configId": configID})
	if err != nil {
		return err
	}
	return s.writeSaveRaw("current_island.json", b)
}

// JoinIsland 切换当前岛，并把 Currency_Survivors 库存同步成目标岛的已救援人数。
//
// 原版切岛会清空幸存者库存（新岛 survivors=0）；这里按目标岛的人数同步，
// 既能清掉上一座岛的残留，也不会在回到打过的老岛时把进度抹掉。
// 重复进入当前岛（客户端每次启动都会 createJoin）不做任何同步，避免误清。
func (s *Store) JoinIsland(configID string) error {
	previous := s.CurrentIsland()
	if err := s.SetCurrentIsland(configID); err != nil {
		return err
	}
	// 教程岛的预置摆件（两台自动炮塔）由服务端下发：客户端从不读
	// IslandConfig.StarterTraps，只认 PlayerProfile.Camp 的 campItems。
	//
	// 放在换岛分支**外**：全新账号的 current_island 本来就指向教程岛，
	// createJoin 时 previous == configID，走不到下面那段；而那正是最需要
	// 预置的时刻。函数自身幂等（按坐标判重），重复 createJoin 不会叠加。
	if configID == TutorialIsland {
		s.ensureTutorialStarterTraps()
	}
	if previous != configID {
		s.syncSurvivorStock(configID)
		s.grantStartMetalIfFirst(configID)
		// 事件栏：真正换岛才记一条 Join（客户端每次启动都会 createJoin 同一座岛，
		// 那种重复进入不记，否则事件栏会被“进入岛屿”刷屏）。
		p := s.loadIslandProgress(configID)
		now := s.now()
		if s.appendIslandEvent(p, map[string]any{
			"id": "evt-join-" + strconv.FormatInt(now.UnixMilli(), 10), "type": eventJoin,
			"timeStamp":       now.UnixMilli(),
			"locationId":      str(obj(s.islandDefs()[configID])["campLocation"]),
			"playerProfileId": s.playerID(),
		}) {
			s.saveIslandProgress(configID, p)
		}
		applog.Event("island.join", "from", previous, "to", configID, "stock", s.survivorStock())
	}
	return nil
}

// grantStartMetalIfFirst 在**解锁新岛**（首次进入）时发放起始钢材（原版 StartAmountMetal）。
//
// 客户端引导界面显示的「初始资源」读的是资产 StartAmountMetal，服务端必须实际下发
// 等量 metal，否则玩家看到 3500、实际只有 0（见 docs/数值/数值核对报告.md §4.5）。
//
// **判据是 metal 字段是否存在，不是「条目是否存在」**：processWorld（侧任务补刷、
// 尸群维护）会先给还没进过的岛写一条只有 sideMissions / raidHordes 的进度，
// 按条目判定的话起始钢材永远发不出去——2026-12-01 的 bug 就是这么来的。
// 也不能按「metal 是否为 0」判定：玩家把钢材花光是常态，那样会反复灌满。
//
// 只发一次，所以语义是「解锁新岛才给」：返回旧岛时余额原样保留，既不补发起始值，
// 也不把它重置成资产值（见 island_test.go 的 TestReturnToOldIslandKeepsRemainingMetal）。
func (s *Store) grantStartMetalIfFirst(configID string) {
	if configID == TutorialIsland {
		return // 教程岛的金属由 H01~H04 奖励驱动，不走 startMetal
	}
	start := num(obj(s.islandDefs()[configID])["startMetal"])
	if start <= 0 {
		return
	}
	p := s.loadIslandProgress(configID)
	if _, granted := p["metal"]; granted {
		return // 已解锁过（或已有本岛账本）：返回旧岛不补发、不追溯
	}
	p["metal"] = start
	s.saveIslandProgress(configID, p)
	log.Printf("grant start metal island=%s amount=%d", configID, start)
	applog.Event("island.startmetal", "island", configID, "amount", start)
}

// HasIsland 判断 configID 是否为已知岛屿（教程岛恒为 true）。
func (s *Store) HasIsland(configID string) bool {
	if configID == TutorialIsland {
		return true
	}
	_, ok := s.islandDefs()[configID]
	return ok
}

// MarkFinished 把岛屿记入已通关列表；教程岛额外写 island_finished.json。
func (s *Store) MarkFinished(configID string) {
	list := []any{}
	seen := map[string]bool{}
	for _, v := range arr(s.save("islands_finished.json")["finished"]) {
		id := str(v)
		if id != "" && !seen[id] {
			seen[id] = true
			list = append(list, id)
		}
	}
	if configID != "" && !seen[configID] {
		list = append(list, configID)
	}
	_ = s.writeSave("islands_finished.json", map[string]any{"finished": list})
	if configID == TutorialIsland {
		_ = s.writeSaveRaw("island_finished.json", []byte(`{"finished":true}`))
	}
}

// CurrentIsland 返回当前岛 configId，未设置时回到教程岛。
func (s *Store) CurrentIsland() string {
	c := str(s.save("current_island.json")["configId"])
	if c == "" {
		return TutorialIsland
	}
	return c
}

// NextIsland 按 index+1 找下一座岛，找不到返回空串。
func (s *Store) NextIsland(configID string) string {
	islands := s.islandDefs()
	cur := obj(islands[configID])
	if len(cur) == 0 {
		return ""
	}
	want := num(cur["index"]) + 1
	for id, v := range islands {
		if num(obj(v)["index"]) == want {
			return id
		}
	}
	return ""
}
