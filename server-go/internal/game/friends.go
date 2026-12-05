// 本文件负责好友、岛屿邀请与踢人投票。
// 好友关系存在 friends.json，邀请存在 island_invites.json。
package game

import (
	"os"
	"strings"
	"time"

	"path/filepath"
)

// FriendIDs 返回好友 id 列表；friends.json 不存在时返回默认好友 2002/2003。
func (s *Store) FriendIDs() []string {
	if s == nil {
		return []string{"2002", "2003"}
	}
	path := filepath.Join(s.SavesDir, "friends.json")
	if _, err := os.Stat(path); err != nil {
		return []string{"2002", "2003"}
	}
	out := []string{}
	for _, v := range arr(s.save("friends.json")["ids"]) {
		if id := str(v); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// setFriendIDs 覆盖写入好友 id 列表（空 id 会被丢弃）。
func (s *Store) setFriendIDs(ids []string) {
	out := []any{}
	for _, id := range ids {
		if id != "" {
			out = append(out, id)
		}
	}
	_ = s.writeSave("friends.json", map[string]any{"ids": out})
}

// AddFriend 幂等地把 id 加入好友列表。
func (s *Store) AddFriend(id string) {
	if id == "" {
		return
	}
	for _, x := range s.FriendIDs() {
		if x == id {
			return
		}
	}
	ids := append(s.FriendIDs(), id)
	s.setFriendIDs(ids)
}

// RemoveFriend 解除好友关系，并清掉该好友在所有岛屿上占用的营地。
// 与 VoteKick 的区别：踢人只把人从当前岛移走，好友关系保留。
func (s *Store) RemoveFriend(id string) map[string]any {
	ids := []string{}
	for _, x := range s.FriendIDs() {
		if x != id {
			ids = append(ids, x)
		}
	}
	s.setFriendIDs(ids)
	progress := s.save("islands_progress.json")
	for cfg, v := range progress {
		p := obj(v)
		kept := []any{}
		removedLocs := map[string]bool{}
		for _, cv := range arr(p["friendCamps"]) {
			camp := obj(cv)
			if str(camp["playerProfileId"]) == id {
				if loc := str(camp["locationId"]); loc != "" {
					removedLocs[loc] = true
				}
				continue
			}
			kept = append(kept, camp)
		}
		changed := len(kept) != len(arr(p["friendCamps"]))
		if changed {
			p["friendCamps"] = kept
		}
		if s.removeHordesForLocations(p, removedLocs, s.now()) {
			changed = true
		}
		if changed {
			progress[cfg] = p
		}
	}
	_ = s.writeSave("islands_progress.json", progress)
	invites := s.save("island_invites.json")
	delete(invites, id)
	_ = s.writeSave("island_invites.json", invites)
	return s.Profile()
}

// validIslandInvites 返回尚未过期的岛屿邀请（inviteValidUntil 为 RFC1123）。
func (s *Store) validIslandInvites() []any {
	now := s.now()
	out := []any{}
	for _, v := range s.save("island_invites.json") {
		e := obj(v)
		until, err := time.Parse(time.RFC1123, str(e["inviteValidUntil"]))
		if err != nil || until.Before(now) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// InviteFriends 写入 24 小时有效的岛屿邀请；由于是单客户端服务器，
// 这里直接把“已接受”的好友营地放到另一个空闲营地位置。
// 这样 loot 尸群抵达时才会遇到有人的营地并转入攻击，而不是被直接丢弃。
func (s *Store) InviteFriends(ids []string) map[string]any {
	current := str(s.save("current_island.json")["configId"])
	if current == "" {
		current = TutorialIsland
	}
	progress := s.save("islands_progress.json")
	p := obj(progress[current])
	if len(p) == 0 {
		p = map[string]any{}
		progress[current] = p
	}
	defs := s.islandDefs()
	def := obj(defs[current])
	allCamps := arr(def["allCamps"])
	ownCamp := str(def["campLocation"])
	camps := arr(p["friendCamps"])
	used := map[string]bool{ownCamp: true}
	for _, v := range camps {
		used[str(obj(v)["locationId"])] = true
	}
	invites := s.save("island_invites.json")
	friendIDs := s.FriendIDs()
	for _, rawID := range ids {
		found := false
		for _, x := range friendIDs {
			if x == rawID {
				found = true
				break
			}
		}
		if !found {
			friendIDs = append(friendIDs, rawID)
		}
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		name := "Friend " + id
		if id == "2002" {
			name = "Sam B"
		} else if id == "2003" {
			name = "Marshanda"
		}
		invites[id] = map[string]any{
			"inviteValidUntil":  fmtGMT(s.now().Add(24 * time.Hour).UnixMilli()),
			"invitingName":      "Survivor",
			"invitingProfileId": s.playerID(),
			"playerProfileId":   id,
			"name":              name,
		}
		hasCamp := false
		for _, v := range camps {
			if str(obj(v)["playerProfileId"]) == id {
				hasCamp = true
				break
			}
		}
		if !hasCamp {
			for _, cv := range allCamps {
				loc := str(cv)
				if loc == "" || used[loc] {
					continue
				}
				camps = append(camps, map[string]any{"objectId": "camp-" + id, "locationId": loc, "playerProfileId": id})
				used[loc] = true
				break
			}
		}
	}
	p["friendCamps"] = camps
	s.setFriendIDs(friendIDs)
	_ = s.writeSave("island_invites.json", invites)
	_ = s.writeSave("islands_progress.json", progress)
	return s.Island()
}

// VoteKick 处理踢人投票：通过后移除该好友在本岛的营地与已抵达的尸群，
// 好友关系本身保留（与 RemoveFriend 不同）。
func (s *Store) VoteKick(playerID string, kick bool) map[string]any {
	if !kick || playerID == "" {
		return s.Island()
	}
	current := str(s.save("current_island.json")["configId"])
	if current == "" {
		current = TutorialIsland
	}
	progress := s.save("islands_progress.json")
	p := obj(progress[current])
	kept := []any{}
	removedLocs := map[string]bool{}
	for _, v := range arr(p["friendCamps"]) {
		camp := obj(v)
		if str(camp["playerProfileId"]) != playerID {
			kept = append(kept, camp)
			continue
		}
		if loc := str(camp["locationId"]); loc != "" {
			removedLocs[loc] = true
		}
	}
	changed := len(kept) != len(arr(p["friendCamps"]))
	if changed {
		p["friendCamps"] = kept
	}
	// 只清理“已经抵达被踢营地”的袭击。仍在路上的尸群继续前往目标，
	// 抵达后再由到达流程删除并补位。
	if s.removeHordesForLocations(p, removedLocs, s.now()) {
		changed = true
	}
	if changed {
		progress[current] = p
		_ = s.writeSave("islands_progress.json", progress)
	}
	if len(removedLocs) > 0 {
		invites := s.save("island_invites.json")
		delete(invites, playerID)
		_ = s.writeSave("island_invites.json", invites)
	}
	return s.Island()
}

// removeHordesForLocations 只删除已经抵达、且营地已不存在的袭击。
// 移动中的尸群故意保留：它们继续前往目标，抵达后由 processRaidArrivals 丢弃。
// 中途删除会让客户端的尸群视图短暂引用已删除对象（UI 闪烁），
// 而且空目标在抵达时本来就会被处理。
func (s *Store) removeHordesForLocations(p map[string]any, locs map[string]bool, now time.Time) bool {
	if len(locs) == 0 {
		return false
	}
	list := raidHordes(p)
	kept := make([]Horde, 0, len(list))
	for _, hd := range list {
		// arrivalAt 缺失（<=0）按已抵达处理，与清理前的口径一致。
		arrived := hd.ArrivalAt <= 0 || now.UnixMilli() >= hd.ArrivalAt
		if locs[hd.Target] && arrived {
			continue
		}
		kept = append(kept, hd)
	}
	if len(kept) == len(list) {
		return false
	}
	setRaidHordes(p, kept)
	return true
}

// friendCampLocations 返回好友营地占用的地点集合。
func (s *Store) friendCampLocations(p map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, v := range arr(p["friendCamps"]) {
		if loc := str(obj(v)["locationId"]); loc != "" {
			out[loc] = true
		}
	}
	return out
}
