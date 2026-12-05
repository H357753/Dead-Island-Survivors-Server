// 本文件是“事件栏”（islandEvents）的唯一实现：账本、渲染、分页与上限。
//
// 原版事件栏不是把当前世界状态临时翻译一遍，而是服务端记一条事件、客户端按
// objectId 合并（IslandState.FilterAndMergeEvents）。事件同时是状态副作用的
// 触发源：type 2 Raid 会让客户端杀掉具名幸存者、在营地播放火焰、驱动教程，
// 所以“有没有这条事件”本身就是玩法的一部分，不能只当成日志。
//
// 因此这里只做三件事：
//  1. 追加：按 id 去重、按时间倒序、按 eventLogLimit 截断（超出丢最旧的）；
//  2. 渲染：给账本条目补上 $type 与各子类字段（islandEventView）；
//  3. 分页：islands/my 取最新 maxIslandEvents 条，历史走
//     GET /islands/{id}/events/{count}/{page}。
package game

import (
	"sort"
	"strings"
)

// 事件类型，与客户端 Fishlabs.MetaGame.GameEvent.EventType 逐值对应。
// 只列出本项目会记录的类型；其余类型见 GameEvent.cs 的完整枚举。
const (
	eventBattle                = 1  // IslandBattleEvent：战斗胜负
	eventRaid                  = 2  // PlayerCampRaidEvent：营地被袭击结算
	eventJoin                  = 5  // PlayerRelatedIslandEvent：玩家进入岛屿
	eventZombiesApproaching    = 9  // HordeRelatedIslandEvent：尸群出发
	eventStartRaiding          = 10 // HordeRelatedIslandEvent：尸群抵达营地
	eventSurvivorAmountChanged = 17 // PlayerRelatedIslandEvent：幸存者数变化（amountChange 带正负）
)

// obsoleteEventTypes 是客户端明确丢弃的历史类型（GameEvent.ObsoleteEventTypes）：
// 0 Unknown、3 Loot、4 NewDay、6 SpawnHorde、7 SpawnSideMission、
// 8 SpawnResources、11 ZombiesInterruptResource。
// GameEventsConfig.GetConfig 对这些返回 null，IsValidAndRelevant 也直接判 false，
// 服务端就算下发也不会显示，所以干脆不记账。
var obsoleteEventTypes = map[int]bool{0: true, 3: true, 4: true, 6: true, 7: true, 8: true, 11: true}

const (
	// localPlayerID 是默认账号 id。多账号后实际归属由 Store.playerID() 给出，
	// 这里只保留给测试与“按默认账号兜底”的判断。
	localPlayerID = LocalAccountID
	// defaultEventLogLimit 是账本保留条数，决定分页能翻多久。
	// islands/my 只下发最新 maxIslandEvents（原版 20）条，历史靠分页端点取。
	defaultEventLogLimit = 200
	// defaultIslandEventMax 对应 MetaGameGlobalConfig.MaxNumberOfIslandEvents。
	defaultIslandEventMax = 20
	// maxEventPageSize 是分页端点允许的单页上限，防止一次拉爆存档。
	maxEventPageSize = 50
)

// eventLogLimit 返回账本保留条数；islands_config.json 的 eventLogLimit 可覆盖。
func (s *Store) eventLogLimit() int {
	if n := s.config().EventLogLimit; n > 0 {
		return n
	}
	return defaultEventLogLimit
}

// eventStateLimit 返回 islands/my 里 islandEvents 的条数上限。
func (s *Store) eventStateLimit() int {
	if n := s.config().MaxIslandEvents; n > 0 {
		return n
	}
	return defaultIslandEventMax
}

// islandEventLog 返回账本（写盘时已按时间倒序）；缺省是空数组而不是 nil。
func islandEventLog(p map[string]any) []any { return arr(p["eventLog"]) }

// islandEventLogSorted 返回按时间倒序排好的账本副本。
// 写盘时已经排过，这里再排一次是为了容忍手写/旧存档里的乱序，保证展示稳定。
func islandEventLogSorted(p map[string]any) []any {
	return trimIslandEventLog(islandEventLog(p), 0)
}

// setIslandEventLog 把账本写回进度对象；空账本必须是 []，否则 JSON 里会是 null。
func setIslandEventLog(p map[string]any, log []any) {
	if log == nil {
		log = []any{}
	}
	p["eventLog"] = log
}

// hasIslandEvent 判断账本里是否已有该 id。
func hasIslandEvent(log []any, id string) bool {
	for _, v := range log {
		if str(obj(v)["id"]) == id {
			return true
		}
	}
	return false
}

