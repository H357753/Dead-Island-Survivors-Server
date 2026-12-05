// 本文件负责营地建造：陷阱放置、出售、加速、取消与升级。
package game

import (
	"di7d/server/internal/applog"
	"di7d/server/internal/gamedata"
	"errors"
	"strconv"
	"time"
)

// trapBuildCost 返回一座陷阱的放置钢材价。
//
// 真值来自资产 BaseGameItemConfig.LevelData[0].BuyConfig.PurchaseRequirements2
// 的 Currency_Metal（客户端放陷阱面板显示的就是这个数），由
// tools/gen_numbers_data.py 导出到 server/trap_build_costs.json。
// 以前这里是一张只有 6 项的硬编码表，其余陷阱（摆锤/抓斗/切割器/冷凝器…）
// 全落到 500 的兜底价：摆锤实际 1400，放置只扣 500。
func (s *Store) trapBuildCost(configID string) int {
	if m := s.Data.Traps.MetalCost(configID); m > 0 {
		return m
	}
	// 数据缺失时的历史兜底（与资产一致，仅防止存档里出现未知 guid）。
	switch configID {
	case BarricadeGUID:
		return 200
	case TurretGUID:
		return 700
	case FlamerGUID:
		return 1000
	case CannonGUID:
		return 1400
	case ThrasherGUID:
		return 1000
	}
	return 500
}

// currentMetalBalance 返回当前岛可用于建造的金属余额。
//
// 教程岛走 stage 折算（见 profileView.metalAmount），常规岛直接读进度字段。
// PlaceTrap 与面板都从这里取，避免两处各写一遍教程岛判断。
func (s *Store) currentMetalBalance() int {
	if s.CurrentIsland() == TutorialIsland {
		prof := s.newProfileView()
		return prof.metalAmount()
	}
	all := s.save("islands_progress.json")
	return num(obj(all[s.CurrentIsland()])["metal"])
}

