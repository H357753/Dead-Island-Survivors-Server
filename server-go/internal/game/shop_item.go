// 本文件是商店的"商品视图 + 交易上下文"：把 shop_data 里散落的判据在
// 构造时算完，购买流程只读字段，不再反复解析 grants。
package game

import (
	"errors"
	"strconv"

	"di7d/server/internal/gamedata"
)

// 商店内部错误。对外仍是 {"error": "<code>"} 的字符串字段（客户端协议），
// 这里用 error 是为了让"成功"只有一种表示，不再拿空串当哨兵。
var (
	errShopAffordable    = errors.New("affordable")
	errShopAlreadyBought = errors.New("alreadyPurchased")
	errShopPurchaseLimit = errors.New("purchaseLimit")
)

// 立即完成开箱（花宝石）的内部错误码。
//
// 这两个都必须让开箱**失败**而不是放行：漏扣宝石等于白送，
// 而 gem_costs.json 缺失时更不能猜一个价。
//
// 用导出的字符串常量而不是 error 变量：native 层要按它分流成不同的
// HTTP errorCode，字符串是两端唯一的公共表示。
const (
	ErrInstantCostTableMissing = "instantCostTableMissing"
	ErrInstantNotAffordable    = "notAffordable"
)

// shopErrorResponse 把内部错误翻成协议响应。
func shopErrorResponse(err error) map[string]any {
	return map[string]any{"error": err.Error()}
}

// shopItem 是一件商品的可售视图。三个派生字段只在构造时算一次：
//
//	cardID     非空即卡牌商品：当日次数按卡牌 ID 记，费用在发放时按稀有度结算
//	dayLimited 按 dailyPurchaseLimit 每日限领，次数记 shop_daily.freeBoxes
//	price      本次购买应扣的宝石数（卡牌为 0，费用在发放时按张数算）
type shopItem struct {
	def        *gamedata.ShopItem
	cardID     string
	dayLimited bool
	price      int
}

// findShopItem 按 productId（guid 兜底）查找并派生商品视图；查不到返回 nil。
func (s *Store) findShopItem(product string) *shopItem {
	shop := s.Data.Shop
	if shop == nil {
		return nil
	}
	def, ok := shop.FindByProduct(product)
	if !ok {
		return nil
	}
	it := &shopItem{def: def, cardID: def.ShopCard()}
	// category=4 却没写 shopCard 时用商品 guid 当卡牌键：这是旧实现的回落，
	// 数据里 63 条卡牌全部写了 shopCard，保留只是为了不改变历史行为。
	if it.cardID == "" && def.Category == 4 {
		it.cardID = def.GUID
	}
	it.dayLimited = def.DailyPurchaseLimit > 0
	it.price = s.itemPrice(it)
	return it
}

// itemPrice 返回商品应扣的宝石价。
//
// 纯箱子商品按当前岛的 BoxLevelConfig.PriceInGems 定价，而不是条目里的
// priceGems（那是旧版 PurchaseRequirement 的残值，客户端显示的也是档位价）。
// 免费/每日限领商品不套档位价：GachaBox_Free 的档位价是占位值 9999。
func (s *Store) itemPrice(it *shopItem) int {
	def := it.def
	if it.dayLimited || def.PriceGems <= 0 {
		return def.PriceGems
	}
	box, ok := def.SingleBox()
	if !ok {
		return def.PriceGems
	}
	if boxes := s.Data.Boxes; boxes != nil {
		if b := boxes.Boxes[box]; b != nil {
			if lv := b.LevelFor(s.boxIslandIndex()); lv != nil && lv.PriceGems > 0 {
				return lv.PriceGems
			}
		}
	}
	return def.PriceGems
}

// checkDaily 校验当日次数：卡牌按卡牌 ID，每日限领按商品 guid。
func (it *shopItem) checkDaily(daily map[string]any) error {
	if it.cardID != "" && num(obj(daily["cards"])[it.cardID]) > 0 {
		return errShopAlreadyBought
	}
	if it.dayLimited && num(obj(daily["freeBoxes"])[it.def.GUID]) > 0 {
		return errShopAlreadyBought
	}
	return nil
}

// checkPurchaseLimit 校验永久限购次数。
func (it *shopItem) checkPurchaseLimit(purchases map[string]any) error {
	if limit := it.def.PurchaseLimit; limit > 0 && num(purchases[it.def.GUID]) >= limit {
		return errShopPurchaseLimit
	}
	return nil
}

// charge 扣掉商品本身的宝石价（卡牌为 0，费用在 buyCard 里按张数扣）。
func (it *shopItem) charge(tx *shopTx) error {
	if it.price <= 0 {
		return nil
	}
	if tx.balance(GemsGUID) < it.price {
		return errShopAffordable
	}
	tx.bank["gems"] = num(tx.bank["gems"]) - it.price
	return nil
}

// grant 按 grants 顺序发放。
//
// 用独立 if 而不是 switch：一条 grant 同时写了多个字段时会全部发放，
// 这是旧实现的语义，数据里的七种形态虽然互斥，但不能靠数据形状收窄行为。
func (it *shopItem) grant(tx *shopTx) error {
	for i := range it.def.Grants {
		g := &it.def.Grants[i]
		if g.Gems != 0 {
			tx.bank["gems"] = num(tx.bank["gems"]) + g.Gems
			tx.reward(GemsGUID, g.Gems, 0)
		}
		if g.Coins != 0 {
			tx.bank["coins"] = num(tx.bank["coins"]) + g.Coins
			tx.reward(CoinGUID, g.Coins, 0)
		}
		if g.Metal != 0 {
			// 钢铁是岛屿进度资源，提交时统一入岛，失败不留半笔。
			tx.metal += g.Metal
			tx.reward(MetalGUID, g.Metal, 0)
		}
		if g.ShopCard != "" {
			if err := tx.buyCard(g); err != nil {
				return err
			}
		}
		if g.Worker > 0 {
			tx.addWorker(g.Worker, g.Level)
		}
		if g.Item != "" {
			tx.addItem(g.Item, g.Amount, g.NumCards)
		}
		if g.Box != "" {
			tx.addBox(g.Box)
		}
	}
	return nil
}

