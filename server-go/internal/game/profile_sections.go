// 本文件是 Profile 响应里各个列表小节的组装：已通关岛屿、岛屿状态、
// 营地等级与目标进度、定向礼包、营地摆件、抽奖箱与商店已购。
//
// 每个小节只依赖 profileView 的字段，可以单独测试；拼装顺序由 Profile 决定。
package game

import (
	"di7d/server/internal/gamedata"
	"sort"
)

// sortedStringKeys 返回 map 的键并排序，用于生成稳定的数组顺序。
func sortedStringKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// finishedIslands 组装 finishedIslands：islands_finished.json 去重后逐条展开，
// 教程岛通关（island_finished.json）额外补一条。
func (v *profileView) finishedIslands() []any {
	out := []any{}
	seen := map[string]bool{}
	for _, val := range v.finished {
		id := str(val)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, v.finishedIslandEntry(id))
	}
	if v.tutorialDone && !seen[TutorialIsland] {
		seen[TutorialIsland] = true
		out = append(out, v.finishedIslandEntry(TutorialIsland))
	}
	return out
}

// finishedIslandEntry 是一条已通关记录；单人服固定三星。
func (v *profileView) finishedIslandEntry(id string) map[string]any {
	return map[string]any{
		"islandConfigId": id, "rating": 3, "bestRating": 3,
		// 必须 RFC1123 GMT：客户端 LastFinishedDate 是 DateTime，
		// 全局 HttpDateTimeConvertor 只认 RFC1123，ISO 串会变成 MinValue。
		"otherPlayer": []any{}, "lastFinishedDate": fmtGMT(v.now.UnixMilli()),
	}
}

// islandStates 组装 islandStates：教程岛恒有一条固定记录（未解锁也显示），
// 其余岛按 configId 排序，营地等级来自 campStageIndex。
//
// 教程岛的两个幸存者字段**必须按 island_state.stage 实算**，不能写死：
// 曾经硬编码成 3/3（那是 `goal` 营救目标，被误当成已救援数），
// 于是 H05/H06/H07 每关都给 1 个 Currency_Survivors，界面却永远停在 3，
// 表现为「胜利后幸存者数量未增加」。实际口径见 survivors.go 文件头。
//
// 注意：这里**不能**复用 v.metalAmount() / v.campLevel()。那两个方法读的是
// v.curProg / v.def / v.tutorial，全都指向「当前岛」。玩家在死亡岛时，
// 教程岛那条记录会错用死亡岛的金属与等级（实测教程岛显示成 metal=120 lvl=2）。
func (v *profileView) islandStates() []any {
	// totalRescuedSurvivors = 累计救过多少人（只增不减）；
	// survivorsAmount      = 当前还活着多少人（袭击会减）。
	// 教程岛没有袭击减员路径，两者都等于 tutorialSurvivorsFor(stage)。
	sv := tutorialSurvivorsFor(v.stage)
	out := []any{map[string]any{
		"islandConfigId": TutorialIsland, "islandLevel": v.tutorialCampLevel(),
		"totalRescuedSurvivors": sv, "playerPower": 100,
		"metalAmount": v.tutorialMetalOf(), "survivorsAmount": sv,
	}}
	ids := make([]string, 0, len(v.progress)+1)
	present := map[string]bool{}
	for id := range v.progress {
		if id != TutorialIsland {
			ids = append(ids, id)
			present[id] = true
		}
	}
	if v.current != TutorialIsland && !present[v.current] {
		ids = append(ids, v.current)
	}
	sort.Strings(ids)
	for _, id := range ids {
		p := obj(v.progress[id])
		level := campStageIndex(obj(v.islands[id]), p) + 1
		sv := num(p["survivors"])
		out = append(out, map[string]any{
			"islandConfigId": id, "islandLevel": level,
			"totalRescuedSurvivors": sv, "playerPower": 100,
			"metalAmount": max(0, num(p["metal"])), "survivorsAmount": sv,
		})
	}
	return out
}