// PlaceTrap 放置陷阱/营地物品：金属不足时用宝石补差（上限 maxGems），
// 写布局并返回档案。
//
// 教程岛的金属不在 islands_progress 的 metal 字段里（教程岛从不写这个文件），
// 而是由 stage 折算，所以扣费要走另一条路：把花费记进 camp_items 的 metalPaid，
// metalAmount 会把它减掉。两条路不能混用——混用会出现"教程岛金属被写成 0
// 或者负数"的问题。
func (s *Store) PlaceTrap(campID, configID string, placement map[string]any, maxGems int) map[string]any {
	cost := s.trapBuildCost(configID)
	cfg := s.CurrentIsland()
	metal := s.currentMetalBalance()
	chargedGems := 0
	if metal < cost {
		if maxGems <= 0 {
			return map[string]any{"error": "affordable"}
		}
		prof := s.profileInventory()
		gems := 0
		if it := prof.itemMap(GemsGUID); it != nil {
			gems = num(it["amount"])
		}
		if gems < maxGems {
			return map[string]any{"error": "affordable"}
		}
		// 客户端在“立即完成”确认框里已经展示了补齐金属所需的确切宝石数。
		// 这里按该金额扣费、消耗玩家现有金属，然后放置陷阱。
		bank := s.save("shop_bank.json")
		bank["gems"] = num(bank["gems"]) - maxGems
		_ = s.writeSave("shop_bank.json", bank)
		chargedGems = maxGems
		// 宝石补差等于把金属全额付清：教程岛记整笔花费，常规岛把余额清零。
		if cfg == TutorialIsland {
			cost = metal
		} else {
			all := s.save("islands_progress.json")
			p := obj(all[cfg])
			p["metal"] = 0
			all[cfg] = p
			_ = s.writeSave("islands_progress.json", all)
		}
	} else if cfg != TutorialIsland {
		all := s.save("islands_progress.json")
		p := obj(all[cfg])
		p["metal"] = metal - cost
		all[cfg] = p
		_ = s.writeSave("islands_progress.json", all)
	}
	level := 1
	if u := obj(s.save("upgrades.json")[configID]); num(u["level"]) > level {
		level = num(u["level"])
	}
	entry := map[string]any{"itemId": "camp-" + strconv.FormatInt(s.now().UnixNano(), 36), "configId": configID, "level": level, "boostLevel": 0, "metalPaid": cost, "campLayoutId": campID, "island": cfg, "placement": map[string]any{"positionX": num(placement["positionX"]), "positionY": num(placement["positionY"]), "itemDirection": num(placement["itemDirection"])}}
	camp := s.save("camp_items.json")
	camp[campID] = append(arr(camp[campID]), entry)
	_ = s.writeSave("camp_items.json", camp)
	prof := s.profileInventory()
	changed := []any{map[string]any{"$type": "Fishlabs.MetaGame.CampItem, Assembly-CSharp", "itemId": entry["itemId"], "configId": configID, "level": level, "boostLevel": 0, "campLayoutId": campID, "placement": entry["placement"], "runningJob": nil}}
	if chargedGems > 0 {
		if it := prof.itemMap(GemsGUID); it != nil {
			changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.InventoryItem, Assembly-CSharp", "level": it["level"], "boostLevel": 0, "configId": GemsGUID, "itemId": GemsGUID, "amount": it["amount"], "cardsAmount": 0})
		}
	}
	if it := prof.itemMap(MetalGUID); it != nil {
		changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.InventoryItem, Assembly-CSharp", "level": it["level"], "boostLevel": 0, "configId": MetalGUID, "itemId": MetalGUID, "amount": it["amount"], "cardsAmount": 0})
	}
	// 放置后强制刷新完整档案：在这个客户端版本里，
	// 只回 changedItems 不足以刷新货币 UI。
	return map[string]any{"changedItems": changed, "removedItems": []any{}, "worker": map[string]any{"workers": s.workerList()}, "counter": map[string]any{"countersAsList": []any{map[string]any{"type": "ZOMBIES_KILLED", "value": num(s.save("bonus_box.json")["kills"])}}}, "playerProfileVersion": 0}
}

// SellCamp 出售营地物品，按当前建造价返还资源。
func (s *Store) SellCamp(item string) map[string]any {
	camp := s.save("camp_items.json")
	var sold map[string]any
	for k, v := range camp {
		list := arr(v)
		kept := []any{}
		for _, x := range list {
			e := obj(x)
			if str(e["itemId"]) == item && sold == nil {
				sold = e
				continue
			}
			kept = append(kept, x)
		}
		camp[k] = kept
	}
	if sold == nil {
		return map[string]any{"error": "notfound"}
	}
	cfg := s.CurrentIsland()
	all := s.save("islands_progress.json")
	p := obj(all[cfg])
	refund := num(sold["metalPaid"])
	// 营地出售价按当前建造价计算，而不是该物品放置时记录的价格。
	// Thrasher 尤其明显：UI 出售价 1000，而旧放置记录只存了 500。
	if str(sold["configId"]) == ThrasherGUID {
		refund = 1000
	}
	if refund == 0 {
		refund = 200
	}
	p["metal"] = num(p["metal"]) + refund
	all[cfg] = p
	_ = s.writeSave("islands_progress.json", all)
	_ = s.writeSave("camp_items.json", camp)
	prof := s.profileInventory()
	changed := []any{}
	if it := prof.itemMap(MetalGUID); it != nil {
		changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.InventoryItem, Assembly-CSharp", "level": it["level"], "boostLevel": 0, "configId": MetalGUID, "itemId": MetalGUID, "amount": it["amount"], "cardsAmount": 0})
	}
	return s.itemReward(nil, changed, []any{item})
}

