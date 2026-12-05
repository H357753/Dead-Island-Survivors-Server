// 本文件负责 Profile 的背包与货币账本：把存档里的各种来源合并成
// 客户端 inventoryItems，并单独计算金币/宝石/金属的绝对余额。
//
// 这里是纯内存计算，不落盘；输入全部来自 profileView 的快照。
package game

import "sort"

// itemStack 是背包里某个 configId 的堆叠状态。
//
// level 取所有来源的最大值（升级记录、银行物品、基础解锁各说各的），
// amount/cards 累加；升级消耗的卡牌在合并完成后扣减。
type itemStack struct {
	level  int
	amount int
	cards  int
}

// inventory 是单次 Profile 组装期间的可变背包账本，键为 item configId。
type inventory struct {
	byGUID map[string]*itemStack
}

// newInventory 创建空账本。
func newInventory() *inventory {
	return &inventory{byGUID: make(map[string]*itemStack, 24)}
}

// add 并入一件物品：等级取较大值，数量与卡牌累加，空 guid 忽略。
//
// 基础解锁、教程宝箱、成就奖励、银行物品都走这一条路径，
// 保证“同一物品多来源”时的合并规则只有一处。
func (inv *inventory) add(guid string, level, amount, cards int) {
	if guid == "" {
		return
	}
	st := inv.mustGet(guid)
	if level > st.level {
		st.level = level
	}
	st.amount += amount
	st.cards += cards
}

// levelUp 只提升等级，不新增数量。
func (inv *inventory) levelUp(guid string, level int) {
	st := inv.mustGet(guid)
	if level > st.level {
		st.level = level
	}
}

// spendCards 扣减升级消耗的卡牌，下限 0。
func (inv *inventory) spendCards(guid string, cards int) {
	st := inv.mustGet(guid)
	st.cards = max(0, st.cards-cards)
}

// setAmount 用绝对账本覆盖数量（货币专用：宝箱/成就可能先加过一次，最终以总额为准）。
func (inv *inventory) setAmount(guid string, amount int) {
	if st := inv.byGUID[guid]; st != nil {
		st.amount = amount
	}
}

// stack 返回某物品的堆叠副本；不存在时 ok=false。
func (inv *inventory) stack(guid string) (itemStack, bool) {
	if st := inv.byGUID[guid]; st != nil {
		return *st, true
	}
	return itemStack{}, false
}

// balance 返回某物品的绝对数量，不存在按 0。
//
// 商店判断"钱够不够"用它：账本已合并基础值、银行增量与升级扣减，
// 不能拿 shop_bank 的增量当余额。
func (inv *inventory) balance(guid string) int {
	if st := inv.byGUID[guid]; st != nil {
		return st.amount
	}
	return 0
}

// mustGet 取出或创建堆叠（内部使用，guid 已保证非空）。
func (inv *inventory) mustGet(guid string) *itemStack {
	st := inv.byGUID[guid]
	if st == nil {
		st = &itemStack{}
		inv.byGUID[guid] = st
	}
	return st
}

// itemMap 返回与 Profile.inventoryItems 同形的条目；不存在返回 nil。
//
// 业务代码（商店/营地/成就）读余额或等级时用它，避免为了一个数字先组装整份
// Profile 再从响应 JSON 里反查。level 与输出规则一致：0 级但有卡牌时显示 1 级。
func (inv *inventory) itemMap(guid string) map[string]any {
	st, ok := inv.stack(guid)
	if !ok {
		return nil
	}
	level := st.level
	if level == 0 && st.cards > 0 {
		level = 1
	}
	return map[string]any{
		"level": level, "boostLevel": 0,
		"configId": guid, "itemId": guid,
		"amount": st.amount, "cardsAmount": st.cards,
	}
}

// list 输出客户端的 inventoryItems 数组。
//
// 按 configId 排序保证响应稳定；条目形状见 itemMap（有卡牌无等级按 1 级展示，
// 客户端用 level 0 表示“未解锁”，而卡牌本身代表已拥有）。
func (inv *inventory) list() []any {
	keys := make([]string, 0, len(inv.byGUID))
	for k := range inv.byGUID {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, inv.itemMap(k))
	}
	return out
}