// campLevel 返回客户端显示的营地等级。
//
// 教程岛与常规岛**同一口径**：按 stages[].survivorsNeeded 取最高满足项再 +1。
// 原版教程岛的 SpawnConfigs 只有 2 档（IslandSpawnConfig1.survivorsNeeded=0、
// IslandSpawnConfig2.survivorsNeeded=1），所以 campLevel 只能在 1/2 之间。
//
// 曾被写成"教程岛 stage>0 → 2"，代价是**商店与营地入口提前解锁**：
// 客户端 GlobalTutorialConfig.ShopUnlockCampLevel / CampVisitUnlockCampLevel
// 实测都是 2，而 IslandHud.TutorialDestroyButtons 只在
// `Tutorial.IsTutorialActive && CampLevel < ShopUnlockCampLevel` 时才销毁商店按钮。
// 打卡 H01 就升到 2 会让 `2 < 2` 为假，教程期间商店直接露出来，
// 教程模式在 UI 层被判定为已结束（连带过场不进 ActionRunner）。
//
// 教程岛的幸存者数由 tutorialSurvivorsFor(stage) 折算（H05 起每阶段 1 人），
// 所以 H01–H04 阶段恒为 0 → campLevel=1（全锁），H05 首次救人后才升到 2。
//
// 用高水位而不是当前幸存者数：尸群袭击会减员，营地等级不应该因此倒退
// （客户端 `CampLevelProgressUI` 也用 `campLevel - 待领数` 反推已领宝箱）。
func (v *profileView) campLevel() int {
	survivors := survivorsReached(v.curProg)
	if v.tutorial {
		survivors = v.tutorialSurvivors()
	}
	return campStageIndexFor(v.def, survivors) + 1
}

// islandGoalProgress 返回当前岛营救目标完成度（0~1）。
//
// 教程岛以前直接 return 0，导致 IslandProgressUI 的进度条永远是 0/3——
// 即使 H05/H06/H07 各救出 1 人也不动。教程岛的已救援人数由
// tutorialSurvivorsFor(stage) 折算，目标就是 islandDef.goal（=3）。
func (v *profileView) islandGoalProgress() float64 {
	goal := num(v.def["goal"])
	if goal <= 0 {
		return 0
	}
	rescued := num(v.curProg["survivors"])
	if v.tutorial {
		// 教程岛的进度不在 islands_progress 里，按阶段折算。
		rescued = tutorialSurvivorsFor(v.stage)
	}
	progress := float64(rescued) / float64(goal)
	if progress > 1 {
		progress = 1
	}
	return progress
}

// targetedOffers 返回当前生效的定向礼包 id 列表与它们的“开始时间”。
//
// 单人服没有活动排期，开始时间统一取本次组装时刻；客户端只用来判断是否已开始。
func (v *profileView) targetedOffers() (active []any, starts map[string]any) {
	active = []any{}
	if shop := v.s.Data.Shop; shop != nil {
		for _, items := range [][]gamedata.ShopItem{shop.Offers, shop.Products} {
			for i := range items {
				e := &items[i]
				if e.ActiveOffer() && e.GUID != "" {
					active = append(active, e.GUID)
				}
			}
		}
	}
	// 必须 RFC1123 GMT：客户端 TimeLimitedOfferStartTimes 是 Dictionary<string,DateTime>，
	// 全局 HttpDateTimeConvertor 只认 RFC1123，ISO 串会被解析成 MinValue，
	// 限时礼包会判成"还没开始"。
	now := fmtGMT(v.now.UnixMilli())
	starts = make(map[string]any, len(active))
	for _, id := range active {
		starts[id.(string)] = now
	}
	return active, starts
}