// BoostCamp 处理营地物品升级（客户端叫 boost）。instant=false 开始计时升级，
// instant=true 立即完成（教程有 1 次免费额度，否则扣宝石）。
//
// **升级需要时间**：客户端 BaseGameItem.IsUpgrading => RunningJob != null，
// 完成时刻 = StartUpgradeTime + RunningJob.GetConfig(this).CalculateFinishTime(this)，
// 对营地物品取 BoostUpgradeConfigs[Rarity].FinishTimeInMinutes
// （普通/稀有/史诗/传说 = 30/60/120/240 分钟，见 server/camp_upgrade.json）。
//
// 早先这里直接 hit["boostLevel"]++ 并把 runningJob 恒置 nil，
// 于是客户端认为没有升级任务，表现为「升级不需要时间，直接就好了」。
// 现在：等级要等计时结束才 +1（见 finishCampUpgrades），此处只挂任务。
func (s *Store) BoostCamp(item string, instant bool) map[string]any {
	camp := s.save("camp_items.json")
	var hit map[string]any
	var layout string
	for k, v := range camp {
		for _, x := range arr(v) {
			if str(obj(x)["itemId"]) == item {
				hit = obj(x)
				layout = k
			}
		}
	}
	if hit == nil {
		return map[string]any{"error": "notfound"}
	}
	up := s.Data.CampUpgrades
	maxLevel := up.MaxLevel()

	// ---- instantFinish=true：立即完成（教程免费额度 / 扣宝石）----
	//
	// 客户端 RequestQuickFinishCampItem → BoostCampItem(isInstantFinish: true)
	// 走的就是这条分支。判定链（PlayerProfile.CheckIfCanReqQuickFinishCampItem）：
	//   if (item.IsUpgrading && !Costs.IsAffordable())
	//       if (Tutorial.IsTutorialActive) {
	//           used = ServerSavegame.GetInt("FreeBoostsUsed", 0)
	//           if (used < GlobalTutorialConfig.FreeInstantBoostCount /* =1 */)
	//               → NoError（免费完成）
	//       }
	// 也就是说**免费额度只在「升级进行中且宝石不够」时生效**。
	// 服务端曾完全忽略 instantFinish，客户端点了"免费跳过"却拿到未完成的箱子，
	// 表现就是「无法免费跳过」。
	if instant {
		return s.finishCampInstant(hit, layout, camp, up)
	}

	// ---- 普通升级：挂计时任务 ----
	// 同一件设施不能重复开始升级。
	if hit["runningJob"] != nil {
		return map[string]any{"error": "busy"}
	}
	if num(hit["boostLevel"]) >= maxLevel {
		return map[string]any{"error": "maxLevel"}
	}
	// 没有时长表就不能让升级"立刻完成"——那正是要修的 bug。
	rarity := s.itemRarity(str(hit["configId"]))
	if up.FinishMinutes(rarity) <= 0 {
		return map[string]any{"error": "noUpgradeTime"}
	}

	cfg := s.CurrentIsland()
	all := s.save("islands_progress.json")
	p := obj(all[cfg])
	cost := 100
	if num(p["metal"]) < cost {
		return map[string]any{"error": "affordable"}
	}
	p["metal"] = num(p["metal"]) - cost
	all[cfg] = p
	// 只挂任务，不动 boostLevel；等级由 finishCampUpgrades 在计时结束后 +1。
	//
	// **startTime 必须是 RFC1123 GMT 格式**（如 "Sat, 29 Nov 2026 04:19:58 GMT"）。
	// 客户端 Job.StartTime 虽然没有字段级 [JsonConverter]，但 Json.cs 把
	// HttpDateTimeConvertor 注册成了**全局**转换器，于是它走：
	//   DateTime.ParseExact(text, RFC1123Pattern, en-US, AdjustToUniversal | AssumeUniversal)
	// 解析失败被 catch 吞掉，字段保持默认值 DateTime.MinValue →
	// UpgradeFinishTime = MinValue + 30min，远早于 ServerTime →
	// UpgradeTimeLeft 返回 TimeSpan.Zero，界面显示「耗时 0 秒」。
	// 用 RFC3339Nano（"…T04:19:58.99Z"）就会踩这个坑。
	hit["runningJob"] = map[string]any{
		"startTime":     fmtGMT(s.now().UnixMilli()),
		"targetLevel":   num(hit["boostLevel"]) + 1,
		"instantFinish": false,
	}
	_ = s.writeSave("islands_progress.json", all)
	_ = s.writeSave("camp_items.json", camp)
	changed := []any{map[string]any{"$type": "Fishlabs.MetaGame.CampItem, Assembly-CSharp", "itemId": hit["itemId"], "configId": hit["configId"], "level": hit["level"], "boostLevel": hit["boostLevel"], "campLayoutId": layout, "placement": hit["placement"], "runningJob": hit["runningJob"]}}
	prof := s.profileInventory()
	if it := prof.itemMap(MetalGUID); it != nil {
		changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.InventoryItem, Assembly-CSharp", "level": it["level"], "boostLevel": 0, "configId": MetalGUID, "itemId": MetalGUID, "amount": it["amount"], "cardsAmount": 0})
	}
	return s.itemReward(nil, changed, []any{})
}