// 金币账本的常量与数据表。
const (
	// profileStartingCoins 是非教程岛的基础金币（教程岛从 0 开始）。
	profileStartingCoins = 50
)

// tutorialMissionCoins 是教程岛各阶段通关奖励的金币。
// 阶段从 2 开始有奖励，1 阶段没有；数值来自原版任务配置。
var tutorialMissionCoins = map[int]int{2: 50, 3: 50, 4: 50, 5: 65, 6: 75, 7: 75}

// coinSources 是金币账本的输入项。
//
// 金币是绝对余额而不是增量：基础值 + 教程宝箱 + 任务奖励 + 各岛结余
// + 银行余额 − 升级花费。把它显式列出来，避免再散落在组装函数的循环里。
type coinSources struct {
	Tutorial     bool // 教程岛不发基础 50 金币
	Stage        int  // 教程岛阶段
	BoxCoins     int  // 已开教程宝箱的金币
	IslandCoins  int  // 各岛进度里的 coins 之和
	BankCoins    int  // shop_bank.json 的 coins
	UpgradeSpent int  // 升级累计花费的金币
}

// total 返回不低于 0 的金币余额。
//
// **金币不走 stage 折算**：WinTutorial 通过 grantRewards 把任务奖励的金币
// 直接写进 shop_bank.coins（真实到账），这里只能读绝对余额。
// 曾经额外叠加 missionCoinsThrough(stage)，等于把同一笔金币发两次——
// stage=3 时会凭空多出 H02 的 50，与 bank 里的实际值对不上。
func (c coinSources) total() int {
	coins := 0
	if !c.Tutorial {
		coins = profileStartingCoins
	}
	coins += c.BoxCoins + c.IslandCoins + c.BankCoins - c.UpgradeSpent
	return max(0, coins)
}

// missionCoinsThrough 返回教程阶段 2..stage-1 的任务金币奖励合计。
// 缺失阶段按 0 处理（阶段 1 本身没有奖励）。
func missionCoinsThrough(stage int) int {
	total := 0
	for st := 1; st < stage; st++ {
		total += tutorialMissionCoins[st]
	}
	return total
}

// profileInventory 只组装背包账本，供业务读余额与等级。
//
// 与 Profile() 的区别：只读背包相关存档，不组装整份档案。
// 货币口径与档案完全一致（buildInventory 就是 Profile 的数据源）。
func (s *Store) profileInventory() *inventory {
	return s.newProfileView().buildInventory()
}

// buildInventory 组装背包与三条货币账本。
func (v *profileView) buildInventory() *inventory {
	inv := newInventory()
	// 客户端默认解锁的设施与英雄/武器。
	inv.add(BarricadeGUID, 1, 0, 0)
	inv.add(TurretGUID, 1, 0, 1)
	inv.add(HeroGUID, 1, 0, 0)
	inv.add(WeaponGUID, 1, 0, 0)

	metal := v.metalAmount()
	inv.add(MetalGUID, 0, metal, 0)

	boxCoins, boxExtras := v.tutorialBoxRewards()
	coins := v.coinBalance(boxCoins)
	inv.add(CoinGUID, 0, coins, 0)

	gems := v.gemsAmount()
	// 宝石余额是绝对账本。旧代码在 shop_bank 之上又叠加了基础值和通关奖励，
	// 导致服务端悄悄多出客户端看不到的宝石（反过来也一样）。
	if v.tutorialDone {
		inv.add(MarshandaGUID, 0, 0, 1)
		inv.add(KrisGUID, 0, 0, 1)
	}
	inv.add(GemsGUID, 0, gems, 0)

	if v.tutorial {
		if sv := v.tutorialSurvivors(); sv > 0 {
			inv.add(SurvivorsGUID, 0, sv, 0)
		}
	}
	inv.add(WorkerGUID, 1, 1, 0)

	// 教程宝箱的额外奖励（宝石/设施卡牌）。
	for guid, e := range boxExtras {
		inv.add(guid, 0, e.amount, e.cards)
	}

	// 银行物品：箱子定义本身不是背包物品，跳过（箱子的实例在 gachaBoxItems 里）。
	boxDefs := v.s.Data.Boxes
	for guid, val := range obj(v.bank["items"]) {
		if boxDefs != nil && boxDefs.Boxes[guid] != nil {
			continue
		}
		m := obj(val)
		inv.add(guid, num(m["level"]), num(m["amount"]), num(m["cards"]))
	}

	// 升级记录：提升等级并扣除已花费卡牌。
	for guid, val := range v.upgrades {
		m := obj(val)
		inv.levelUp(guid, num(m["level"]))
		inv.spendCards(guid, num(m["spentCards"]))
	}

	// 货币按绝对账本覆盖：宝箱/成就/银行可能都加过同种货币，
	// 以最终总额为准，避免重复计数。
	inv.setAmount(GemsGUID, gems)
	inv.setAmount(CoinGUID, coins)
	inv.setAmount(MetalGUID, metal)
	return inv
}