// appendIslandEvent 追加一条事件，返回是否真的改动过（调用方据此决定要不要写盘）。
//
// 幂等：同一个 id 重复追加不会产生第二条——客户端按 objectId 合并，
// 服务端也按同一把尺子去重，避免轮询把同一条事件越堆越多。
//
// 落盘保持**追加顺序**（不在此处排序）：这样日志里的 SAVE diff 只会多出
// `eventLog[N]` 一项，而不是因为整体重排把前 8 项全标成变化；
// 展示顺序由 islandEventLogSorted 统一处理。
func (s *Store) appendIslandEvent(p map[string]any, ev map[string]any) bool {
	id := str(ev["id"])
	if id == "" || obsoleteEventTypes[num(ev["type"])] || int64(num(ev["timeStamp"])) <= 0 {
		return false
	}
	log := islandEventLog(p)
	if hasIslandEvent(log, id) {
		return false
	}
	log = append(log, ev)
	if limit := s.eventLogLimit(); limit > 0 && len(log) > limit {
		log = log[len(log)-limit:] // 丢最旧的
	}
	setIslandEventLog(p, log)
	return true
}

// trimIslandEventLog 按时间倒序排好并截断到 limit（保留最新的 limit 条）。
// 时间相同时用 id 兜底，保证同一份存档每次排出来的顺序一致（黄金样本依赖这点）。
func trimIslandEventLog(log []any, limit int) []any {
	out := make([]any, len(log))
	copy(out, log)
	sort.SliceStable(out, func(i, j int) bool {
		ti := int64(num(obj(out[i])["timeStamp"]))
		tj := int64(num(obj(out[j])["timeStamp"]))
		if ti != tj {
			return ti > tj
		}
		return str(obj(out[i])["id"]) > str(obj(out[j])["id"])
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	if out == nil {
		out = []any{}
	}
	return out
}

// islandIDFor 是客户端看到的岛 id：island-<configId 前 12 位>。
// 客户端 IslandEvent.IsValidAndRelevant 会严格比较这个串，写错整条事件都会被丢掉。
func islandIDFor(cfg string) string {
	if len(cfg) >= 12 {
		return "island-" + cfg[:12]
	}
	return "island-" + cfg
}

// matchesIslandID 判断请求里的岛 id 是否属于 cfg（同时容忍裸 configId）。
func matchesIslandID(cfg, islandID string) bool {
	islandID = strings.TrimSpace(islandID)
	if cfg == "" || islandID == "" {
		return false
	}
	return islandID == cfg || islandID == islandIDFor(cfg)
}

// islandEventTypeName 返回客户端能 Type.GetType 出来的程序集限定名。
// 缺了 ", Assembly-CSharp" 会落到基类，事件行会显示 "Unexpected event type!"。
func islandEventTypeName(typ int) string {
	switch typ {
	case eventBattle:
		return "Fishlabs.MetaGame.IslandBattleEvent, Assembly-CSharp"
	case eventRaid:
		return "Fishlabs.MetaGame.PlayerCampRaidEvent, Assembly-CSharp"
	case eventZombiesApproaching, eventStartRaiding:
		return "Fishlabs.MetaGame.HordeRelatedIslandEvent, Assembly-CSharp"
	case eventJoin, eventSurvivorAmountChanged:
		return "Fishlabs.MetaGame.PlayerRelatedIslandEvent, Assembly-CSharp"
	}
	return ""
}

// islandEventView 把账本条目渲染成客户端的 IslandEvent 子类。
//
// 返回 nil 表示这条不该下发：废弃类型、缺时间戳、Raid 没有 raidResults
// （客户端 PlayerCampRaidEvent.IsValidAndRelevant 会整条丢弃，留着只占配额）。
func islandEventView(cfg string, e map[string]any, playerID string) map[string]any {
	typ := num(e["type"])
	name := islandEventTypeName(typ)
	if name == "" || obsoleteEventTypes[typ] {
		return nil
	}
	ts := int64(num(e["timeStamp"]))
	if ts <= 0 {
		return nil
	}
	pid := str(e["playerProfileId"])
	if pid == "" && (typ == eventZombiesApproaching || typ == eventStartRaiding) {
		// 9/10 的文案是 "尸群正在针对{0}的营地"：没有归属时客户端
		// GetEventTextFormated() 无参调用会抛异常并渲染成字面量 "{0}"，
		// 与其显示 "{0}"，不如这条不下发。
		return nil
	}
	if pid == "" && typ != eventZombiesApproaching && typ != eventStartRaiding {
		// 1/2/5/17 一定会带 playerProfileId：客户端 EventInfoUI 会直接
		// 解引用 raidEvent.PlayerProfileId，缺了就是 NRE。9/10 允许为空
		// （无主营地），由客户端退回通用文案。
		pid = playerID
	}
	out := map[string]any{
		"$type":    name,
		"objectId": str(e["id"]),
		// 必须是 RFC1123 GMT，不能是 RFC3339：
		// 客户端把 HttpDateTimeConvertor 注册成了全局 DateTime 转换器（Json.cs:57），
		// 它只认 "Mon, 02 Jan 2006 15:04:05 GMT"；ISO 串会被静默解析成
		// DateTime.MinValue，随后 GameEvent.IsValidAndRelevant 直接判 false，
		// 结果是服务端发了事件、事件栏却一条都不显示。
		"timeStamp": fmtGMT(ts),
		"type":      typ,
		"islandId":  islandIDFor(cfg),
	}
	// 没有归属就不下发这个键：客户端会退回不带人称的通用文案，
	// 而不是把无主营地写成“我的营地”。
	if pid != "" {
		out["playerProfileId"] = pid
	}
	if loc := str(e["locationId"]); loc != "" {
		out["locationId"] = loc
	}
	switch typ {
	case eventRaid:
		results := arr(e["raidResults"])
		if len(results) == 0 {
			return nil
		}
		out["hordeId"] = str(e["hordeId"])
		out["hordeMutationType"] = num(e["mutationType"])
		out["raidResults"] = results
	case eventBattle:
		out["hordeId"] = str(e["hordeId"])
		out["battleResult"] = num(e["battleResult"])
	case eventZombiesApproaching, eventStartRaiding:
		out["hordeId"] = str(e["hordeId"])
		out["hordeMutationType"] = num(e["mutationType"])
	case eventSurvivorAmountChanged:
		out["amountChange"] = num(e["amountChange"])
	}
	return out
}

// events 组装 islandEvents：只下发账本里最新的一批（原版上限 20）。
// 完整历史由 /islands/{id}/events/{count}/{page} 提供，避免岛状态越来越胖。
func (v *islandView) events() []any {
	out := []any{}
	limit := v.s.eventStateLimit()
	for _, val := range islandEventLogSorted(v.p) {
		if len(out) >= limit {
			break
		}
		if ev := islandEventView(v.current, obj(val), v.s.playerID()); ev != nil {
			out = append(out, ev)
		}
	}
	return out
}

// IslandEventsPage 返回当前岛的事件历史（count 条/页，page 从 1 开始，时间倒序）。
//
// 只服务当前岛：别的岛 id 一律空数组，避免把 A 岛的历史拼到 B 岛界面上。
// 空页必须返回 []，客户端按 RestResponse<List<IslandEvent>> 反序列化。
func (s *Store) IslandEventsPage(islandID string, count, page int) []any {
	out := []any{}
	cfg := s.CurrentIsland()
	if !matchesIslandID(cfg, islandID) {
		return out
	}
	if count <= 0 {
		count = 10
	}
	if count > maxEventPageSize {
		count = maxEventPageSize
	}
	if page < 1 {
		return out
	}
	all := s.currentIslandEventViews()
	offset := (page - 1) * count
	if offset >= len(all) {
		return out
	}
	end := offset + count
	if end > len(all) {
		end = len(all)
	}
	return all[offset:end]
}

// currentIslandEventViews 渲染当前岛的全部账本条目（倒序、已过滤）。
func (s *Store) currentIslandEventViews() []any {
	cfg := s.CurrentIsland()
	p := s.loadIslandProgress(cfg)
	out := []any{}
	for _, v := range islandEventLogSorted(p) {
		if ev := islandEventView(cfg, obj(v), s.playerID()); ev != nil {
			out = append(out, ev)
		}
	}
	return out
}

// campOwner 返回某个营地归属的玩家 id：玩家营地=本机玩家，好友营地=好友 id，
// 其余(原版里是别的玩家、本地私服里是无主的 AI 营地)返回空串。
//
// 事件栏的文案由客户端用 playerProfileId 填 "{0}: playerName"，
// 所以“尸群正在针对某人营地”只对真正有主人的营地成立；无主营地若也填 1001，
// 事件栏会谎称“尸群正在针对我的营地”，四条一模一样。
func campOwner(p map[string]any, def map[string]any, camp, playerID string) string {
	if camp == "" {
		return ""
	}
	if camp == str(def["campLocation"]) {
		return playerID
	}
	for _, v := range arr(p["friendCamps"]) {
		c := obj(v)
		if str(c["locationId"]) == camp {
			return str(c["playerProfileId"])
		}
	}
	return ""
}

// migrateEventOwners 修正 v3 时代写错的 9/10 事件归属（saveSchemaVersion v4）：
// 这些事件当时一律写 playerProfileId=1001，导致“尸群正在针对我的营地”满天飞。
//   - 尸群还在：按它当前目标重算归属；目标无主则删掉这条（本来就不该有）；
//   - 尸群已消失：保留历史不动（已经无法判断它当初要去哪）。
func (s *Store) migrateEventOwners(cfg string, p map[string]any) bool {
	def := obj(s.islandDefs()[cfg])
	targets := map[string]string{}
	for _, h := range raidHordes(p) {
		targets[h.ID] = h.Target
	}
	kept := []any{}
	changed := false
	for _, v := range islandEventLog(p) {
		e := obj(v)
		typ := num(e["type"])
		if typ != eventZombiesApproaching && typ != eventStartRaiding {
			kept = append(kept, v)
			continue
		}
		target, ok := targets[str(e["hordeId"])]
		if !ok {
			// 尸群已消失：历史保留，但没有归属的 9/10 客户端会显示成 "{0}"。
			if str(e["playerProfileId"]) == "" {
				changed = true
				continue
			}
			kept = append(kept, v)
			continue
		}
		owner := campOwner(p, def, target, s.playerID())
		if owner == "" {
			changed = true // 无主营地的尸群，事件栏不该出现
			continue
		}
		if str(e["playerProfileId"]) != owner {
			e["playerProfileId"] = owner
			changed = true
		}
		kept = append(kept, e)
	}
	if changed {
		setIslandEventLog(p, kept)
	}
	return changed
}

// seedEventLog 把 v2 存档升级到事件账本（saveSchemaVersion v3）：
//   - 旧 raidEvents 逐条转成 type 2，保留原 id 与时间戳；
//   - 现存尸群补一条 type 9（在途）或 type 10（已抵达且目标有人），
//     否则升级后事件栏会空一片；
//   - 删掉 raidEvents 键，之后只写 eventLog。
//
// 幂等：账本里已有同 id 就跳过；下次读档 schemaVersion 已是 v3，不再执行。
func (s *Store) seedEventLog(cfg string, p map[string]any) bool {
	def := obj(s.islandDefs()[cfg])
	nowMs := s.now().UnixMilli()
	log := islandEventLog(p)
	changed := false

	for _, v := range arr(p["raidEvents"]) {
		e := obj(v)
		id := str(e["id"])
		ts := int64(num(e["timeStamp"]))
		if id == "" || ts <= 0 || hasIslandEvent(log, id) {
			continue
		}
		results := []any{}
		if n := num(e["survivors"]); n > 0 {
			results = append(results, map[string]any{"configId": SurvivorsGUID, "amount": n})
		}
		log = append(log, map[string]any{
			"id": id, "type": eventRaid, "timeStamp": ts,
			"locationId": str(e["locationId"]), "hordeId": str(e["hordeId"]),
			"mutationType": num(e["mutationType"]), "raidResults": results,
			"playerProfileId": s.playerID(),
		})
		changed = true
	}
	if _, ok := p["raidEvents"]; ok {
		delete(p, "raidEvents")
		changed = true
	}

	friendLocs := s.friendCampLocations(p)
	for _, h := range raidHordes(p) {
		arrived := h.ArrivalAt > 0 && h.ArrivalAt <= nowMs
		if arrived && !(h.TargetKind == "player" || friendLocs[h.Target]) {
			// 目标营地无人：这股尸群马上会被 processRaidArrivals 删掉，不必记事件。
			continue
		}
		id, typ, ts, loc := "evt-"+h.ID+"-approach", eventZombiesApproaching, h.DepartureAt, h.Spawn
		if arrived {
			id, typ, ts, loc = "evt-"+h.ID+"-raid", eventStartRaiding, h.ArrivalAt, h.Target
		}
		if ts <= 0 || hasIslandEvent(log, id) {
			continue
		}
		// 只补“有主人”的目标：无主 AI 营地的事件客户端会把归属写成玩家自己。
		owner := campOwner(p, def, h.Target, s.playerID())
		if owner == "" {
			continue
		}
		log = append(log, map[string]any{
			"id": id, "type": typ, "timeStamp": ts, "locationId": loc,
			"hordeId": h.ID, "mutationType": hordeMutationType(def, p, h),
			"playerProfileId": owner,
		})
		changed = true
	}

	if changed {
		setIslandEventLog(p, trimIslandEventLog(log, s.eventLogLimit()))
	}
	return changed
}
