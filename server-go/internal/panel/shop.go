// 本文件是面板的商店页：把 shop_data.json 的 211 个商品摊成可筛选、可改的列表。
//
// 价格有三套口径，与 game/itemPrice、game/shopTx.buyCard 一一对应：
//
//	卡牌商品  boosterCardPrices[rarity] × BoosterCardAmount(rarity, 当前持有张数)
//	单箱商品  box_data.json 当前岛档位的 priceGems（shop_data 里的价会被覆盖）
//	其余商品  priceGems 原值
//
// 面板按来源分流：只有「原值」那一类开放改价，另两类给只读价与来源说明。
// 否则用户改了 priceGems 却发现扣费没变，比不给改更糟。
//
// 写 shop_data.json 走 gamedata.Update 定点改一个字段；该表在服务端是进程内
// 缓存，改完必须重启服务端才生效，响应里带 restartRequired 供前端提示。
package panel

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"di7d/server/internal/game"
	"di7d/server/internal/gamedata"
	"di7d/server/internal/jsonfile"
)

// shopPacks 是商品两类的键，顺序与 profile 下发时的扫描顺序一致：
// offers 是特价包，products 是常规商品。
var shopPacks = []string{"offers", "products"}

// shopCache 按 mtime 缓存商店表。
//
// 不能用 s.Game.Data.Shop：面板是旁路进程，Game 只在面板启动时加载一次，
// 而改价写的是文件。直接用 Game 的缓存会出现「写进去了、列表还是旧值」，
// 用户会以为没保存成功，再改一次又覆盖回旧价。
var shopCache struct {
	mu   sync.Mutex
	mod  time.Time
	shop *gamedata.Shop
}

// shopTable 读取 server/shop_data.json，文件没变就复用上次解出来的表。
func (s *Server) shopTable() *gamedata.Shop {
	path := filepath.Join(s.dataDir(), "shop_data.json")
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	shopCache.mu.Lock()
	defer shopCache.mu.Unlock()
	if shopCache.shop != nil && info.ModTime().Equal(shopCache.mod) {
		return shopCache.shop
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return shopCache.shop
	}
	var shop gamedata.Shop
	if err := json.Unmarshal(raw, &shop); err != nil {
		return shopCache.shop
	}
	shopCache.shop, shopCache.mod = &shop, info.ModTime()
	return &shop
}

// shopPriceSource 说明这一行的价格从哪来，前端据此决定能不能改。
type shopPriceSource string

const (
	priceFromGems  shopPriceSource = "gems"  // 直接读 priceGems，可改
	priceFromBox   shopPriceSource = "box"   // 箱子档位价，改 priceGems 无效
	priceFromCards shopPriceSource = "cards" // 卡牌四档单价 × 张数
	priceFromFree  shopPriceSource = "free"  // priceGems 为 0
)

type shopGrantView struct {
	Kind   string `json:"kind"` // gems / coins / metal / worker / box / item / card
	Label  string `json:"label"`
	GUID   string `json:"guid,omitempty"`
	Amount int    `json:"amount"`
	Cards  int    `json:"cards"`
}

// shopRow 是面板的一行商品。字段名就是前端契约（pages/shop.js 直接读 row.xxx），
// 分组只影响可读性，不改 JSON 形状。
//
// 卡牌列对非卡牌行恒为零值，也不能加 omitempty：卡牌 rarity=0（普通）会被
// 省略成 undefined，前端 shopCurrency 取不到就按宝石显示，金币卡会标错币种。
type shopRow struct {
	shopRowBase
	shopRowCard
	Grants []shopGrantView `json:"grants"`
}

// shopRowBase 是所有商品都有的列。
type shopRowBase struct {
	Pack      string `json:"pack"`
	Index     int    `json:"index"` // 在 offers/products 数组里的下标，写回时定位用
	GUID      string `json:"guid"`
	ProductID string `json:"productId"`
	Name      string `json:"name"`
	Title     string `json:"title"`
	CatName   string `json:"catName"`
	Note      string `json:"note"`

	PriceGems   int             `json:"priceGems"`
	Effective   int             `json:"effectivePrice"`
	Source      shopPriceSource `json:"priceSource"`
	PriceDetail string          `json:"priceDetail"`
	PriceEdit   bool            `json:"priceEditable"`

	PurchaseLimit int  `json:"purchaseLimit"`
	DailyLimit    int  `json:"dailyPurchaseLimit"`
	Enabled       bool `json:"enabled"`
	Discount      int  `json:"discount"`
	TargetOffer   bool `json:"targetOffer"`
	IsActive      int  `json:"isActive"`
	IsVisible     int  `json:"isVisible"`

	// CanEnable 表示「打开 enabled 真的会进 activeTargetedOffers」。
	// 判据是 gamedata.ShopItem.OfferVisible，与服务端下发礼包共用。
	CanEnable  bool   `json:"canEnable"`
	EnableHint string `json:"enableHint,omitempty"`

	Paid  int `json:"purchased"` // shop_purchases 里的累计次数
	Today int `json:"todayUsed"` // 今日已领（卡牌/免费箱）
}