// tutorialBoxRewards 汇总教程箱的额外产出。
//
// **不再从硬编码表推算**：教程箱的奖励由 rollBoxRewards 在 FinishBox 时按
// box_data.json 的卡池/资源区间结算并直接入库，这里不需要再补一遍。
// 旧实现按 box_state.json 的 done 标记、用硬编码的 Coin/Extra 往金币账本与背包
// 里叠一份，与真实结算重复叠加，并且那些 Extra（宝石 5 / 火焰喷射器 / 炮塔）
// 在 box_data 里根本不存在——是凭空多出来的物品。
//
// 保留函数签名以维持 buildInventory 的账本结构（金币来源仍走 coinSources）。
func (v *profileView) tutorialBoxRewards() (coins int, extras map[string]itemStack) {
	return 0, map[string]itemStack{}
}

// coinBalance 计算金币绝对余额。
func (v *profileView) coinBalance(boxCoins int) int {
	islandCoins := 0
	for _, p := range v.progress {
		islandCoins += num(obj(p)["coins"])
	}
	spent := 0
	for _, u := range v.upgrades {
		spent += num(obj(u)["spentCoins"])
	}
	return coinSources{
		Tutorial:     v.tutorial,
		Stage:        v.stage,
		BoxCoins:     boxCoins,
		IslandCoins:  islandCoins,
		BankCoins:    num(v.bank["coins"]),
		UpgradeSpent: spent,
	}.total()
}

// metalAmount 返回当前岛金属余额。
//
// 教程岛的金属不是从 islands_progress 的 metal 字段读的——那个字段在教程流程里
// 永远不存在（教程岛不写 islands_progress），而且教程岛的金属完全由 H01–H04
// 通关奖励驱动。所以这里按 stage 折算：每通过一档就加上该档的金属奖励，再扣掉
// 玩家已经花在建造上的量，口径与金币账本（coinBalance）一致。
//
// 曾经这里对教程岛硬编码返回 0，导致 H01 打完拿到 900 金属（写进 shop_bank），
// 客户端看到的却永远是 0；H02 要求建造路障（200 金属），于是新手引导卡死在
// 第二步再也走不下去。
//
// **通关后不再折算**：教程岛一旦通关（island_finished=true），玩家已经出了引导
// 流程，金属应走常规账本（islands_progress.metal）。仍按 stage 折算会让终局存档
// 凭空多出几千金属（教程终局夹具就是这种情况）。
func (v *profileView) metalAmount() int {
	if !v.tutorial || v.tutorialDone {
		return max(0, num(v.curProg["metal"]))
	}
	metal := v.tutorialMetalThrough(v.stage) - v.tutorialSpentMetal
	return max(0, metal)
}

