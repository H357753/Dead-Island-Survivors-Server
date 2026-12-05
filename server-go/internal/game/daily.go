// 本文件是每日重置的唯一入口。
//
// 游戏有两条“按营业日”清零的状态：奖励箱当日次数、商店每日卡牌/免费箱。
// 营业日以北京时间 08:00 为界（见 shopDayKey）——这样即使宿主跑在 UTC，
// 重置时刻也和国内玩家的作息一致。
//
// 约定：
//   - 读路径（Profile / bonusState / shopDaily）只读，不再顺手写盘；
//   - 请求入口（native.Handler.Serve）统一调用 DailyTick()；
//   - 会消耗每日次数的写操作（开奖励箱、买礼包）自己也调一次，
//     保证不经 HTTP 的直接调用同样正确；
//   - DailyTick 在进程内按营业日缓存，同一天只做一次文件检查。
package game

import (
	"time"

	"di7d/server/internal/applog"
)

// gameZone 是游戏内所有"本地时间"的基准：营业日重置、夜间免袭击都按它算，
// 即使宿主进程跑在 UTC 时区，行为也与国内玩家的作息一致。
var gameZone = time.FixedZone("Asia/Shanghai", 8*60*60)

// shopDayZone 是 gameZone 的旧名，营业日逻辑仍在用。
var shopDayZone = gameZone

// shopDayKey 返回“营业日”键（北京时间 08:00 换日）。
//
// 例：UTC 2026-10-24 23:59 是北京时间 25 日 07:59，仍属 24 日营业日；
// UTC 2026-10-25 00:00 对应北京时间 25 日 08:00，进入 25 日营业日。
func shopDayKey(now time.Time) string {
	return now.In(shopDayZone).Add(-8 * time.Hour).Format("2006-01-02")
}

// DailyTick 执行每日重置：跨营业日时清零奖励箱当日次数与商店每日卡牌/免费箱。
//
// 幂等且廉价：同一营业日内重复调用只做一次内存比较。写盘失败时不缓存营业日，
// 下次请求会重试（重置本身幂等，重跑无副作用）。
func (s *Store) DailyTick() {
	s.dailyMu.Lock()
	defer s.dailyMu.Unlock()

	// 取时间放在锁内：跨 08:00 时并发调用者排队后会重新取到新营业日，
	// 不会被“先算好的旧 key”把状态重置回前一天。
	now := s.now()
	key := shopDayKey(now)
	if s.dailyKey == key {
		return
	}
	bonusChanged, errBonus := s.resetBonusDaily(key)
	shopChanged, errShop := s.resetShopDaily(key)
	if errBonus == nil && errShop == nil {
		s.dailyKey = key
		if bonusChanged || shopChanged {
			applog.Event("daily.tick", "day", key, "bonus", bonusChanged, "shop", shopChanged)
		}
	}
}

// resetBonusDaily 跨日时清零奖励箱当日次数；lastOpened 与累计击杀保留
// （击杀是跨日累计的进度，领取时才清零）。返回是否真的写了盘。
func (s *Store) resetBonusDaily(key string) (bool, error) {
	bonus := s.save("bonus_box.json")
	if str(bonus["openedDay"]) == key {
		return false, nil
	}
	bonus["openedDay"] = key
	bonus["openedToday"] = 0
	return true, s.writeSave("bonus_box.json", bonus)
}

// resetShopDaily 跨日时清空商店每日卡牌与免费箱领取记录。
func (s *Store) resetShopDaily(key string) (bool, error) {
	d := s.save("shop_daily.json")
	if str(d["day"]) == key {
		return false, nil
	}
	return true, s.writeSave("shop_daily.json", map[string]any{
		"day": key, "cards": map[string]any{}, "freeBoxes": map[string]any{},
	})
}