// campItems 组装营地摆件。摆件等级取“摆件自身等级”与“背包同类物品等级”的较大值，
// 这样升级后的设施在营地里也显示新等级。
//
// `runningJob` **必须原样下发**，不能写死 nil：
// 客户端 BaseGameItem.IsUpgrading => RunningJob != null && StartUpgradeTime.HasValue，
// 完成时刻 = StartUpgradeTime + CalculateFinishTime(this)。
// 恒为 nil 时客户端认为根本没有升级任务，于是「升级不需要时间，直接就好了」。
// 升级任务的挂载与到期结算见 camp.go 的 BoostCamp / finishCampUpgrades。
func (v *profileView) campItems(inv *inventory) []any {
	out := []any{}
	camp := v.s.save("camp_items.json")
	for _, k := range sortedStringKeys(camp) {
		for _, val := range arr(camp[k]) {
			e := obj(val)
			level := num(e["level"])
			if st, ok := inv.stack(str(e["configId"])); ok && st.level > level {
				level = st.level
			}
			var job any
			if e["runningJob"] != nil {
				job = e["runningJob"]
			}
			out = append(out, map[string]any{
				"itemId": str(e["itemId"]), "configId": str(e["configId"]),
				"level": level, "boostLevel": num(e["boostLevel"]),
				"campLayoutId": str(e["campLayoutId"]), "placement": e["placement"],
				"runningJob": job,
			})
		}
	}
	return out
}

// gachaBoxItems 组装抽奖箱列表：全部来自 boxes.json 的真实例。
//
// **教程箱也走这条路径**。曾经这里额外用硬编码的 tutorialBoxes() 展开一遍
// （按 box_state.json 的 done/started 标记），而 WinTutorial 又通过 grantRewards
// 往 boxes.json 写了一份真实例——同一场胜利产生两套账，客户端就显示
// 「并不存在的箱子」：一个是真实例，另一个是硬编码 ItemID 的幽灵箱，
// 且幽灵箱的 CountExtra 奖励（宝石/火焰喷射器/炮塔）在 box_data 里根本不存在。
//
// 现在唯一来源是 boxes.json.instances：发放走 grantRewards → addBoxAtLevel，
// 开启走 StartBox/FinishBox 的 boxes 分支。box_state.json 已废弃（仅面板归档）。
func (v *profileView) gachaBoxes() []any {
	out := []any{}
	// 普通箱子实例。
	for _, val := range arr(v.s.save("boxes.json")["instances"]) {
		e := obj(val)
		if e["done"] == true {
			continue
		}
		o := map[string]any{
			"level": num(e["level"]), "boostLevel": 0,
			"configId": str(e["configId"]), "itemId": str(e["itemId"]),
		}
		if start := int64(num(e["startedAt"])); start > 0 {
			// hoursToOpen 是小数（测试箱 0.00139h = 5 秒），必须用 float 读：
			// 旧实现走 num() 会截断成 0，导致不足一小时的箱子不显示倒计时。
			var hours float64
			if boxes := v.s.Data.Boxes; boxes != nil {
				if b := boxes.Boxes[str(e["configId"])]; b != nil {
					hours = b.HoursToOpen
				}
			}
			if hours > 0 {
				o["openingTime"] = fmtGMT(start + int64(hours*3600000))
			}
		}
		out = append(out, o)
	}
	return out
}

// purchasedItems 组装 purchasedItems：购买记录原样透出，
// 当日已领取的卡牌再覆盖为 1（客户端用它把商品置灰）。
func (v *profileView) purchasedItems(dailyShop map[string]any) map[string]any {
	out := map[string]any{}
	for guid, count := range v.s.shopPurchases() {
		out[guid] = num(count)
	}
	shop := v.s.Data.Shop
	if shop == nil {
		return out
	}
	ownedCards := obj(dailyShop["cards"])
	for _, items := range [][]gamedata.ShopItem{shop.Offers, shop.Products} {
		for i := range items {
			cardID := items[i].ShopCard()
			if items[i].GUID == "" || cardID == "" {
				continue
			}
			if num(ownedCards[cardID]) > 0 {
				out[items[i].GUID] = 1
			}
		}
	}
	return out
}
