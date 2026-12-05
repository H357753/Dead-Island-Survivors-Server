package panel

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestShopRowJSONFields 锁住商店页每行的字段名。
//
// 前端 pages/shop.js 直接按字段名渲染，改名或删字段不会有编译错误，只会让页面
// 静默少一列或读不到值；用反射把契约钉住，重构 struct 分组时不会漏。
func TestShopRowJSONFields(t *testing.T) {
	want := []string{
		"pack", "index", "guid", "productId", "name", "title", "catName", "note",
		"priceGems", "effectivePrice", "priceSource", "priceDetail", "priceEditable",
		"purchaseLimit", "dailyPurchaseLimit", "enabled", "discount", "targetOffer",
		"isActive", "isVisible", "canEnable", "enableHint", "purchased", "todayUsed",
		"grants",
		"cardId", "cardRarity", "cardOwned", "cardPerBuy", "cardUnitPrice",
	}
	got := jsonFieldNames(reflect.TypeOf(shopRow{}))
	sort.Strings(want)
	sort.Strings(got)
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("shopRow 字段变化（前端契约）\n got: %v\nwant: %v", got, want)
	}
}

// jsonFieldNames 递归展开嵌入结构，返回 JSON 键名（忽略 omitempty 等选项）。
func jsonFieldNames(t reflect.Type) []string {
	out := []string{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous {
			out = append(out, jsonFieldNames(f.Type)...)
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		out = append(out, strings.Split(tag, ",")[0])
	}
	return out
}