// tutorialMetalThrough 返回教程岛**已打完**各档累计发放的金属。
//
// **stage 语义**：`island_state.stage = N` 表示「下一场打第 N 场、已打完前 N-1 场」。
//
//	· 初始 stage=0 → 下一场 H01，无已打完 → 金属 0
//	· 打完 H01 → WinTutorial 写回 stage=2 → 下一场 H02，已打完 H01 → 900
//	· 打完 H02 → stage=3 → 已打完 H01,H02 → 1900
//
// 所以循环必须是 `st < stage`。曾写成 `st <= stage`（多算一档）：打完 H01 就
// 显示 1900 而非 900，「路障 200 + 炮塔 700 = 900 恰好花到 0」的设计失效。
//
// 每档的金属**优先读数据表** islands.json 的 tutorialStages[].rewards
// （面板「配置表 · 岛屿」改的就是它），缺失时才回落 tutorialHordeMetals。
// 这样面板改完数值，界面显示的余额会跟着变，不会出现"改了没反应"。
func (v *profileView) tutorialMetalThrough(stage int) int {
	rows := tutorialMissionsOf(v.def)
	metal := 0
	for st := 1; st < stage; st++ {
		amt := 0
		if st-1 < len(rows) {
			for _, r := range rows[st-1].rewards {
				if r.GUID == MetalGUID {
					amt += r.Amount
				}
			}
		}
		if amt == 0 {
			amt = tutorialHordeMetals[st] // 数据表缺失该档时的兜底
		}
		metal += amt
	}
	return metal
}

// gemsAmount 返回银行宝石余额，负数按 0 处理。
func (v *profileView) gemsAmount() int {
	gems := num(v.bank["gems"])
	if gems < 0 {
		gems = 0
	}
	return gems
}

// tutorialSurvivors 返回教程岛在阶段 5 之后逐阶段解锁的幸存者数量。
func (v *profileView) tutorialSurvivors() int { return tutorialSurvivorsFor(v.stage) }

// tutorialSurvivorsFor 按教程阶段折算已获救人数（H05 起每阶段 1 人）。
// 单独拆出来是因为换岛同步库存时手里只有阶段号，没有 profileView。
func tutorialSurvivorsFor(stage int) int {
	sv := 0
	for st := 5; st < stage; st++ {
		sv++
	}
	return sv
}

// tutorialCampLevel 按教程阶段折算营地等级（不依赖当前岛）。
//
// islandStates() 里那条教程岛记录在玩家已经离开教程岛时也要正确，
// 所以不能用 v.campLevel()——那个读的是 v.def / v.tutorial，指向当前岛。
func (v *profileView) tutorialCampLevel() int {
	return campStageIndexFor(v.tutorialDef(), tutorialSurvivorsFor(v.stage)) + 1
}

// tutorialMetalOf 按教程阶段折算可用金属（不依赖当前岛）。
//
// 与 v.metalAmount() 同口径，但读的是**教程岛自己的** def：
// v.def 在玩家离开教程岛后指向别的岛，用它查 tutorialStages 会拿错表。
func (v *profileView) tutorialMetalOf() int {
	if v.stage <= 0 {
		return 0
	}
	return max(0, tutorialMetalThroughIn(v.tutorialDef(), v.stage))
}

// tutorialDef 返回教程岛的定义（不依赖当前岛）。
func (v *profileView) tutorialDef() map[string]any {
	return obj(v.islands[TutorialIsland])
}

// tutorialMetalThroughIn 是 tutorialMetalThrough 的「指定 def」版本。
func tutorialMetalThroughIn(def map[string]any, stage int) int {
	rows := tutorialMissionsOf(def)
	metal := 0
	for st := 1; st < stage; st++ {
		amt := 0
		if st-1 < len(rows) {
			for _, r := range rows[st-1].rewards {
				if r.GUID == MetalGUID {
					amt += r.Amount
				}
			}
		}
		if amt == 0 {
			amt = tutorialHordeMetals[st] // 数据表缺失该档时的兜底
		}
		metal += amt
	}
	return metal
}