// shopTx 是一次购买的可变状态：银行、背包视图、待发奖励与延后提交的副作用。
//
// 旧实现边发放边写盘（workers/boxes/钢材），一旦后面的卡牌费用不足就会
// 留下"工人上限涨了、钱没扣"的半笔交易；这里全部攒到 commit 一次落地。
type shopTx struct {
	s     *Store
	bank  map[string]any
	items map[string]any
	inv   *inventory // 扣费前的背包快照：卡牌费用按购买前余额判断

	rewards []any
	metal   int
	boxes   []string
	workers map[string]any
}

func (s *Store) newShopTx() *shopTx {
	bank := s.save("shop_bank.json")
	return &shopTx{
		s:     s,
		bank:  bank,
		items: bankItemMap(bank),
		inv:   s.profileInventory(),
	}
}

// balance 返回某物品在背包账本里的数量（含基础解锁与升级扣减）。
func (tx *shopTx) balance(guid string) int { return tx.inv.balance(guid) }

// item 取银行里的物品条目，并保证它挂在 items 上（obj 对缺失键返回新 map）。
func (tx *shopTx) item(guid string) map[string]any {
	cur := obj(tx.items[guid])
	tx.items[guid] = cur
	return cur
}

// reward 追加一条客户端奖励项；amount 与 numCards 按物品类型分工。
func (tx *shopTx) reward(guid string, amount, cards int) {
	tx.rewards = append(tx.rewards, map[string]any{
		"itemConfigId": guid, "amount": amount, "numCards": cards,
	})
}

// buyCard 结算卡牌：张数由稀有度与已持有张数决定，单价按稀有度查表。
func (tx *shopTx) buyCard(g *gamedata.Grant) error {
	cur := tx.item(g.ShopCard)
	amount := gamedata.BoosterCardAmount(tx.s.Data.Shop, g.Rarity, num(cur["cards"]))
	key := strconv.Itoa(g.Rarity)
	cost := tx.s.Data.Shop.BoosterCardPrices[key] * amount
	switch tx.s.Data.Shop.BoosterCardCurrencies[key] {
	case CoinGUID:
		if tx.balance(CoinGUID) < cost {
			return errShopAffordable
		}
		tx.bank["coins"] = num(tx.bank["coins"]) - cost
	case GemsGUID:
		if tx.balance(GemsGUID) < cost {
			return errShopAffordable
		}
		tx.bank["gems"] = num(tx.bank["gems"]) - cost
	default:
		// 未知货币按不可购买处理：宁可拒绝也不能白送。
		return errShopAffordable
	}
	cur["cards"] = num(cur["cards"]) + amount
	if num(cur["level"]) == 0 {
		cur["level"] = 1
	}
	tx.reward(g.ShopCard, 0, amount)
	return nil
}

// addWorker 只抬上限、不降级：count 与工人物品等级取与档位的较大值。
func (tx *shopTx) addWorker(n, level int) {
	offerLevel := max(1, level)
	if tx.workers == nil {
		tx.workers = tx.s.save("workers.json")
	}
	tx.workers["count"] = max(num(tx.workers["count"]), offerLevel)
	cur := tx.item(WorkerGUID)
	cur["amount"] = max(1, num(cur["amount"])) + n
	cur["level"] = max(num(cur["level"]), offerLevel)
	tx.reward(WorkerGUID, n, 0)
}

// addItem 累加普通物品的数量与卡牌张数。
func (tx *shopTx) addItem(guid string, amount, cards int) {
	cur := tx.item(guid)
	cur["amount"] = num(cur["amount"]) + amount
	cur["cards"] = num(cur["cards"]) + cards
	if num(cur["level"]) == 0 && cards > 0 {
		cur["level"] = 1
	}
	tx.reward(guid, amount, cards)
}

// addBox 登记一个待创建的箱子实例；itemId 带序号，必须在提交时按顺序创建。
func (tx *shopTx) addBox(configID string) {
	tx.boxes = append(tx.boxes, configID)
	tx.reward(configID, 1, 0)
}

// commit 一次性落盘：钢材、箱子、工人、银行。
func (tx *shopTx) commit() {
	if tx.metal != 0 {
		tx.s.addIslandMetal(tx.metal)
	}
	for _, cfg := range tx.boxes {
		tx.s.addBox(cfg)
	}
	if tx.workers != nil {
		_ = tx.s.writeSave("workers.json", tx.workers)
	}
	tx.bank["items"] = tx.items
	_ = tx.s.writeSave("shop_bank.json", tx.bank)
}

// bankItemMap 取 bank.items 并保证它是 bank 里的同一个对象。
//
// obj() 在键缺失时返回新 map，写完不挂回去就会静默丢失；这层收口
// 让所有调用点都不必再记着"末尾要 bank["items"] = items"。
func bankItemMap(bank map[string]any) map[string]any {
	items := obj(bank["items"])
	bank["items"] = items
	return items
}

// bankItem 取某个物品条目，不存在时建空条目并挂回 items。
func bankItem(bank map[string]any, guid string) map[string]any {
	items := bankItemMap(bank)
	cur := obj(items[guid])
	items[guid] = cur
	return cur
}
