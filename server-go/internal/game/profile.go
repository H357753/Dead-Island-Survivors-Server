// 本文件负责玩家档案：把散落在各个存档里的进度拼成客户端要的 Profile 响应。
//
// 组装拆成四段，便于单独阅读与测试：
//
//	profileView       一次组装的输入快照（本文件）
//	buildInventory    背包与三条货币账本（profile_inventory.go）
//	finishedIslands / islandStates / campItems ... 各列表小节（profile_sections.go）
//	Profile           只做编排，按原顺序调用上面的小节并拼最终响应
//
// Profile 是纯读：每日重置已移到请求入口的 DailyTick（daily.go），
// 这里不再因为跨营业日而写存档，可以放心用于只读查询。
package game

import (
	"encoding/json"
	"time"
)

// profileView 是一次 Profile 组装的输入快照。
//
// 同一个存档在一次组装里只读一次：既避免组装中途文件被改写导致前后不一致，
// 也让各个小节函数只依赖结构体字段，不再各自去猜该读哪个文件。
type profileView struct {
	s   *Store
	now time.Time

	name     string // 玩家名，空存档回落为 Survivor
	current  string // 当前岛 configId
	tutorial bool   // 当前岛是否为教程岛
	stage    int    // 教程岛阶段（仅教程岛有意义）

	progress     map[string]any // islands_progress.json 全量
	curProg      map[string]any // 当前岛进度（不存在时为空对象）
	def          map[string]any // 当前岛静态定义
	islands      map[string]any // 13 座岛定义，键为 configId
	bank         map[string]any // shop_bank.json：宝石/金币/银行物品
	upgrades     map[string]any // upgrades.json：键为 guid，值为 level/spentCards/spentCoins
	hero         map[string]any // hero_setup.json
	finished     []any          // islands_finished.json 的 finished 数组
	tutorialDone bool           // island_finished.json.finished（教程岛是否通关）

	// tutorialSpentMetal 是玩家在教程岛建造陷阱已花掉的金属。
	// 教程岛的金属由 stage 折算而不是存在 metal 字段里，所以花费必须单独记账，
	// 否则每次拉 Profile 都会把已经花掉的金属重新算回来（等于无限金属）。
	tutorialSpentMetal int
}

// newProfileView 读取一次组装所需的全部输入。
func (s *Store) newProfileView() *profileView {
	v := &profileView{s: s, now: s.now()}

	v.name = "Survivor"
	if n := str(s.save("playername.json")["name"]); n != "" {
		v.name = n
	}
	v.current = s.CurrentIsland()
	v.tutorial = v.current == TutorialIsland
	if v.tutorial {
		v.stage = num(s.save("island_state.json")["stage"])
	}

	v.progress = s.save("islands_progress.json")
	v.curProg = obj(v.progress[v.current])
	v.islands = s.islandDefs()
	v.def = obj(v.islands[v.current])
	v.bank = s.save("shop_bank.json")
	v.upgrades = s.save("upgrades.json")
	v.hero = s.save("hero_setup.json")
	if len(v.hero) == 0 {
		v.hero = map[string]any{"heroConfigId": HeroGUID, "weaponConfigId": WeaponGUID, "consumableConfigIds": []any{}}
	}
	v.finished = arr(s.save("islands_finished.json")["finished"])
	v.tutorialDone = s.save("island_finished.json")["finished"] == true
	if v.tutorial {
		v.tutorialSpentMetal = s.tutorialSpentMetal()
	}
	return v
}

// tutorialSpentMetal 返回教程岛上已花掉的金属总量。
//
// 建造时 PlaceTrap 会往 camp_items.json 的条目里写 metalPaid，这里求和即可。
// 不用 islands_progress 的 metal 字段：教程岛从不写那个字段（见 metalAmount）。
func (s *Store) tutorialSpentMetal() int {
	total := 0
	for _, list := range s.save("camp_items.json") {
		for _, v := range arr(list) {
			e := obj(v)
			if str(e["island"]) != TutorialIsland {
				continue
			}
			total += num(e["metalPaid"])
		}
	}
	return total
}