// shopRowCard 只有卡牌商品有值：单张价、按持有量算出的张数与合计。
type shopRowCard struct {
	CardID  string `json:"cardId,omitempty"`
	Rarity  int    `json:"cardRarity"`
	Owned   int    `json:"cardOwned"`
	PerBuy  int    `json:"cardPerBuy"`
	UnitPay int    `json:"cardUnitPrice"`
}

type cardPriceRow struct {
	Rarity       int    `json:"rarity"`
	Label        string `json:"label"`
	Price        int    `json:"price"`
	Currency     string `json:"currency"`
	CurrencyName string `json:"currencyName"`
}

type shopStats struct {
	Total    int `json:"total"`
	Enabled  int `json:"enabled"`
	Offers   int `json:"offers"`
	Products int `json:"products"`
}

type shopView struct {
	Rows        []shopRow      `json:"rows"`
	CardPrices  []cardPriceRow `json:"cardPrices"`
	Stats       shopStats      `json:"stats"`
	IslandIndex int            `json:"islandIndex"`
	IslandName  string         `json:"islandName"`
}

// rarityLabels 直接复用收集品那份名表，不再写第二份字面量：
// 两处各写一遍时，改一次命名就会漏掉另一处（历史上「普通/通用」就是这么分叉的）。
var rarityLabels = collectibleRarityNames

func (s *Server) handleShop(w http.ResponseWriter, r *http.Request) {
	// 商品表按文件读，但箱子档位价与当前岛档位仍走 Game；两者都不可用时直接报错，
	// 不要在 shopSnapshot 里 nil 解引用。
	if s.shopTable() == nil || s.Game == nil || s.Game.Data == nil {
		writeErr(w, http.StatusServiceUnavailable, "商店数据或游戏数据未加载")
		return
	}
	respondData(w, http.StatusOK, s.shopSnapshot())
}

// shopSnapshot 组装整页数据：商品行 + 卡牌单价表 + 当前岛档位。
func (s *Server) shopSnapshot() shopView {
	shop := s.shopTable()
	catalog := s.itemCatalog()
	saves := s.savesDir()
	daily := jsonfile.ReadMap(filepath.Join(saves, "shop_daily.json"))
	purchases := jsonfile.ReadMap(filepath.Join(saves, "shop_purchases.json"))
	bank := jsonfile.ReadMap(filepath.Join(saves, "shop_bank.json"))
	bankItems := obj(bank["items"])
	dailyCards := obj(daily["cards"])
	dailyFree := obj(daily["freeBoxes"])

	islandID := s.currentIslandID()
	islandName, _ := s.islandMeta(islandID)
	boxIdx := s.Game.BoxIslandIndex()

	out := shopView{IslandIndex: boxIdx, IslandName: islandName}
	// 岛屿名与档位可能不同源：islandMeta 给展示名，BoxIslandIndex 是夹取后的实际档位。
	if islandName == "" {
		out.IslandName = islandID
	}

	for _, pack := range shopPacks {
		items := shopItems(shop, pack)
		for i := range items {
			it := &items[i]
			row := shopRow{shopRowBase: shopRowBase{
				Pack: pack, Index: i, GUID: it.GUID, ProductID: it.ProductID,
				Name: it.Name, Title: it.Title, CatName: it.CatName, Note: s.shopNoteText(it.Note),
				PriceGems: it.PriceGems, PurchaseLimit: it.PurchaseLimit,
				DailyLimit: it.DailyPurchaseLimit, Enabled: it.Enabled,
				Discount: it.Discount, TargetOffer: it.TargetOffer,
				IsActive: it.IsActive, IsVisible: it.IsVisible,
				Paid: num(purchases[it.GUID]),
			}}
			row.CanEnable, row.EnableHint = enableReady(it)
			// Title 为空时不要用配置名兜底：卡牌商品的 title 全是 null，
			// 前端会用发货清单里的卡牌中文名，兜底反而挡住了那个分支。
			row.Grants = shopGrants(it, catalog)

			// 卡牌：按稀有度查四档单价，再乘以按持有张数算出的发放张数。
			if cardID := it.ShopCard(); cardID != "" {
				owned := 0
				if m := obj(bankItems[cardID]); m != nil {
					owned = num(m["cards"])
				}
				rarity := 0
				for _, g := range it.Grants {
					if g.ShopCard == cardID {
						rarity = g.Rarity
					}
				}
				row.CardID, row.Rarity, row.Owned = cardID, rarity, owned
				row.PerBuy = gamedata.BoosterCardAmount(shop, rarity, owned)
				row.UnitPay = shop.BoosterCardPrices[strconv.Itoa(rarity)]
				row.Effective = row.UnitPay * row.PerBuy
				row.Source = priceFromCards
				row.PriceDetail = "单张 " + strconv.Itoa(row.UnitPay) + " × " + strconv.Itoa(row.PerBuy) + " 张"
				row.Today = num(dailyCards[cardID])
			} else {
				// 单箱按箱子档位价（见 game/itemPrice），其余读 priceGems。
				row.Source, row.Effective, row.PriceDetail, row.PriceEdit = s.bundlePriceView(it, boxIdx)
			}

			// 日限商品统一读 freeBoxes 计数：它与卡牌计数不会同时命中，
			// 真同时命中时以日限为准（保持旧实现的覆盖顺序）。
			if it.DailyPurchaseLimit > 0 {
				row.Today = num(dailyFree[it.GUID])
			}
			out.Rows = append(out.Rows, row)
		}
	}

	for r := 0; r <= 3; r++ {
		key := strconv.Itoa(r)
		cur := shop.BoosterCardCurrencies[key]
		out.CardPrices = append(out.CardPrices, cardPriceRow{
			Rarity: r, Label: rarityLabels[r], Price: shop.BoosterCardPrices[key],
			Currency: cur, CurrencyName: s.shopCurrencyName(cur),
		})
	}

	out.Stats = shopStats{Total: len(out.Rows), Offers: len(shop.Offers), Products: len(shop.Products)}
	for _, row := range out.Rows {
		if row.Enabled {
			out.Stats.Enabled++
		}
	}
	return out
}