// itemRarity 返回物品稀有度（升级时长按它取）。
func (s *Store) itemRarity(configID string) int {
	return s.Data.CampUpgrades.RarityOf(configID)
}

// FreeBoostsUsedKey 是客户端记录「已用掉几次免费立即完成」的存档键。
//
// 客户端 PlayerProfile.KeyFreeInstantBoostsUsed 就是这个字符串，
// 存在 clientSavegame 的 data 里（服务端原样存取）。
// 教程期免费额度 = GlobalTutorialConfig.FreeInstantBoostCount（原版 1 次）。
const FreeBoostsUsedKey = "FreeBoostsUsed"

// freeInstantBoostCount 是教程期免费立即完成次数（原版 GlobalTutorialConfig）。
const freeInstantBoostCount = 1

// finishCampInstant 立即完成营地升级：先试教程免费额度，否则扣宝石。
//
// 客户端只负责在 UI 上判断"能不能点"，真正扣费/消耗额度在服务端。
// 额度记在 clientSavegame 的 FreeBoostsUsed，与客户端同一本账。
func (s *Store) finishCampInstant(hit map[string]any, layout string, camp map[string]any, up *gamedata.CampUpgrades) map[string]any {
	cfg := s.CurrentIsland()
	all := s.save("islands_progress.json")
	p := obj(all[cfg])

	// 两种入口：
	//   a) 已有 runningJob（升级进行中）→ 直接完成它，不再扣金属；
	//   b) 没有 runningJob（想直接买满一级）→ 先按普通升级扣金属，再立即完成。
	//
	// 判空必须用 `hit["runningJob"] == nil`，不能用 obj()：
	// jsonx.Obj 对 nil 返回**空 map**（不是 nil），拿它判空会永远为 false，
	// 于是 targetLevel 取到 0、等级纹丝不动。
	hasJob := hit["runningJob"] != nil
	job := obj(hit["runningJob"])
	targetLevel := num(job["targetLevel"])
	if !hasJob {
		if num(hit["boostLevel"]) >= up.MaxLevel() {
			return map[string]any{"error": "maxLevel"}
		}
		const cost = 100
		if num(p["metal"]) < cost {
			return map[string]any{"error": "affordable"}
		}
		p["metal"] = num(p["metal"]) - cost
		targetLevel = num(hit["boostLevel"]) + 1
	} else if targetLevel <= num(hit["boostLevel"]) {
		// 任务里的目标等级不合法（存档被改坏）：按当前 +1 处理，避免"完成了但没升级"。
		targetLevel = num(hit["boostLevel"]) + 1
	}
	// 满级保护对两条入口都要生效。
	if targetLevel > up.MaxLevel() {
		return map[string]any{"error": "maxLevel"}
	}

	// 教程期免费额度：与客户端同一判据（IsTutorialActive && used < count）。
	chargedGems := 0
	usedFree := false
	if s.CurrentIsland() == TutorialIsland {
		sg := s.savegameData()
		used := num(sg[FreeBoostsUsedKey])
		if used < freeInstantBoostCount {
			sg[FreeBoostsUsedKey] = used + 1
			s.writeSavegameData(sg)
			usedFree = true
		}
	}
	if !usedFree {
		// 非免费：按「剩余分钟数」扣宝石，与客户端同一张曲线。
		//
		// 剩余时长的三种情形：
		//   a) 有 runningJob 且未到点 → 剩余毫秒折算分钟；
		//   b) 有 runningJob 但已过点   → 0 分钟，走下限 1 颗；
		//   c) 没有 runningJob（直接买满一级）→ 整段时长，不能按 1 分钟算，
		//      否则"直接立即完成"只要 1 颗宝石，等于白送。
		fullMinutes := up.FinishMinutes(s.itemRarity(str(hit["configId"])))
		remain := int64(0)
		if hasJob {
			if start, err := parseGMTTime(str(job["startTime"])); err == nil {
				remain = start.Add(time.Duration(fullMinutes*float64(time.Minute))).UnixMilli() - s.now().UnixMilli()
			}
		} else {
			remain = int64(fullMinutes * 60000)
		}
		if remain < 0 {
			remain = 0
		}
		mins := int((remain + 59999) / 60000)
		if mins < 1 {
			mins = 1
		}
		cost := 0
		if s.Data.GemCosts != nil {
			cost = s.Data.GemCosts.CostForCampMinutes(mins)
		}
		bank := s.save("shop_bank.json")
		if num(bank["gems"]) < cost {
			return map[string]any{"error": "affordable"}
		}
		bank["gems"] = num(bank["gems"]) - cost
		_ = s.writeSave("shop_bank.json", bank)
		chargedGems = cost
	}

	hit["boostLevel"] = targetLevel
	hit["runningJob"] = nil
	all[cfg] = p
	_ = s.writeSave("islands_progress.json", all)
	_ = s.writeSave("camp_items.json", camp)

	changed := []any{map[string]any{"$type": "Fishlabs.MetaGame.CampItem, Assembly-CSharp", "itemId": hit["itemId"], "configId": hit["configId"], "level": hit["level"], "boostLevel": hit["boostLevel"], "campLayoutId": layout, "placement": hit["placement"], "runningJob": nil}}
	prof := s.profileInventory()
	if it := prof.itemMap(MetalGUID); it != nil {
		changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.InventoryItem, Assembly-CSharp", "level": it["level"], "boostLevel": 0, "configId": MetalGUID, "itemId": MetalGUID, "amount": it["amount"], "cardsAmount": 0})
	}
	if chargedGems > 0 {
		if it := prof.itemMap(GemsGUID); it != nil {
			changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.InventoryItem, Assembly-CSharp", "level": it["level"], "boostLevel": 0, "configId": GemsGUID, "itemId": GemsGUID, "amount": it["amount"], "cardsAmount": 0})
		}
	}
	return s.itemReward(nil, changed, []any{})
}

