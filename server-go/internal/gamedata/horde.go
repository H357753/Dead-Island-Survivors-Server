package gamedata

// HordeTemplates 是随机尸群模板：按"目标类型"决定尸群等级与掉落。
//
// default 是全局模板，islands 里可按岛覆盖。loot=其他营地、survivor=救援、
// raider=掠夺者。replace 语义（岛级覆盖整份模板）沿用原资产。
type HordeTemplates struct {
	Notes   string                               `json:"_说明"`
	Default map[string]*HordeTemplate            `json:"default"`
	Islands map[string]map[string]*HordeTemplate `json:"islands"`
}

type HordeTemplate struct {
	Level          int            `json:"level"`
	Rewards        []HordeReward  `json:"rewards"`
	RewardVariants []HordeVariant `json:"rewardVariants"`
}

type HordeReward struct {
	ItemConfigID string `json:"itemConfigId"`
	Amount       int    `json:"amount"`
	NumCards     int    `json:"numCards"`
}

type HordeVariant struct {
	Name    string        `json:"name"`
	Weight  int           `json:"weight"`
	Rewards []HordeReward `json:"rewards"`
}

// All 返回全局 default 模板，供启动校验。
func (h *HordeTemplates) All() map[string]*HordeTemplate {
	if h == nil {
		return nil
	}
	return h.Default
}

// Template 取某座岛某类尸群的模板：岛级覆盖优先，否则回落 default。
func (h *HordeTemplates) Template(islandID, kind string) *HordeTemplate {
	if h == nil {
		return nil
	}
	if byKind, ok := h.Islands[islandID]; ok {
		if tpl, ok := byKind[kind]; ok && tpl != nil {
			return tpl
		}
	}
	return h.Default[kind]
}