// shopNoteText 把商品备注里的内部配置名换成玩家看得懂的说法。
//
// 源数据里 note 形如「内容: 1x GachaBox_Shop_Traps; 原价 199 Currency_Gems」：
// Currency_Gems 是货币的配置名，GachaBox_Shop_Traps 是箱子的配置名。
// 直接显示出来像一串乱码。这里只做展示层替换，写回时仍用原字段。
func (s *Server) shopNoteText(note string) string {
	if note == "" {
		return ""
	}
	out := strings.NewReplacer(
		"Currency_Gems", "钻石",
		"Currency_Coins", "金币",
		"Currency_Metal", "钢铁",
		"Currency_Survivors", "幸存者",
	).Replace(note)
	// 其余配置名（箱子、英雄、武器、消耗品、陷阱）一律按物品目录换中文名；
	// 查不到就保留原样，不编造译文。
	// 用正则取标识符，比按分隔符切更稳：源数据里它可能紧贴分号或数量。
	catalog := s.itemCatalog()
	byConfig := make(map[string]string, len(catalog))
	for _, row := range catalog {
		if row.Name != "" && row.Zh != "" {
			byConfig[row.Name] = row.Zh
		}
	}
	out = configNameRe.ReplaceAllStringFunc(out, func(tok string) string {
		if zh := byConfig[tok]; zh != "" {
			return zh
		}
		return tok
	})
	return out
}

// configNameRe 匹配源数据里出现的物品配置名（GachaBox_/Hero_/Weapon_/…）。
// 只认已知前缀，避免误伤普通英文单词。
var configNameRe = regexp.MustCompile(
	`(?:GachaBox|Hero|Weapon|Consumable|Trap|Special|Bundle|Building)_[A-Za-z0-9_.]+`)

// shopItems 取一类商品的可写副本：只读指针会导致后面按 index 定位时对不上。
func shopItems(shop *gamedata.Shop, pack string) []gamedata.ShopItem {
	if pack == "offers" {
		return shop.Offers
	}
	return shop.Products
}