// savegameData 读取 clientSavegame 的 data 段（客户端自由格式的键值）。
func (s *Store) savegameData() map[string]any {
	raw := s.save("savegame_" + s.playerID() + ".json")
	return obj(raw["data"])
}

// writeSavegameData 写回 clientSavegame 的 data 段，保留其它键。
func (s *Store) writeSavegameData(data map[string]any) {
	name := "savegame_" + s.playerID() + ".json"
	raw := s.save(name)
	raw["data"] = data
	_ = s.writeSave(name, raw)
}

// parseGMTTime 解析下发给客户端的时间串。
//
// 主格式是 RFC1123 GMT（fmtGMT 产出），因为客户端的 HttpDateTimeConvertor
// 只认这一种；RFC3339 只是兼容旧存档（早期版本误用过），新写入一律 RFC1123。
func parseGMTTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, errBadTime
	}
	if t, err := time.Parse("Mon, 02 Jan 2006 15:04:05 GMT", s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339Nano, s)
}

// errBadTime 表示时间串既不是 RFC1123 也不是 RFC3339。
var errBadTime = errors.New("bad time format")

// finishCampUpgrades 结算到期的营地升级：把 boostLevel 提到 targetLevel 并清掉 runningJob。
//
// 客户端只负责显示倒计时（UpgradeTimeLeft），**不会**通知服务端"升级完成"，
// 所以必须由服务端在读取档案时自行结算——与宝箱 openingTime 同理。
// 返回是否有改动。
func (s *Store) finishCampUpgrades() bool {
	up := s.Data.CampUpgrades
	if up == nil {
		return false
	}
	camp := s.save("camp_items.json")
	now := s.now()
	changed := false
	for _, v := range camp {
		for _, x := range arr(v) {
			e := obj(x)
			// 没有 runningJob 键的条目一律不碰：老存档里根本没有这个字段，
			// 给它补一个 nil 会污染 camp_items.json 并让 golden 快照漂移。
			if e["runningJob"] == nil {
				continue
			}
			job := obj(e["runningJob"])
			if job == nil {
				e["runningJob"] = nil
				changed = true
				continue
			}
			start, err := parseGMTTime(str(job["startTime"]))
			if err != nil {
				// 时间坏了就当没开始过，清掉避免永久卡住。
				e["runningJob"] = nil
				changed = true
				continue
			}
			minutes := up.FinishMinutes(s.itemRarity(str(e["configId"])))
			if minutes <= 0 {
				continue
			}
			if now.Before(start.Add(time.Duration(minutes * float64(time.Minute)))) {
				continue // 还没到点
			}
			target := num(job["targetLevel"])
			if target > num(e["boostLevel"]) {
				e["boostLevel"] = target
			}
			e["runningJob"] = nil
			changed = true
		}
	}
	if changed {
		_ = s.writeSave("camp_items.json", camp)
		applog.Event("camp.upgrade_finished")
	}
	return changed
}

