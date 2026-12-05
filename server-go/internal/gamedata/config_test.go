package gamedata

import "testing"

// 夜间免袭击窗口决定尸群会不会生成，跨零点是最容易写错的一段。
func TestIsNightRaid(t *testing.T) {
	cases := []struct {
		name       string
		start, end int
		hour       int
		want       bool
	}{
		{"跨零点-窗口前", 23, 8, 22, false},
		{"跨零点-起点", 23, 8, 23, true},
		{"跨零点-零点", 23, 8, 0, true},
		{"跨零点-终点前", 23, 8, 7, true},
		{"跨零点-终点", 23, 8, 8, false},
		{"同日内-窗口外", 2, 6, 1, false},
		{"同日内-窗口内", 2, 6, 5, true},
		{"同日内-起点", 2, 6, 2, true},
		{"同日内-终点", 2, 6, 6, false},
		{"起止相同视为关闭", 0, 0, 0, false},
	}
	for _, c := range cases {
		cfg := &Config{NightRaidStartHour: c.start, NightRaidEndHour: c.end}
		if got := cfg.IsNightRaid(c.hour); got != c.want {
			t.Errorf("%s: IsNightRaid(%d)=%v，期望 %v", c.name, c.hour, got, c.want)
		}
	}
	var nilCfg *Config
	if nilCfg.IsNightRaid(23) {
		t.Error("nil 配置不应判定为夜间")
	}
}

// 杀人数表的缺省回落：表里没有该等级时，Boss 2 人、其余 1 人。
func TestKillSurvivorsDefault(t *testing.T) {
	var empty Config
	if got := empty.KillSurvivors(4); got != 2 {
		t.Errorf("Boss 缺省击杀 = %d，期望 2", got)
	}
	if got := empty.KillSurvivors(1); got != 1 {
		t.Errorf("普通缺省击杀 = %d，期望 1", got)
	}
	cfg := &Config{KillSurvivorPerHordeLevel: map[string]int{"3": 4}}
	if got := cfg.KillSurvivors(3); got != 4 {
		t.Errorf("表内值 = %d，期望 4", got)
	}
}