// bundlePriceView 给出非卡牌商品的展示价、来源与可改性。
//
// 判据与 game 层 itemPrice 一一对应：单箱（且原价>0、非日限）按箱子档位价，
// 其余读 priceGems。这里不重新判断"哪套口径生效"，只按同一顺序展开。
func (s *Server) bundlePriceView(it *gamedata.ShopItem, boxIdx int) (shopPriceSource, int, string, bool) {
	if box, ok := it.SingleBox(); ok && it.PriceGems > 0 && it.DailyPurchaseLimit == 0 {
		if defs := s.Game.Data.Boxes; defs != nil {
			if b := defs.Boxes[box]; b != nil {
				if lv := b.LevelFor(boxIdx); lv != nil && lv.PriceGems > 0 {
					return priceFromBox, lv.PriceGems, "箱子档位价（岛序 " + strconv.Itoa(boxIdx) + "）", false
				}
			}
		}
	}
	// 免费商品同样能改价：非单箱商品直接按 priceGems 扣费，0 改成 100 就真收费。
	if it.PriceGems == 0 {
		return priceFromFree, 0, "免费", true
	}
	return priceFromGems, it.PriceGems, "价格字段", true
}

// shopGrants 把发货清单翻成中文：物品与箱子走 item_catalog，货币与工人硬编。
func shopGrants(it *gamedata.ShopItem, catalog map[string]itemRow) []shopGrantView {
	label := func(guid string) string {
		if row, ok := catalog[guid]; ok && row.Zh != "" {
			return row.Zh
		}
		return guid
	}
	out := make([]shopGrantView, 0, len(it.Grants))
	for _, g := range it.Grants {
		switch {
		case g.Gems != 0:
			out = append(out, shopGrantView{Kind: "gems", Label: "宝石", Amount: g.Gems})
		case g.Coins != 0:
			out = append(out, shopGrantView{Kind: "coins", Label: "金币", Amount: g.Coins})
		case g.Metal != 0:
			out = append(out, shopGrantView{Kind: "metal", Label: "钢铁", Amount: g.Metal})
		case g.Worker != 0:
			out = append(out, shopGrantView{Kind: "worker", Label: "建造工", Amount: g.Worker})
		case g.Box != "":
			out = append(out, shopGrantView{Kind: "box", Label: label(g.Box), GUID: g.Box, Amount: 1})
		case g.ShopCard != "":
			out = append(out, shopGrantView{Kind: "card", Label: label(g.ShopCard), GUID: g.ShopCard, Amount: 1})
		case g.Item != "":
			out = append(out, shopGrantView{Kind: "item", Label: label(g.Item), GUID: g.Item, Amount: g.Amount, Cards: g.NumCards})
		}
	}
	return out
}

// shopCurrencyName 把卡牌页的计价货币翻成中文。
//
// 货币 GUID 直接用 game 包的常量：这里再抄一遍字面量，改货币就是两处改。
func (s *Server) shopCurrencyName(guid string) string {
	switch guid {
	case game.CoinGUID:
		return "金币"
	case game.GemsGUID:
		return "宝石"
	}
	if row, ok := s.itemCatalog()[guid]; ok && row.Zh != "" {
		return row.Zh
	}
	return guid
}

// shopPatch 是一次改动。field 走白名单，value 按类型校验后再落盘。
type shopPatch struct {
	Pack   string          `json:"pack"`
	GUID   string          `json:"guid"`
	Field  string          `json:"field"`
	Rarity int             `json:"rarity"`
	Value  json.RawMessage `json:"value"`
}

func (s *Server) handleShopWrite(w http.ResponseWriter, r *http.Request) {
	if s.shopTable() == nil || s.Game == nil || s.Game.Data == nil {
		writeErr(w, http.StatusServiceUnavailable, "商店数据或游戏数据未加载")
		return
	}
	var p shopPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}

	path, value, err := s.resolveShopPatch(&p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "%v", err)
		return
	}

	file := filepath.Join(s.dataDir(), "shop_data.json")
	backup, err := s.backupFile(file)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := gamedata.Update(s.dataDir(), "shop_data.json", path, value); err != nil {
		// 部分商品在源文件里没有限购字段（shop_data 是生成物，字段并非全集）。
		if strings.Contains(err.Error(), "键不存在") {
			writeErr(w, http.StatusBadRequest, "这个商品在 shop_data.json 里没有该字段，无法修改")
			return
		}
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	// 商店表是进程内缓存，改完必须重启服务端才被读取。
	respondWrite(w, writeResult{
		Changed: map[string]any{"pack": p.Pack, "guid": p.GUID, "field": p.Field, "value": p.Value},
		Backup:  backup,
		Restart: true,
	})
}