// CancelCamp 取消正在进行的建造/升级：清掉 runningJob（不返还资源）。
//
// 客户端点「取消」后会调这里，然后重新拉档案；如果不清 runningJob，
// 客户端仍认为升级在进行中，进度条会继续走到完成并自行 +1 级。
func (s *Store) CancelCamp(item string) map[string]any {
	camp := s.save("camp_items.json")
	var hit map[string]any
	var layout string
	for k, v := range camp {
		for _, x := range arr(v) {
			if str(obj(x)["itemId"]) == item {
				hit = obj(x)
				layout = k
			}
		}
	}
	if hit == nil {
		return s.EmptyTransaction()
	}
	if hit["runningJob"] != nil {
		hit["runningJob"] = nil
		_ = s.writeSave("camp_items.json", camp)
	}
	return s.itemReward(nil, []any{map[string]any{"$type": "Fishlabs.MetaGame.CampItem, Assembly-CSharp", "itemId": hit["itemId"], "configId": hit["configId"], "level": hit["level"], "boostLevel": hit["boostLevel"], "campLayoutId": layout, "placement": hit["placement"], "runningJob": nil}}, []any{})
}

// UpgradeItem 按 upgrade_costs 升级背包物品（扣材料、提升 level）。
//
// 两条不变量（2026-10-25 修复，都有客户端代码作依据）：
//
//  1. 消耗只记在 upgrades.json 的 spentCards/spentCoins 上。buildInventory 先并入
//     shop_bank 的物品与金币、再扣掉这两项，所以这里**不能再改 shop_bank**，
//     否则一次升级扣两倍的卡牌与金币（实测 6 卡/80 币的升级扣了 12 卡/160 币）。
//  2. 响应里的 playerProfileResponse 必须是整份档案。客户端
//     PlayerProfileRemote.UpgradeInventoryItem/UpgradeGachaCard 会把它交给
//     PlayerProfile.UpdateFrom(PlayerState)，而 PlayerState.UpdateFrom 对
//     inventoryItems/campItems 走 MergeItemLists(默认 fullSync=true)：空对象
//     会把背包、营地、货币、岛状态全量清空（现象：升级后界面归零、收集 0/63）。
func (s *Store) UpgradeItem(configID string) map[string]any {
	prof := s.profileInventory()
	it := prof.itemMap(configID)
	if it == nil {
		return map[string]any{"error": "notfound"}
	}
	level := num(it["level"])
	var def *gamedata.UpgradeItem
	if s.Data.Upgrades != nil {
		def = s.Data.Upgrades.Items[configID]
	}
	if def == nil || len(def.Levels) == 0 {
		return map[string]any{"error": "notfound"}
	}
	idx := level
	if idx >= len(def.Levels) {
		idx = len(def.Levels) - 1
	}
	cost := def.LevelCost(idx)
	cards := cost.Cards
	coins := cost.Coins
	if num(it["cardsAmount"]) < cards || num(prof.itemMap(CoinGUID)["amount"]) < coins {
		return map[string]any{"error": "affordable"}
	}
	// 只写升级账本；shop_bank 不动（见函数注释第 1 条）。
	up := s.save("upgrades.json")
	prev := obj(up[configID])
	up[configID] = map[string]any{"level": level + 1, "spentCards": num(prev["spentCards"]) + cards, "spentCoins": num(prev["spentCoins"]) + coins}
	_ = s.writeSave("upgrades.json", up)
	prof2 := s.profileInventory()
	changed := []any{}
	if x := prof2.itemMap(configID); x != nil {
		changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.InventoryItem, Assembly-CSharp", "level": x["level"], "boostLevel": 0, "configId": configID, "itemId": configID, "amount": x["amount"], "cardsAmount": x["cardsAmount"]})
	}
	if x := prof2.itemMap(CoinGUID); x != nil {
		changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.InventoryItem, Assembly-CSharp", "level": 0, "boostLevel": 0, "configId": CoinGUID, "itemId": CoinGUID, "amount": x["amount"], "cardsAmount": 0})
	}
	return map[string]any{"itemTransactionResponse": s.itemReward(nil, changed, []any{}), "playerProfileResponse": s.Profile()}
}

