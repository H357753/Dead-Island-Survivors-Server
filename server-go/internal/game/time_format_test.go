// 本文件锁定「下发给客户端的 DateTime 必须是 RFC1123 GMT」这条硬约束。
//
// 事故（2026-11-29 用户反馈"升级显示耗时 0 秒"）：
// 客户端 Json.cs:57 把 HttpDateTimeConvertor 注册成**全局** JsonConverter，
// 它读时间只认一种格式：
//
//	DateTime.ParseExact(text, RFC1123Pattern, en-US,
//	                    DateTimeStyles.AdjustToUniversal | DateTimeStyles.AssumeUniversal)
//
// 而且**解析失败被 catch 吞掉**，字段保持声明时的默认值。Job.StartTime 的默认值
// 是 DateTime.MinValue，于是：
//
//	UpgradeFinishTime = MinValue + 30min  →  远早于 Session.ServerTime
//	UpgradeTimeLeft   = TimeSpan.Zero     →  界面显示「耗时 0 秒」
//
// 同一个 bug 类此前已在事件栏踩过一次（events.go 的 timeStamp），
// 那次的表现是「服务端发了事件、事件栏一条都不显示」。所以这里不只测升级，
// 而是把所有下发的 DateTime 字段一起锁住。
package game

import (
	"regexp"
	"testing"
	"time"
)

// rfc1123GMT 是客户端唯一能解析的时间格式。
var rfc1123GMT = regexp.MustCompile(`^[A-Z][a-z]{2}, \d{2} [A-Z][a-z]{2} \d{4} \d{2}:\d{2}:\d{2} GMT$`)

// assertGMT 断言字符串是客户端能解析的 RFC1123 GMT。
func assertGMT(t *testing.T, field, s string) {
	t.Helper()
	if !rfc1123GMT.MatchString(s) {
		t.Fatalf("%s = %q 不是 RFC1123 GMT，客户端 HttpDateTimeConvertor 会把它"+
			"静默解析成 DateTime.MinValue（倒计时 0 秒 / 事件不显示）", field, s)
	}
	if _, err := time.Parse("Mon, 02 Jan 2006 15:04:05 GMT", s); err != nil {
		t.Fatalf("%s = %q 解析失败：%v", field, s, err)
	}
}

// TestBoostJobStartTimeIsRFC1123 锁定升级任务的 startTime 格式。
func TestBoostJobStartTimeIsRFC1123(t *testing.T) {
	g, item := boostTestStore(t)
	if res := g.BoostCamp(item, false); res["error"] != nil {
		t.Fatalf("BoostCamp 失败：%v", res["error"])
	}
	job := obj(g.campItemOf(item)["runningJob"])
	if job == nil {
		t.Fatal("没有挂 runningJob")
	}
	assertGMT(t, "runningJob.startTime", str(job["startTime"]))
}

// TestBoostJobStartTimeSurvivesRoundTrip 锁定「下发后能被按同一格式读回」。
//
// 这条防的是另一类退化：写入用 RFC1123、解析却还按 RFC3339，
// 那样 finishCampUpgrades 会把时间判成坏的、直接清掉任务（升级永远不完成）。
func TestBoostJobStartTimeSurvivesRoundTrip(t *testing.T) {
	g, item := boostTestStore(t)
	if res := g.BoostCamp(item, false); res["error"] != nil {
		t.Fatalf("BoostCamp 失败：%v", res["error"])
	}
	raw := str(obj(g.campItemOf(item)["runningJob"])["startTime"])
	parsed, err := parseGMTTime(raw)
	if err != nil {
		t.Fatalf("parseGMTTime(%q) 失败：%v——写入与解析的格式必须一致", raw, err)
	}
	if parsed.IsZero() {
		t.Fatalf("parseGMTTime(%q) 返回零值时间", raw)
	}
	// 与服务端当前时间相差不能太大（防止时区错位 8 小时）。
	if d := time.Since(parsed); d > time.Hour || d < -time.Hour {
		t.Fatalf("解析出的时间 %v 与现在相差 %v，疑似时区处理错误", parsed, d)
	}
}

// TestProfileDateFieldsAreRFC1123 锁定档案里所有 DateTime 字段的格式。
func TestProfileDateFieldsAreRFC1123(t *testing.T) {
	g := tutorialStore(t, 4) // 已打完 H03
	prof := g.Profile()

	// targetedOffers.timeLimitedOfferStartTimes 是 Dictionary<string,DateTime>
	for id, v := range obj(obj(prof["targetedOffers"])["timeLimitedOfferStartTimes"]) {
		assertGMT(t, "targetedOffers.timeLimitedOfferStartTimes["+id+"]", str(v))
	}
	// finishedIslands[].lastFinishedDate 是 DateTime
	for _, v := range arr(prof["finishedIslands"]) {
		if s := str(obj(v)["lastFinishedDate"]); s != "" {
			assertGMT(t, "finishedIslands[].lastFinishedDate", s)
		}
	}
}

// TestIslandRaidBlockedUntilIsRFC1123 锁定袭击保护截止时间的格式。
//
// 客户端 RaidBlockedUntil 是 DateTime；格式错了会变成 MinValue，
// 袭击保护窗口永远不生效。
func TestIslandRaidBlockedUntilIsRFC1123(t *testing.T) {
	g, _ := tutorialStoreAt(t, 4)
	// 直接造一个保护截止时间（未来 1 小时）。
	all := g.save("islands_progress.json")
	cfg := g.CurrentIsland()
	p := obj(all[cfg])
	p["raidBlockedUntil"] = time.Now().Add(time.Hour).UnixMilli()
	all[cfg] = p
	_ = g.writeSave("islands_progress.json", all)

	for _, v := range arr(g.Island()["playerCamps"]) {
		e := obj(v)
		if s := str(e["raidBlockedUntil"]); s != "" {
			assertGMT(t, "playerCamps[].raidBlockedUntil", s)
		}
	}
}

// TestNoRFC3339InClientPayload 兜底：扫描下发结构里有没有 RFC3339 形态的时间。
//
// 只查字符串值，避免误伤日志与内部字段。
func TestNoRFC3339InClientPayload(t *testing.T) {
	g := tutorialStore(t, 4)
	iso := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}`)

	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case string:
			if iso.MatchString(x) {
				t.Errorf("%s = %q 是 RFC3339 形态；下发给客户端的 DateTime "+
					"必须用 RFC1123 GMT，否则会被解析成 MinValue", path, x)
			}
		case map[string]any:
			for k, vv := range x {
				walk(path+"."+k, vv)
			}
		case []any:
			for i, vv := range x {
				walk(path+"["+itoa(i)+"]", vv)
			}
		}
	}
	walk("profile", g.Profile())
	walk("island", g.Island())
}

// itoa 是给测试用的极简整数转字符串（避免额外 import）。
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	buf := [20]byte{}
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(buf[pos:])
}