// resolveShopPatch 把请求翻译成「JSON 路径 + 值」，只放行真正生效的字段。
//
// 价格只允许改 priceGems：箱子与卡牌的实际扣费另有来源，
// 面板已把它们标成只读；卡牌单价走 boosterCardPrices 单独一条。
func (s *Server) resolveShopPatch(p *shopPatch) ([]string, any, error) {
	shop := s.shopTable()
	if shop == nil {
		return nil, nil, shopErr("读不到 server/shop_data.json")
	}
	if p.Field == "boosterCardPrice" {
		if p.Rarity < 0 || p.Rarity > 3 {
			return nil, nil, errBadRarity
		}
		n, err := jsonInt(p.Value)
		if err != nil || n < 0 {
			return nil, nil, errBadPrice
		}
		key := strconv.Itoa(p.Rarity)
		if _, ok := shop.BoosterCardPrices[key]; !ok {
			return nil, nil, errBadRarity
		}
		return []string{"boosterCardPrices", key}, n, nil
	}

	pack := p.Pack
	if pack != "offers" && pack != "products" {
		return nil, nil, errBadPack
	}
	items := shopItems(shop, pack)
	idx := -1
	for i := range items {
		if items[i].GUID == p.GUID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, nil, errUnknownItem
	}

	switch p.Field {
	case "priceGems":
		if items[idx].ShopCard() != "" {
			return nil, nil, errCardPrice
		}
		if box, ok := items[idx].SingleBox(); ok && items[idx].PriceGems > 0 && items[idx].DailyPurchaseLimit == 0 {
			if defs := s.Game.Data.Boxes; defs != nil && defs.Boxes[box] != nil {
				return nil, nil, errBoxPrice
			}
		}
		n, err := jsonInt(p.Value)
		if err != nil || n < 0 {
			return nil, nil, errBadPrice
		}
		return []string{pack, strconv.Itoa(idx), "priceGems"}, n, nil
	case "purchaseLimit", "dailyPurchaseLimit":
		n, err := jsonInt(p.Value)
		if err != nil || n < 0 {
			return nil, nil, errBadPrice
		}
		return []string{pack, strconv.Itoa(idx), p.Field}, n, nil
	case "enabled":
		var b bool
		if err := json.Unmarshal(p.Value, &b); err != nil {
			return nil, nil, errBadPrice
		}
		// 打开前先确认这个开关真会生效：否则用户在面板上点开，
		// 服务端却因为 isActive/isVisible 为 0 依旧不下发，属于假动作。
		if b {
			if ok, hint := enableReady(&items[idx]); !ok {
				return nil, nil, shopErr(hint)
			}
		}
		return []string{pack, strconv.Itoa(idx), "enabled"}, b, nil
	case "isActive", "isVisible":
		var b bool
		if err := json.Unmarshal(p.Value, &b); err != nil {
			return nil, nil, errBadPrice
		}
		// 源文件里是 int 0/1，写成 true/false 会让 gamedata 反序列化失败。
		n := 0
		if b {
			n = 1
		}
		return []string{pack, strconv.Itoa(idx), p.Field}, n, nil
	}
	return nil, nil, errBadField
}

// enableReady 判断打开 enabled 后是否真的会进 activeTargetedOffers。
//
// 判据来自 gamedata.ShopItem.OfferVisible，与 game 层下发礼包时共用，
// 避免面板与协议各写一份条件后漂移。
func enableReady(it *gamedata.ShopItem) (bool, string) {
	switch {
	case !it.TargetOffer:
		return false, "不是定向礼包，服务端不读 enabled"
	case it.IsActive == 0:
		return false, "isActive=0，只开 enabled 不会下发；先把「活跃」打开"
	case it.IsVisible == 0:
		return false, "isVisible=0，只开 enabled 不会下发；先把「可见」打开"
	}
	return it.OfferVisible(), ""
}

func jsonInt(raw json.RawMessage) (int, error) {
	var n int
	if len(raw) == 0 {
		return 0, errBadPrice
	}
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, err
	}
	return n, nil
}

// 用固定文案而不是 fmt.Errorf：这些错误都直接回给页面，文案要能指导下一步。
var (
	errBadPack     = shopErr("pack 只能是 offers 或 products")
	errBadField    = shopErr("这个字段不允许从面板修改")
	errUnknownItem = shopErr("商品不存在")
	errBadRarity   = shopErr("稀有度只能是 0-3")
	errBadPrice    = shopErr("值必须是合法的非负整数或布尔")
	errCardPrice   = shopErr("卡牌商品按「单张价 × 张数」计价，请改上方卡牌单价表")
	errBoxPrice    = shopErr("单箱商品按箱子档位价扣费，改这里不生效；先改 box_data.json 的档位价")
)

type shopErr string

func (e shopErr) Error() string { return string(e) }