// UpdateLayout 更新营地布局坐标（只改 placement）。
func (s *Store) UpdateLayout(campID string, placements []any) map[string]any {
	camp := s.save("camp_items.json")
	list := arr(camp[campID])
	for _, pv := range placements {
		p := obj(pv)
		for _, x := range list {
			e := obj(x)
			if str(e["itemId"]) == str(p["itemId"]) && p["placement"] != nil {
				e["placement"] = p["placement"]
			}
		}
	}
	_ = s.writeSave("camp_items.json", camp)
	changed := []any{}
	prof := s.profileInventory()
	for _, x := range list {
		e := obj(x)
		lv := num(e["level"])
		if it := prof.itemMap(str(e["configId"])); it != nil && num(it["level"]) > lv {
			lv = num(it["level"])
		}
		changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.CampItem, Assembly-CSharp", "itemId": e["itemId"], "configId": e["configId"], "level": lv, "boostLevel": num(e["boostLevel"]), "campLayoutId": campID, "placement": e["placement"], "runningJob": nil})
	}
	return s.itemReward(nil, changed, []any{})
}

// tutorialStarterTraps 是教程岛的预置摆件，与客户端资产
// IslandConfig.starterTraps 逐项一致（Assets/GameDesign/Islands/Island_Tutorial/
// Island_GameEntry.asset）：
//
//	[0] Trap_AutoTurret  Level 1  PosX=25 PosZ=46 Rotation=270
//	[1] Trap_AutoTurret  Level 1  PosX=22 PosZ=40 Rotation=270
//
// 为什么必须由服务端下发：客户端**没有任何代码读取** IslandConfig.StarterTraps
// （全仓只有 IslandConfig.cs 里的字段声明），场景里的炮塔只来自
// GS_TrapPlacing.PlacePlayerSavedBuildable 读 PlayerProfile.Camp 的 campItems。
// 也就是说预置摆件是**服务端职责**，服务端不写 camp_items 玩家就永远看不到，
// H02「建造自动炮塔」关开局本该有两台炮塔、实际却是空的。
//
// metalPaid 记 0：预置件不占玩家的金属账（教程岛金属由 H01–H04 奖励驱动，
// metalAmount 会减掉 metalPaid 合计，写 200/700 等于凭空扣玩家一笔）。
var tutorialStarterTraps = []struct {
	configID              string // 物品 configId
	level                 int    // 初始等级
	posX, posY, direction int    // 资产 StarterTrapData.Placement
}{
	{TurretGUID, 1, 25, 46, 270},
	{TurretGUID, 1, 22, 40, 270},
}

