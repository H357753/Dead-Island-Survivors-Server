package gamedata

// Shop 是商店商品表。offers 是特价包/礼包，products 是常规商品；
// 两者字段一致，服务端只按 guid 查找后按 grants 发货。
type Shop struct {
	Notes                 []string          `json:"_说明"`
	BoosterCardAmounts    []BoosterAmount   `json:"boosterCardAmounts"`
	BoosterCardPrices     map[string]int    `json:"boosterCardPrices"`
	BoosterCardCurrencies map[string]string `json:"boosterCardCurrencies"`
	Offers                []ShopItem        `json:"offers"`
	Products              []ShopItem        `json:"products"`
}

// BoosterAmount 是"按已拥有卡数分段的开包产出"。
type BoosterAmount struct {
	MinOwned  int `json:"minOwned"`
	MaxOwned  int `json:"maxOwned"`
	Common    int `json:"common"`
	Rare      int `json:"rare"`
	Epic      int `json:"epic"`
	Legendary int `json:"legendary"`
}

// ShopItem 是一个可购买项。
//
// grants 是发货清单：可能是货币、物品、卡牌、工人或箱子，
// 具体哪种由 grant 里的对应字段非零决定。
type ShopItem struct {
	Name               string  `json:"name"`
	Title              string  `json:"title"`
	ProductID          string  `json:"productId"`
	GUID               string  `json:"guid"`
	Category           int     `json:"category"`
	CatName            string  `json:"catName"`
	IsActive           int     `json:"isActive"`
	IsVisible          int     `json:"isVisible"`
	Order              int     `json:"order"`
	Discount           int     `json:"discount"`
	PurchaseLimit      int     `json:"purchaseLimit"`
	DailyPurchaseLimit int     `json:"dailyPurchaseLimit"`
	Enabled            bool    `json:"enabled"`
	PriceGems          int     `json:"priceGems"`
	Grants             []Grant `json:"grants"`
	Note               string  `json:"note"`
	TargetOffer        bool    `json:"targetOffer"`
}

// Grant 是一条发货内容。字段全部可空，按"哪个非零发哪个"解释；
// 一条 grant 里同时有多个字段时会全部发放，不是互斥的 switch。
type Grant struct {
	From     string `json:"_from"`
	Amount   int    `json:"amount"`
	Box      string `json:"box"`
	Coins    int    `json:"coins"`
	Gems     int    `json:"gems"`
	Item     string `json:"item"`
	Level    int    `json:"level"`
	Metal    int    `json:"metal"`
	NumCards int    `json:"numCards"`
	Rarity   int    `json:"rarity"`
	ShopCard string `json:"shopCard"`
	Worker   int    `json:"worker"`
}

// ShopCard 返回该商品发放的卡牌 ID（每日卡牌限购按它记账）。
func (it *ShopItem) ShopCard() string {
	for i := range it.Grants {
		if it.Grants[i].ShopCard != "" {
			return it.Grants[i].ShopCard
		}
	}
	return ""
}

// FindItem 按 guid 在两份清单里查找商品。
func (s *Shop) FindItem(guid string) (*ShopItem, bool) {
	for i := range s.Offers {
		if s.Offers[i].GUID == guid {
			return &s.Offers[i], true
		}
	}
	for i := range s.Products {
		if s.Products[i].GUID == guid {
			return &s.Products[i], true
		}
	}
	return nil, false
}

// FindByProduct 按 productId 查找商品，guid 作为兜底键。
//
// 客户端下单带的是 productId，服务端重放/调试时可能直接给 guid，
// 两条路径都在这里收口，调用方不必自己扫两遍。
func (s *Shop) FindByProduct(product string) (*ShopItem, bool) {
	if product == "" {
		return nil, false
	}
	for _, list := range [][]ShopItem{s.Offers, s.Products} {
		for i := range list {
			if list[i].ProductID == product || list[i].GUID == product {
				return &list[i], true
			}
		}
	}
	return nil, false
}

// SingleBox 返回"只发一个箱子"时那个箱子的 configId。
//
// 只有这种商品按箱子档位价收费；礼包里带货的箱子仍按礼包原价。
func (it *ShopItem) SingleBox() (string, bool) {
	if it == nil || len(it.Grants) != 1 {
		return "", false
	}
	if it.Grants[0].Box == "" {
		return "", false
	}
	return it.Grants[0].Box, true
}

// OfferVisible 表示定向礼包是否具备下发条件（不含 enabled 本身）。
//
// 面板要判断"打开 enabled 会不会真的生效"，服务端要判断"是否进
// activeTargetedOffers"，两边必须同一条判据，否则面板上的开关是假动作。
func (it *ShopItem) OfferVisible() bool {
	return it != nil && it.TargetOffer && it.IsActive != 0 && it.IsVisible != 0
}

// ActiveOffer 表示商品当前确实会下发给客户端。
func (it *ShopItem) ActiveOffer() bool {
	return it.OfferVisible() && it.Enabled
}

// BoosterCardAmount 计算 booster 卡按稀有度与已持有数量应发放的张数。
//
// 做成不依赖 Store 的纯函数：服务端扣费与面板展示必须同一份口径，
// 面板若自己抄一遍分段表，改了 boosterCardAmounts 就会对不上。
func BoosterCardAmount(shop *Shop, rarity, owned int) int {
	if rarity < 0 {
		rarity = 0
	}
	if rarity > 3 {
		rarity = 3
	}
	if shop != nil {
		for _, a := range shop.BoosterCardAmounts {
			if owned < a.MinOwned || owned > a.MaxOwned {
				continue
			}
			var n int
			switch rarity {
			case 0:
				n = a.Common
			case 1:
				n = a.Rare
			case 2:
				n = a.Epic
			case 3:
				n = a.Legendary
			}
			if n > 0 {
				return n
			}
		}
	}
	return 1
}