// Profile 组装完整的玩家档案响应：背包、货币、营地、岛屿进度、成就与工人等，
// 是客户端大部分界面的数据源。这里只负责编排，各段实现在 profile_inventory.go
// 与 profile_sections.go。
func (s *Store) Profile() map[string]any {
	// 教程岛的预置摆件（两台自动炮塔）在这里兜底，而不是只挂在 JoinIsland 上。
	//
	// 实测：客户端 Island.Client.Config 已经有值时**根本不发 createJoin**
	// （2026-11-28 日志里整轮教程只有 islands/my 与 playerProfiles/my），
	// 于是"加入岛屿"分支永远走不到，camp_items.json 压根不会生成，
	// H02 开局仍是空营地。Profile 是每次登录与每次开战都要拉的端点，
	// 挂这里才能覆盖"从没触发过 createJoin"的真实路径。
	// 函数幂等（按坐标判重），重复调用不会叠加。
	if s.CurrentIsland() == TutorialIsland {
		s.ensureTutorialStarterTraps()
	}
	// 到期的营地升级在这里结算：客户端只显示倒计时（UpgradeTimeLeft），
	// 从不通知"升级完成"，所以必须由服务端在每次读取档案时自行判定。
	// 与宝箱 openingTime 同理，放在 Profile 这个高频入口上。
	s.finishCampUpgrades()
	v := s.newProfileView()
	inv := v.buildInventory()

	finished := v.finishedIslands()
	islandStates := v.islandStates()
	active, offerStarts := v.targetedOffers()
	campItems := v.campItems(inv)
	boxes := v.gachaBoxes()

	// 每日状态只读；跨日清零由请求入口的 DailyTick 完成。
	bonus := s.bonusState()
	lastBonus := "Thu, 01 Jan 1970 00:00:00 GMT"
	if ms := int64(num(bonus["lastOpened"])); ms > 0 {
		lastBonus = time.UnixMilli(ms).UTC().Format(time.RFC1123)
	}
	friendList := []any{}
	for _, id := range s.FriendIDs() {
		friendList = append(friendList, id)
	}
	dailyShop := s.shopDaily()

	return map[string]any{
		"id": s.playerID(), "name": v.name, "campLevel": v.campLevel(), "premiumUser": false,
		"purchasedItems": v.purchasedItems(dailyShop), "purchasedDailyShopItems": obj(dailyShop["freeBoxes"]),
		"campLevelRewardsToCollect": v.campRewardsToCollect(), "islandGoalProgress": v.islandGoalProgress(),
		"finishedIslands": finished, "entityVersion": 2, "islandStates": islandStates,
		"friends": friendList, "friendRequests": []any{},
		"targetedOffers": map[string]any{"activeTargetedOffers": active, "timeLimitedOfferStartTimes": offerStarts},
		"selectedHero":   str(v.hero["heroConfigId"]), "heroConfigs": []any{v.hero},
		"inventoryItems": inv.list(), "achievements": []any{},
		"counters":      map[string]any{"countersAsList": []any{map[string]any{"type": "ZOMBIES_KILLED", "value": num(bonus["kills"])}}},
		"bonusBoxState": map[string]any{"lastOpened": lastBonus, "numTimesOpened": num(bonus["openedToday"])},
		"worker":        map[string]any{"workers": s.workerList()},
		"campItems":     campItems,
		"gachaBoxItems": boxes,
	}
}

// workerList 按工人数量生成槽位，并把正在开箱的任务依次挂到前几个槽位。
//
// 挂载顺序取 BoxOpeningItemIDs 的唯一实现：面板要按同一份顺序显示
// 「第几个工人在开哪个箱子」，两处各算一次必然错位。
func (s *Store) workerList() []any {
	count := s.BoxWorkerCount()
	openingJobs := s.BoxOpeningItemIDs()
	workers := make([]any, 0, count)
	for i := 0; i < count; i++ {
		w := map[string]any{"activeUpgradeJob": nil, "activeOpeningJob": nil}
		if i < len(openingJobs) {
			w["activeOpeningJob"] = openingJobs[i]
		}
		workers = append(workers, w)
	}
	return workers
}

// SetName 写入玩家名（空名回落为 Survivor）。
func (s *Store) SetName(name string) error {
	if name == "" {
		name = "Survivor"
	}
	b, err := json.Marshal(map[string]any{"name": name})
	if err != nil {
		return err
	}
	return s.writeSaveRaw("playername.json", b)
}

// SetHeroSetup 原子写入英雄/武器/消耗品配置（先写 .tmp 再 rename）。
func (s *Store) SetHeroSetup(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	return s.writeSaveRaw("hero_setup.json", raw)
}

// fmtGMT 把毫秒时间戳格式化成客户端要求的 GMT 字符串。
func fmtGMT(ms int64) string { return time.UnixMilli(ms).UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT") }

// Shallow 返回精简档案（users/ 接口用），只含客户端登录需要的字段。
func (s *Store) Shallow() map[string]any {
	p := s.Profile()
	return map[string]any{"entityUpdatedAt": s.now().Format("Mon, 02 Jan 2006 15:04:05 GMT"), "name": p["name"], "campLevel": p["campLevel"], "campItems": p["campItems"], "inventoryItems": p["inventoryItems"], "playerPower": 100, "selectedHero": p["selectedHero"]}
}