// ensureTutorialStarterTraps 在教程岛首次进入时预置两台自动炮塔。
//
// 幂等：按 (island, configId, positionX, positionY) 判重，重复调用不会重复追加。
// 已有玩家自建摆件时也不覆盖——只在预置位缺件时补齐。
//
// **layout 键必须是战斗场景 GUID，不是 campLocation**：
// 客户端 GS_TrapPlacing.PlacePlayerSavedBuildable 取的是
// `LevelInstance.GetCurrentLevelGUID()`（= 当前战斗场景），拿它去
// `PlayerProfile.Camp.GetCampItems(currentLevelGUID)` 查摆件。
// 教程 7 场战斗共用场景 c95d38a3…（Island_GameEntry_H01..H07 的 Scene 字段全部
// 指向它），所以预置炮塔只有挂在 c95d38a3… 下、进入战斗时才被读到。
// 曾误用 campLocation（967a113b…）：服务端"写进去了"，玩家在 H02 看到的是空营地
// ——存档里有 2 台炮塔，客户端按场景 GUID 查却是 0 条。
func (s *Store) ensureTutorialStarterTraps() {
	layout := tutorialScene
	if layout == "" {
		return
	}
	camp := s.save("camp_items.json")
	list := arr(camp[layout])

	// 已存在的预置位坐标集合：判定"该位是否已经有东西"，与是谁放的无关。
	occupied := map[string]bool{}
	for _, x := range list {
		e := obj(x)
		if str(e["island"]) != TutorialIsland {
			continue
		}
		p := obj(e["placement"])
		occupied[strconv.Itoa(num(p["positionX"]))+"x"+strconv.Itoa(num(p["positionY"]))] = true
	}

	changed := false
	for _, t := range tutorialStarterTraps {
		key := strconv.Itoa(t.posX) + "x" + strconv.Itoa(t.posY)
		if occupied[key] {
			continue
		}
		list = append(list, map[string]any{
			// itemId 必须**确定性**：它既是存档主键，也是黄金样本的比对字段。
			// 用时间戳会让同一次逻辑产出不同的 id，快照测试每次都要重录。
			// 预置件位置固定，用 "camp-starter-<x>-<y>" 天然唯一且可复现。
			"itemId":     "camp-starter-" + strconv.Itoa(t.posX) + "-" + strconv.Itoa(t.posY),
			"configId":   t.configID,
			"level":      t.level,
			"boostLevel": 0,
			// 预置件不扣玩家金属，见上面对 metalPaid 的说明。
			"metalPaid":    0,
			"campLayoutId": layout,
			"island":       TutorialIsland,
			"placement": map[string]any{
				"positionX": t.posX, "positionY": t.posY, "itemDirection": t.direction,
			},
		})
		changed = true
	}
	if !changed {
		return
	}
	camp[layout] = list
	_ = s.writeSave("camp_items.json", camp)
	applog.Event("island.startertraps", "island", TutorialIsland, "layout", layout, "count", len(list))
}
