// Package native 是 HTTP 传输层：把客户端请求分派到 game.Store，
// 并负责 JSON 序列化、状态码与鉴权/时间等协议细节。
//
// 路由按业务分成 11 组（serveMeta…serveSavegame），由 dispatch 依固定顺序调用；
// 顺序即优先级，前缀匹配（/attackHorde/、/playerProfiles/camp/）会盖住后面的
// 精确路径，所以调整分组顺序前先跑 routes_test.go 的基线。
// 纯静态响应集中在 staticRoutes 表里，其余仍按代码顺序判断。
// 未命中时返回 false，由 main 统一回 501 并打印 UNHANDLED。
package native

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"di7d/server/internal/applog"
	"di7d/server/internal/game"
)

// staticRoutes 是“精确路径 → 固定 JSON 响应”的表。
//
// 这里只放与请求方法、存档状态都无关的桩接口：客户端在启动流程里会挨个拉，
// 服务端只需要给个合法结构。响应体在多个请求间共享，只编码不修改，安全。
// 带副作用或需要读存档的接口（gamedata/params、anonymousLogin、/callback 等）
// 必须留在 serveMeta 里按代码顺序处理。
var staticRoutes = map[string]any{
	"/version":                        map[string]any{},
	"/api/v1/di7d-revival-v1/version": map[string]any{},
	"/api/v1/di7d-revival-v1/gamedata/version/v2": map[string]any{
		"version": 0, "minimalClientVersion": 0,
	},
	"/api/v1/di7d-revival-v1/gamedata/asset/client_android/gamedesign.zip/version/v2": map[string]any{
		"client_android/gamedesign.zip": "dev1",
	},
	"/api/v1/di7d-revival-v1/gamedata/asset/client_android/gamedesign.zip/load/v3": map[string]any{},
	"/api/v1/di7d-revival-v1/sendClientEvent":                                      map[string]any{},
}

// Handler 持有 HTTP 层状态：对外基址、数据/存档目录、业务入口与串行化互斥锁。
// 除 SSE 外，每个请求都要走 game.Store，本质是一次“读-改-写”，
// 所以这里必须串行（见 mu 的说明）。
type Handler struct {
	Base     string
	DataDir  string
	SavesDir string
	Game     *game.Store

	// Accounts 是单账号凭据表（固定 1001）。为 nil 时退化为无凭据模式
	// （测试夹具与直接装配 Store 的旧用法）。
	Accounts *game.AccountTable

	// mu 串行化请求处理。每个接口本质都是对 JSON 存档的“读-改-写”
	// （袭击结算要扣幸存者、开箱计时、商店次数），两个重叠的轮询可能把同一股
	// 尸群结算两次，或用旧副本覆盖新存档。SSE 长连接不参与加锁，
	// 因为它会占住整个会话。
	mu sync.Mutex

	// accountID 是当前请求的账号 id（恒为 1001），供 /users/{id} 判断“是不是本人”。
	accountID string
}

// Serve 分派一个请求；返回 false 表示本层不处理（main 会回 501）。
//
// 每个请求都会记一行 REQ 日志（方法/路径/状态/耗时/请求体摘要），
// 进程被杀后仍能查到客户端调用与响应结果。
func (h *Handler) Serve(w http.ResponseWriter, r *http.Request) bool {
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w}
	var body *bodyCapture
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		body = captureRequestBody(r)
	}

	p := r.URL.Path
	// 先记请求再处理：进程若在这一条请求里被杀，REQ 行仍在，
	// 处理过程中产生的 SAVE/EVT 紧跟其后，最后是 RES 结果行。
	applog.RequestStart(r.Method, p, body.text())

	// 串行化会改状态的请求；事件流是长连接，不能持锁。
	// SSE 不读存档，也不参与账号切换，身份对它没有影响。
	var handled bool
	if strings.Contains(p, "registerForServerSentEvents") {
		handled = h.dispatch(sw, r, p)
	} else {
		handled = h.serveSerialized(sw, r, p)
	}

	status := sw.status
	if status == 0 {
		status = http.StatusOK
	}
	if !handled {
		// 未命中路由由 main 回 501；这里如实记录。
		status = http.StatusNotImplemented
	}
	preview := ""
	if status >= 400 {
		preview = sw.previewText()
	}
	applog.RequestDone(r.Method, p, status, time.Since(start), sw.bytes, preview)
	return handled
}

// serveSerialized 在互斥锁内校验身份，再把请求分派下去。
//
// 单账号后这里不再"切换账号"，只确认 Store 存在（Accounts 为 nil 时用装配好的
// Game）。保留 serveSerialized 这一层是因为 accountID 仍需按请求设置，
// 供 /users/{id} 判断“是不是本人”。
func (h *Handler) serveSerialized(w http.ResponseWriter, r *http.Request, p string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	acc, st := h.resolveAccount(r)
	prevGame, prevSaves, prevID := h.Game, h.SavesDir, h.accountID
	defer func() { h.Game, h.SavesDir, h.accountID = prevGame, prevSaves, prevID }()
	if st != nil {
		h.Game, h.SavesDir, h.accountID = st, st.SavesDir, acc.ID
	}
	// 每日重置跟随请求账号（只有 1001，所以每天跑一次）。
	if h.Game != nil {
		h.Game.DailyTick()
	}
	return h.dispatch(w, r, p)
}

// resolveAccount 按 Authorization: Bearer 校验身份，返回唯一账号与它的 Store。
//
// token 认不出来也**不拒绝**，直接落到 1001 的 Store：这是单人本地服务端，
// 客户端 KeyChain 里可能留着上一份存档的旧 token（例如重新打包分发后换了一台
// 设备），若这里回 401，玩家就要先手动清缓存才能进游戏。凭据校验仍然在
// POST auth 那一步保留语义（密码不对就 401），只是“请求带了个陌生 token”
// 不该让整台设备不可用。
func (h *Handler) resolveAccount(r *http.Request) (game.CASAccount, *game.Store) {
	if h.Accounts == nil {
		return game.CASAccount{}, nil
	}
	if tok := bearerToken(r); tok != "" {
		if acc, ok := h.Accounts.ByToken(tok); ok {
			return acc, h.Accounts.DefaultStore()
		}
		applog.Event("auth.token_unknown", "path", r.URL.Path)
	}
	return game.CASAccount{ID: game.LocalAccountID}, h.Accounts.DefaultStore()
}

// bearerToken 取 Authorization 头里的 token；没有或格式不对时返回空串。
func bearerToken(r *http.Request) string {
	const prefix = "bearer "
	v := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(v) <= len(prefix) || !strings.EqualFold(v[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(v[len(prefix):])
}

// writeJSONResp 是统一的 JSON 响应出口（固定 Content-Type + 换行结尾）。
func writeJSONResp(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// dispatch 按固定顺序调用各业务分组，任一组接手即返回。
//
// 顺序就是优先级：前缀匹配（如 /attackHorde/、/playerProfiles/camp/）
// 会盖住后面同形状的精确路径，所以分组顺序不可随意调整；
// 调整前先跑 internal/native/routes_test.go 的基线用例。
func (h *Handler) dispatch(w http.ResponseWriter, r *http.Request, p string) bool {
	if h.serveMeta(w, r, p) {
		return true
	}
	if h.serveProfile(w, r, p) {
		return true
	}
	if h.serveHordeActions(w, r, p) {
		return true
	}
	if h.serveIslandMessages(w, r, p) {
		return true
	}
	if h.serveCamp(w, r, p) {
		return true
	}
	if h.serveShop(w, r, p) {
		return true
	}
	if h.serveBoxAndBattle(w, r, p) {
		return true
	}
	if h.serveIslandState(w, r, p) {
		return true
	}
	if h.serveSocial(w, r, p) {
		return true
	}
	if h.serveAchievements(w, r, p) {
		return true
	}
	if h.serveSavegame(w, r, p) {
		return true
	}
	return false
}

// serveMeta 处理 serveMeta 这一组路由。
func (h *Handler) serveMeta(w http.ResponseWriter, r *http.Request, p string) bool {
	// 纯静态响应的精确路径先查表；这些路径不会命中下面的任何前缀规则。
	if body, ok := staticRoutes[p]; ok {
		writeJSONResp(w, body)
		return true
	}
	if strings.HasPrefix(p, "/api/v1/di7d-revival-v1/users/") && r.Method == http.MethodGet {
		h.serveUserResource(w, p)
		return true
	}
	if p == "/api/v1/di7d-revival-v1/playerProfiles/registerForServerSentEvents/" && r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(": connected\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
		return true
	}
	// 服务发现与凭据登录共用根路径：GET 取 _links，POST 才是 _links.self 改名的 auth 端点。
	if p == "/api/v1/di7d-revival-v1" {
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			writeJSONResp(w, map[string]any{"_links": map[string]any{
				"self":           map[string]any{"href": h.Base + "/api/v1/di7d-revival-v1", "rel": "self", "templated": false},
				"anonymousLogin": map[string]any{"href": h.Base + "/api/v1/di7d-revival-v1/anonymousLogin", "rel": "anonymousLogin", "templated": false},
			}})
			return true
		case http.MethodPost:
			return h.serveAuthLogin(w, r, p)
		}
		return false
	}
	if p == "/api/v1/di7d-revival-v1/anonymousLogin" && r.Method == http.MethodPost {
		if h.Accounts == nil {
			return false
		}
		// 匿名登录：发 token 给唯一账号 1001（不再注册新账号）。
		acc, err := h.Accounts.Register()
		if err != nil {
			applog.Event("auth.register_failed", "error", err.Error())
			writeAuthError(w, p)
			return true
		}
		h.redirectCallback(w, acc)
		return true
	}
	if p == "/callback" {
		if h.Accounts == nil {
			return false
		}
		// 只有一个账号，accountId 不必再解析：任何 accountId 都落到 1001。
		acc, _ := h.Accounts.Account(game.LocalAccountID)
		if acc.ID == "" {
			acc.ID = game.LocalAccountID
		}
		writeJSONResp(w, map[string]any{"_links": map[string]any{
			"user": map[string]any{"href": h.Base + "/api/v1/di7d-revival-v1/users/" + acc.ID, "rel": "user", "templated": false},
		}})
		return true
	}
	if p == "/api/v1/di7d-revival-v1/gamedata/params" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"server.speed\":1.0}"))
		return true
	}
	return false
}

// serveUserResource 处理 GET /users/{id}。
//
// 同一条路径在原版同时承担 CAS 账号与好友营地视图两个资源，靠响应字段并集兼容
// （docs/客户端与工具/认证与登录.md §8.1）。这里按 id 取对应账号的浅档案：本人再补账号字段，
// 好友营地标牌拿到的仍是浅档案，凭据不会出现在别人的视图里。
func (h *Handler) serveUserResource(w http.ResponseWriter, p string) {
	id := strings.TrimPrefix(p, "/api/v1/di7d-revival-v1/users/")
	body := h.userShallow(id)
	if id == h.requesterID() {
		if acc, ok := h.accountByID(id); ok {
			body["id"] = acc.ID
			body["password"] = acc.Password
			body["createdAt"] = acc.CreatedAt
			// accounts 必须是空数组而非 null：客户端对 accounts[] 直接 foreach，null 会 NRE。
			body["accounts"] = []any{}
			body["googlePlayIdentity"] = nil
		}
	}
	writeJSONResp(w, body)
}

// userShallow 返回 id 对应账号的浅档案。
//
// 已注册账号走它自己的存档；未注册的 id（演示好友 2002/2003）回退当前视图，
// 与旧行为一致，避免好友营地标牌拿到 503。
func (h *Handler) userShallow(id string) map[string]any {
	if h.Accounts != nil {
		if _, ok := h.Accounts.Account(id); ok {
			return h.Accounts.StoreFor(id).Shallow()
		}
	}
	if h.Game == nil {
		return map[string]any{"entityUpdatedAt": time.Now().UTC().Format(http.TimeFormat)}
	}
	return h.Game.Shallow()
}

// requesterID 返回当前请求的账号 id；无 token 的请求按默认账号处理。
func (h *Handler) requesterID() string {
	if h.accountID != "" {
		return h.accountID
	}
	return game.LocalAccountID
}

// accountByID 查账号表；没有账号表时返回 false（单账号装配）。
func (h *Handler) accountByID(id string) (game.CASAccount, bool) {
	if h.Accounts == nil {
		return game.CASAccount{}, false
	}
	return h.Accounts.Account(id)
}

// serveAuthLogin 处理 POST {前缀}?username=&password=，即 _links.self 改名后的 auth 端点。
//
// 响应形态与 anonymousLogin 完全一致：必须真的回 302，token 与 accountId 放在
// Location 的 fragment 里。客户端 ExtractAuthToken 读的是重定向后 URI 的 Fragment，
// 用 200 + JSON 直返会一直卡在认证失败。
func (h *Handler) serveAuthLogin(w http.ResponseWriter, r *http.Request, p string) bool {
	if h.Accounts == nil {
		return false
	}
	q := r.URL.Query()
	acc, ok := h.Accounts.Login(q.Get("username"), q.Get("password"))
	if !ok {
		applog.Event("auth.login_failed", "path", p)
		writeAuthError(w, p)
		return true
	}
	h.redirectCallback(w, acc)
	return true
}

// redirectCallback 下发授权重定向。
//
// accountId 同时出现在两处，缺一不可：
//   - fragment 给客户端 ExtractAuthToken 解析 access_token/accountId；
//   - query 让服务端在 /callback 时定位账号（fragment 不会发给服务端）。
//
// fragment 必须是 "k=v" 两段式、用 & 分隔：客户端 TryExtractUriParam 用 Split('=')
// 且要求长度恰为 2，值里不能再出现等号。
func (h *Handler) redirectCallback(w http.ResponseWriter, acc game.CASAccount) {
	w.Header().Set("Location", h.Base+"/callback?accountId="+acc.ID+"#access_token="+acc.Token+"&accountId="+acc.ID)
	w.WriteHeader(http.StatusFound)
}

// writeAuthError 按原版 ErrorResponse 结构回 401。
//
// 不能用 5xx：客户端会把 5xx 当服务不可用直接失败，而 401 + errorCode=1
// 才会走认证失败分支；errorCode 见 BackendErrorCode.AuthenticationFailed。
func writeAuthError(w http.ResponseWriter, path string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"timestamp":  time.Now().UTC().Format(http.TimeFormat),
		"status":     http.StatusUnauthorized,
		"errorCode":  1,
		"error":      "AuthenticationFailed",
		"exception":  "",
		"message":    "invalid username or password",
		"stacktrace": "",
		"path":       path,
	})
}

// gmtNow 返回 RFC1123 GMT 格式的当前时间。
//
// **所有下发给客户端的 DateTime 字段都必须用这个格式**：
// 客户端 Json.cs 把 HttpDateTimeConvertor 注册成全局转换器，它只认
// "Mon, 02 Jan 2006 15:04:05 GMT"；RFC3339/ISO 串会被静默解析成
// DateTime.MinValue（不是报错，是悄悄变成 0001-01-01），
// 表现为倒计时 0 秒、事件不显示、礼包判成未开始。
func gmtNow() string { return time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT") }

// serveProfile 处理 serveProfile 这一组路由。
func (h *Handler) serveProfile(w http.ResponseWriter, r *http.Request, p string) bool {
	if p == "/api/v1/di7d-revival-v1/playerProfiles/retrieveFriends" {
		now := gmtNow()
		out := []any{}
		for _, id := range h.Game.FriendIDs() {
			name := "Friend " + id
			if id == "2002" {
				name = "Sam B"
			} else if id == "2003" {
				name = "Marshanda"
			}
			out = append(out, map[string]any{"playerProfileId": id, "name": name, "islandConfigId": "32d076732bc8f2a4ea70fffb3bb9b936", "lastActivityTimestamp": now})
		}
		writeJSONResp(w, out)
		return true
	}
	if p == "/api/v1/di7d-revival-v1/playerProfiles/friendInvitesToIsland/" && r.Method == http.MethodGet {
		writeJSONResp(w, []any{})
		return true
	}
	if p == "/api/v1/di7d-revival-v1/playerProfiles/retrieveFriendInvites" || p == "/api/v1/di7d-revival-v1/playerProfiles/retrieveFriendRequests" || p == "/api/v1/di7d-revival-v1/playerProfiles/messages/unread" {
		writeJSONResp(w, []any{})
		return true
	}
	if strings.Contains(p, "/playerProfiles/") && strings.HasSuffix(p, "/lastUpdate") && r.Method == http.MethodGet {
		// 客户端会在后台轮询这个接口；若返回 501，会被它显示成
		// 通用的“未知错误”弹窗。
		writeJSONResp(w, map[string]any{"lastUpdatedAt": gmtNow()})
		return true
	}
	if p == "/api/v1/di7d-revival-v1/playerProfiles/changeMyName" && r.Method == http.MethodPut {
		var body struct {
			Name string `json:"name"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		if body.Name == "" {
			body.Name = "Survivor"
		}
		_ = h.Game.SetName(body.Name)
		writeJSONResp(w, h.Game.Profile())
		return true
	}
	if p == "/api/v1/di7d-revival-v1/playerProfiles/selectMyHero/v2" && r.Method == http.MethodPost {
		b, _ := io.ReadAll(r.Body)
		_ = h.Game.SetHeroSetup(b)
		writeJSONResp(w, h.Game.Profile())
		return true
	}
	if p == "/api/v1/di7d-revival-v1/playerProfiles/getMyCompanions" && r.Method == http.MethodGet {
		writeJSONResp(w, map[string]any{"heroCompanions": []any{
			map[string]any{"heroConfigId": "454951d645b56834d8c7996375c79126", "id": "2002", "name": "Sam B", "playerProfileId": "2002", "heroLevel": 1, "weaponLevel": 1, "selectedWeaponConfigId": "6dcb65933b60da648a8a57fb8c25f67c", "type": "Friend"},
			map[string]any{"heroConfigId": "ef4d8e0e50f1b4447bec603c6928dcb1", "id": "2003", "name": "Marshanda", "playerProfileId": "2003", "heroLevel": 1, "weaponLevel": 1, "selectedWeaponConfigId": "ed3d8846b1978f64b99b213cc66e606a", "type": "Friend"},
		}})
		return true
	}
	return false
}

// serveHordeActions 处理 serveHordeActions 这一组路由。
func (h *Handler) serveHordeActions(w http.ResponseWriter, r *http.Request, p string) bool {
	if strings.Contains(p, "/attackHorde/") && strings.HasSuffix(p, "/refresh/v2") && r.Method == http.MethodPost {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("true"))
		return true
	}
	if strings.Contains(p, "/attackHorde/") && (strings.HasSuffix(p, "/lure/v2") || strings.HasSuffix(p, "/start")) && r.Method == http.MethodPost {
		writeJSONResp(w, h.Game.EmptyTransaction())
		return true
	}
	if strings.Contains(p, "/attackHorde/") && strings.HasSuffix(p, "/release") && r.Method == http.MethodPost {
		writeJSONResp(w, h.Game.Island())
		return true
	}
	if strings.Contains(p, "/eventHordes/") && r.Method == http.MethodPost {
		// 事件尸群（限时任务）：win/lose 结算奖励，spawn/clear 是客户端
		// 调试菜单入口，attack/retreat 只回岛状态（客户端会 UpdateFrom）。
		id := eventHordeID(p)
		switch {
		case strings.HasSuffix(p, "/win"):
			writeJSONResp(w, h.Game.WinEventHorde(id, readKilledZombies(r)))
			return true
		case strings.HasSuffix(p, "/lose"):
			writeJSONResp(w, h.Game.LoseEventHorde(id, readKilledZombies(r)))
			return true
		case id == "spawn":
			writeJSONResp(w, h.Game.CheatSpawnEventHorde())
			return true
		case id == "clear":
			writeJSONResp(w, h.Game.ClearEventHorde())
			return true
		}
		writeJSONResp(w, h.Game.Island())
		return true
	}
	return false
}

// serveIslandMessages 处理 serveIslandMessages 这一组路由。
func (h *Handler) serveIslandMessages(w http.ResponseWriter, r *http.Request, p string) bool {
	if strings.Contains(p, "/islands/messagePing/") && r.Method == http.MethodPost {
		writeJSONResp(w, h.Game.Island())
		return true
	}
	if strings.HasSuffix(p, "/shallow") && r.Method == http.MethodPost {
		// /playerProfiles/{id}/shallow 会被 PublicPlayerProfilesCollection
		// 用来渲染岛上每个好友营地。它不能返回玩家自己的档案，
		// 否则营地标题会显示成错误的名字。
		id := ""
		if i := strings.Index(p, "/playerProfiles/"); i >= 0 {
			id = strings.TrimSuffix(p[i+len("/playerProfiles/"):], "/shallow")
		}
		if id != "" && id != "my" && id != "1001" {
			name := "Friend " + id
			if id == "2002" {
				name = "Sam B"
			} else if id == "2003" {
				name = "Marshanda"
			}
			writeJSONResp(w, map[string]any{
				// 把本地好友标记为 inactive，让 IslandPlayerCampView 在
				// gamedata 允许时能显示原版的踢人/投票按钮。
				"entityUpdatedAt": time.Now().UTC().Add(-7 * 24 * time.Hour).Format("Mon, 02 Jan 2006 15:04:05 GMT"),
				"name":            name,
				"campLevel":       1,
				"campItems":       []any{},
				"inventoryItems":  []any{map[string]any{"configId": "312e4b7c81f49b7458dfef84e9058b96", "itemId": "312e4b7c81f49b7458dfef84e9058b96", "amount": 0, "level": 0, "cardsAmount": 0, "boostLevel": 0}},
				"playerPower":     95,
				"selectedHero":    "454951d645b56834d8c7996375c79126",
			})
			return true
		}
		writeJSONResp(w, h.Game.Shallow())
		return true
	}
	return false
}

// serveCamp 处理 serveCamp 这一组路由。
func (h *Handler) serveCamp(w http.ResponseWriter, r *http.Request, p string) bool {
	if strings.Contains(p, "/playerProfiles/") && strings.Contains(p, "/camp/") && strings.HasSuffix(p, "/getLayout/v2") && r.Method == http.MethodGet {
		// IslandPlayerCampView 发来的好友营地布局请求。单机服务器没有
		// “每个好友的布局”，但必须返回结构合法的
		// CombinedCampLayoutPlayerPowerResponse，否则好友营地 UI 会一直停在错误占位。
		writeJSONResp(w, map[string]any{"playerPower": 95, "campItems": []any{}})
		return true
	}
	if p == "/api/v1/di7d-revival-v1/islands/votekick" && r.Method == http.MethodPost {
		var body struct {
			Kick     bool   `json:"kick"`
			PlayerID string `json:"playerProfileId"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		writeJSONResp(w, h.Game.VoteKick(body.PlayerID, body.Kick))
		return true
	}
	if strings.Contains(p, "/playerProfiles/camp/") && strings.Contains(p, "boost") && r.Method == http.MethodPost {
		var b struct {
			ItemID        string `json:"itemId"`
			CampItemID    string `json:"campItemId"`
			CurrentLevel  int    `json:"currentLevel"`
			TargetLevel   int    `json:"targetLevel"`
			InstantFinish bool   `json:"instantFinish"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		item := b.ItemID
		if item == "" {
			item = b.CampItemID
		}
		// 路径里也带 itemId：/playerProfiles/camp/boost/{campLayoutId}/{campItemId}
		// 客户端 AddSegment 两次，body 与路径都有；body 缺时退回路径末段。
		if item == "" {
			item = lastPathSegment(p)
		}
		res := h.Game.BoostCamp(item, b.InstantFinish)
		if res["error"] != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"timestamp": time.Now().UTC().Format(http.TimeFormat), "status": 400, "errorCode": 2012, "error": "NotAffordable", "message": "Not enough resources for this upgrade.", "exception": "", "stacktrace": "", "path": ""})
			return true
		}
		writeJSONResp(w, res)
		return true
	}
	if strings.Contains(p, "/playerProfiles/camp/") && strings.HasSuffix(p, "/cancelBoosting") && r.Method == http.MethodPost {
		parts := strings.Split(p, "/")
		item := ""
		if len(parts) >= 2 {
			item = parts[len(parts)-2]
		}
		writeJSONResp(w, h.Game.CancelCamp(item))
		return true
	}
	if strings.Contains(p, "/inventory/upgrade") && r.Method == http.MethodPost {
		var b struct {
			ConfigID string `json:"configId"`
			GachaID  string `json:"gachaCardConfigId"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		cfg := b.ConfigID
		if cfg == "" {
			cfg = b.GachaID
		}
		res := h.Game.UpgradeItem(cfg)
		if res["error"] != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"timestamp": time.Now().UTC().Format(http.TimeFormat), "status": 400, "errorCode": 2012, "error": "NotAffordable", "message": "Not enough resources for this upgrade.", "exception": "", "stacktrace": "", "path": ""})
			return true
		}
		writeJSONResp(w, res)
		return true
	}
	if strings.Contains(p, "/playerProfiles/camp/") && strings.HasSuffix(p, "/updateLayout") && r.Method == http.MethodPost {
		parts := strings.Split(p, "/")
		campID := ""
		if len(parts) >= 2 {
			campID = parts[len(parts)-2]
		}
		var b struct {
			Placements []any `json:"itemPlacements"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		writeJSONResp(w, h.Game.UpdateLayout(campID, b.Placements))
		return true
	}
	if strings.Contains(p, "/playerProfiles/camp/") && strings.HasSuffix(p, "/sell") && r.Method == http.MethodPost {
		parts := strings.Split(p, "/")
		item := ""
		if len(parts) >= 2 {
			item = parts[len(parts)-2]
		}
		res := h.Game.SellCamp(item)
		if res["error"] != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"timestamp": time.Now().UTC().Format(http.TimeFormat), "status": 400, "errorCode": 2504, "error": "CampItemIdUnknown", "message": "Camp item not found.", "exception": "", "stacktrace": "", "path": ""})
			return true
		}
		writeJSONResp(w, res)
		return true
	}
	if strings.Contains(p, "/playerProfiles/camp/") && strings.HasSuffix(p, "/place/v3") && r.Method == http.MethodPost {
		parts := strings.Split(p, "/")
		campID := ""
		for i, x := range parts {
			if x == "camp" && i+1 < len(parts) {
				campID = parts[i+1]
			}
		}
		var b struct {
			ConfigID  string         `json:"templateItemConfigId"`
			Placement map[string]any `json:"placement"`
			MaxGems   int            `json:"maxPremiumCurrencyForMissingResources"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		res := h.Game.PlaceTrap(campID, b.ConfigID, b.Placement, b.MaxGems)
		if res["error"] != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"timestamp": time.Now().UTC().Format(http.TimeFormat), "status": 400, "errorCode": 2000, "error": "NotEnoughResources", "message": "Not enough metal to place this trap.", "exception": "", "stacktrace": "", "path": ""})
			return true
		}
		writeJSONResp(w, res)
		return true
	}
	return false
}

// serveShop 处理 serveShop 这一组路由。
func (h *Handler) serveShop(w http.ResponseWriter, r *http.Request, p string) bool {
	if p == "/api/v1/di7d-revival-v1/playerProfiles/startBundlePurchase" && r.Method == http.MethodPost {
		var b struct {
			ProductID  string `json:"productId"`
			ProductID2 string `json:"ProductId"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		pid := b.ProductID
		if pid == "" {
			pid = b.ProductID2
		}
		res := h.Game.PurchaseBundle(pid)
		if res["error"] != nil {
			if e, ok := res["error"].(string); ok && (e == "alreadyPurchased" || e == "purchaseLimit") {
				// 购买后客户端可能还留着一个过期的列表项。这里返回正常的空响应，
				// 避免过期点击弹出通用的“无法进行”错误框。
				writeJSONResp(w, h.Game.CampRewardResponse())
				return true
			}
			code := 2012
			name := "NotAffordable"
			msg := "Not enough gems for this purchase."
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"timestamp": time.Now().UTC().Format(http.TimeFormat), "status": 400, "errorCode": code, "error": name, "message": msg, "exception": "", "stacktrace": "", "path": ""})
			return true
		}
		writeJSONResp(w, res)
		return true
	}
	if p == "/api/v1/di7d-revival-v1/playerProfiles/inventory/purchase/v3" && r.Method == http.MethodPost {
		var b struct {
			ConfigID string `json:"configId"`
			Change   int    `json:"changeAmount"`
			Instant  bool   `json:"instantFinish"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		res := h.Game.PurchaseConsumable(b.ConfigID, b.Change, b.Instant)
		if res["error"] != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"timestamp": time.Now().UTC().Format(http.TimeFormat), "status": 400, "errorCode": 2012, "error": "NotAffordable", "message": "Not enough resources.", "exception": "", "stacktrace": "", "path": ""})
			return true
		}
		writeJSONResp(w, res)
		return true
	}
	if p == "/api/v1/di7d-revival-v1/playerProfiles/inventory/consume/v3" && r.Method == http.MethodPost {
		var b struct {
			ConfigID string `json:"configId"`
			Change   int    `json:"changeAmount"`
			Amount   int    `json:"amount"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		if b.Change == 0 {
			b.Change = b.Amount
		}
		if b.Change == 0 {
			b.Change = 1
		}
		writeJSONResp(w, h.Game.ConsumeItem(b.ConfigID, b.Change))
		return true
	}
	return false
}

// lastPathSegment 返回路径的最后一段，忽略尾斜杠。
//
// 客户端不少路由都带尾斜杠（/playerProfiles/startOpenGachaBox/box-xxx/、
// camp/{itemId}/sell/），直接用 LastIndex("/")+1 会得到空串。
func lastPathSegment(p string) string {
	p = strings.TrimSuffix(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// serveBoxAndBattle 处理 serveBoxAndBattle 这一组路由。
func (h *Handler) serveBoxAndBattle(w http.ResponseWriter, r *http.Request, p string) bool {
	// 开箱路由的 itemId 在**最后一段**，而客户端实际发的路径带尾斜杠
	// （/playerProfiles/startOpenGachaBox/box-xxxx/）。直接用
	// `p[LastIndex("/")+1:]` 会取到空串，于是 StartBox/FinishBox 拿空 itemId
	// 去比对、永远找不到箱子：表现是"点了开箱没反应，箱子还在"。
	// 统一先 Trim 掉尾斜杠再取最后一段。
	if strings.Contains(p, "/playerProfiles/startOpenGachaBox/") && r.Method == http.MethodPost {
		item := lastPathSegment(p)
		writeJSONResp(w, h.Game.StartBox(item))
		return true
	}
	if (strings.Contains(p, "/playerProfiles/finishOpenGachaBox/") || strings.Contains(p, "/playerProfiles/instantlyFinishOpenGachaBox/")) && r.Method == http.MethodPost {
		item := lastPathSegment(p)
		res := h.Game.FinishBox(item, strings.Contains(p, "instantly"))
		// 立即完成要扣宝石，失败时必须回标准 ErrorResponse 而不是 200+空奖励：
		// 客户端只把非 2xx 当失败（onError），200 会被当成"开箱成功但没东西"，
		// 箱子已经 done=true，玩家就永久丢了这个箱子。
		if res["error"] != nil {
			code, name, msg := 2012, "NotAffordable", "Not enough gems to instantly finish this box."
			if e, ok := res["error"].(string); ok && e == game.ErrInstantCostTableMissing {
				code, name, msg = 2504, "RewardUnknown", "Instant finish is unavailable."
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"timestamp": time.Now().UTC().Format(http.TimeFormat), "status": 400, "errorCode": code, "error": name, "message": msg, "exception": "", "stacktrace": "", "path": ""})
			return true
		}
		writeJSONResp(w, res)
		return true
	}
	if strings.Contains(p, "/attackHorde/") && (strings.HasSuffix(p, "/win/v3") || strings.HasSuffix(p, "/lose/v4")) && r.Method == http.MethodPost {
		parts := strings.Split(p, "/")
		horde := ""
		for i, x := range parts {
			if x == "attackHorde" && i+1 < len(parts) {
				horde = parts[i+1]
			}
		}
		kills := readKilledZombies(r)
		if strings.HasSuffix(p, "/win/v3") {
			writeJSONResp(w, h.Game.WinHorde(horde, kills))
		} else {
			writeJSONResp(w, h.Game.LoseHorde(horde, kills))
		}
		return true
	}
	return false
}

// eventHordeID 从 /eventHordes/{id}/{action} 里取事件尸群 id。
// 调试入口 /eventHordes/spawn|clear 没有真正的 id，这里返回动作名本身，
// 调用方按它分支（两者都是 POST）。
func eventHordeID(p string) string {
	parts := strings.Split(p, "/")
	for i, x := range parts {
		if x == "eventHordes" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	return ""
}

// readKilledZombies 从 FinishHordeAttackRequest 里取 killedZombies。
//
// 客户端在 /win/v3、/lose/v4 的请求体里都会带这个字段，原版服务端据此累加
// “僵尸手提箱”的击杀进度。读不到（空 body、旧客户端）按 0 处理，不能报错。
func readKilledZombies(r *http.Request) int {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil || len(raw) == 0 {
		return 0
	}
	var req struct {
		KilledZombies int `json:"killedZombies"`
	}
	if json.Unmarshal(raw, &req) != nil {
		return 0
	}
	if req.KilledZombies < 0 {
		return 0
	}
	return req.KilledZombies
}

// serveIslandState 处理 serveIslandState 这一组路由。
func (h *Handler) serveIslandState(w http.ResponseWriter, r *http.Request, p string) bool {
	// 客户端切岛的前置步骤：在岛内点“加入另一座岛”时，先 RequestLeave 再 CreateAndJoinIsland，
	// 且 createJoin 只在 leave 的 onSuccess 里发出。这里回 501 会让整条链断在第一步，
	// 客户端表现为切岛弹错、停在原岛。
	// 单人私服没有岛实例/占位需要释放，回空对象即可；也不能写 lastIslandLeaveTimestamp：
	// 客户端按 IslandLeaveCooldownHours(24h) 把“离开岛屿”锁成 CannotLeave，反而切不了岛。
	if p == "/api/v1/di7d-revival-v1/islands/leave" && r.Method == http.MethodPost {
		writeJSONResp(w, map[string]any{})
		return true
	}
	if p == "/api/v1/di7d-revival-v1/islands/finish/v2" && r.Method == http.MethodPost {
		cur := h.Game.CurrentIsland()
		h.Game.MarkFinished(cur)
		next := h.Game.NextIsland(cur)
		if cur == "5dd065cdce6f9fa469755238ff44af37" {
			next = "32d076732bc8f2a4ea70fffb3bb9b936"
		}
		if next == "" {
			next = cur
		}
		// 预览用 IslandPreview 而不是 IslandFor：后者会推进世界并把下一座岛的
		// 进度条目写进存档，等玩家真正 createJoin 进岛时「首次进入」判据已经失效，
		// 起始钢材一颗都不会发。
		writeJSONResp(w, map[string]any{"islandResponse": h.Game.IslandPreview(next), "playerProfileResponse": h.Game.Profile()})
		return true
	}
	if p == "/api/v1/di7d-revival-v1/islands/updateMyIslandAndMyProfile" && r.Method == http.MethodPost {
		if h.Game != nil {
			h.Game.EnsureRaidHordeCount()
		}
		writeJSONResp(w, map[string]any{"islandResponse": h.Game.Island(), "playerProfileResponse": h.Game.Profile()})
		return true
	}
	if strings.Contains(p, "/islands/createJoin/") && r.Method == http.MethodPost {
		requested := p[strings.LastIndex(p, "/")+1:]
		if !h.Game.HasIsland(requested) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"timestamp":"` + time.Now().UTC().Format(http.TimeFormat) + `","status":400,"errorCode":504,"error":"IslandNotFound","message":"This island is not available yet.","exception":"","stacktrace":"","path":""}`))
			return true
		}
		_ = h.Game.JoinIsland(requested)
		writeJSONResp(w, map[string]any{"islandResponse": h.Game.Island(), "playerProfileResponse": h.Game.Profile()})
		return true
	}
	if p == "/api/v1/di7d-revival-v1/islands/my" && r.Method == http.MethodGet {
		if h.Game != nil {
			h.Game.EnsureRaidHordeCount()
		}
		writeJSONResp(w, h.Game.Island())
		return true
	}
	if p == "/api/v1/di7d-revival-v1/playerProfiles/my" && r.Method == http.MethodGet {
		if h.Game != nil {
			h.Game.EnsureRaidHordeCount()
		}
		writeJSONResp(w, h.Game.Profile())
		return true
	}
	if strings.Contains(p, "/islands/") && strings.Contains(p, "/events/") && r.Method == http.MethodGet {
		// 路径：/islands/{islandId}/events/{count}/{page}
		// 客户端固定 count=10、page 从 1 开始；别岛 id 或越界页一律回 []，
		// 不能 501（RestResponse<List<IslandEvent>> 需要可反序列化的空数组）。
		if h.Game == nil {
			writeJSONResp(w, []any{})
			return true
		}
		parts := strings.Split(strings.Trim(p, "/"), "/")
		if len(parts) < 4 {
			writeJSONResp(w, []any{})
			return true
		}
		// 末三段依次是 page / count / "events"，岛 id 在它前面。
		page, _ := strconv.Atoi(parts[len(parts)-1])
		count, _ := strconv.Atoi(parts[len(parts)-2])
		islandID := parts[len(parts)-4]
		writeJSONResp(w, h.Game.IslandEventsPage(islandID, count, page))
		return true
	}
	return false
}

// serveSocial 处理 serveSocial 这一组路由。
func (h *Handler) serveSocial(w http.ResponseWriter, r *http.Request, p string) bool {
	if p == "/api/v1/di7d-revival-v1/playerProfiles/inviteFriendsToIsland/" && r.Method == http.MethodPost {
		var body struct {
			FriendIDs []string `json:"friendIds"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		writeJSONResp(w, h.Game.InviteFriends(body.FriendIDs))
		return true
	}
	if strings.Contains(p, "/playerProfiles/removeFriend/") && r.Method == http.MethodPost {
		id := strings.TrimSuffix(p[strings.LastIndex(p, "/")+1:], "/")
		writeJSONResp(w, h.Game.RemoveFriend(id))
		return true
	}
	if strings.Contains(p, "/playerProfiles/sendFriendRequest/") && r.Method == http.MethodPost {
		id := strings.TrimSuffix(p[strings.LastIndex(p, "/")+1:], "/")
		h.Game.AddFriend(id)
		writeJSONResp(w, h.Game.Profile())
		return true
	}
	if strings.Contains(p, "/collectMy") && strings.Contains(p, "/playerProfiles/") && r.Method == http.MethodPost {
		// 岛屿进度宝箱（clr-<岛索引>-<阶段>-tier）。响应必须带
		// itemRewardResponse.rewardItems，否则客户端奖励界面一开就卡死。
		id := p[strings.LastIndex(strings.TrimSuffix(p, "/"), "/")+1:]
		res := h.Game.CollectCampReward(id)
		if res["error"] != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"timestamp": time.Now().UTC().Format(http.TimeFormat), "status": 400, "errorCode": 2504, "error": "RewardUnknown", "message": "This reward is not available.", "exception": "", "stacktrace": "", "path": ""})
			return true
		}
		writeJSONResp(w, res)
		return true
	}
	if strings.Contains(p, "/achievements/") && strings.Contains(p, "/collect/") && r.Method == http.MethodPost {
		parts := strings.Split(strings.TrimSuffix(p, "/"), "/")
		tier := 0
		if len(parts) >= 1 {
			tier, _ = strconv.Atoi(parts[len(parts)-1])
		}
		cfg := ""
		if len(parts) >= 3 {
			cfg = parts[len(parts)-3]
		}
		res := h.Game.CollectAchievement(cfg, tier)
		if res["error"] != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"timestamp": time.Now().UTC().Format(http.TimeFormat), "status": 400, "errorCode": 2504, "error": "RewardUnknown", "message": "This reward is not available.", "exception": "", "stacktrace": "", "path": ""})
			return true
		}
		writeJSONResp(w, res)
		return true
	}
	return false
}

// serveAchievements 处理 serveAchievements 这一组路由。
func (h *Handler) serveAchievements(w http.ResponseWriter, r *http.Request, p string) bool {
	if strings.Contains(p, "/playerProfiles/openBonusBox") && r.Method == http.MethodPost {
		res := h.Game.OpenBonusBox()
		if res["error"] != nil {
			// 3006 = BonusBoxRequirementsNotMet：既可能是“今天已领完”，
			// 也可能是“击杀进度不足 200”（客户端 State 未 Fullfilled）。
			msg := "This bonus box has already been claimed today."
			if e, ok := res["error"].(string); ok && e == "bonusNotFulfilled" {
				msg = "Requires the full zombie kill progress before opening."
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"timestamp": time.Now().UTC().Format(http.TimeFormat), "status": 400, "errorCode": 3006, "error": "BonusBoxRequirementsNotMet", "message": msg, "exception": "", "stacktrace": "", "path": ""})
			return true
		}
		writeJSONResp(w, res)
		return true
	}
	if p == "/api/v1/di7d-revival-v1/achievements/updateMyProgress" && r.Method == http.MethodPost {
		b, _ := io.ReadAll(r.Body)
		writeJSONResp(w, h.updateAchievements(b))
		return true
	}
	if p == "/api/v1/di7d-revival-v1/achievements/my" && r.Method == http.MethodGet {
		writeJSONResp(w, h.achievements())
		return true
	}
	if p == "/api/v1/di7d-revival-v1/islands/hasJoined" {
		if h.Game != nil {
			h.Game.EnsureRaidHordeCount()
		}
		writeJSONResp(w, map[string]any{"islandId": "island-1"})
		return true
	}
	return false
}

// serveSavegame 处理 serveSavegame 这一组路由。
func (h *Handler) serveSavegame(w http.ResponseWriter, r *http.Request, p string) bool {
	if strings.Contains(p, "/clientSavegame/") {
		id := p[strings.LastIndex(p, "/")+1:]
		if id == "" || strings.ContainsAny(id, "\\/..") {
			http.Error(w, "bad save id", http.StatusBadRequest)
			return true
		}
		file := filepath.Join(h.SavesDir, "savegame_"+id+".json")
		if r.Method == http.MethodPut {
			b, _ := io.ReadAll(r.Body)
			if len(b) > 0 {
				_ = os.MkdirAll(h.SavesDir, 0o755)
				tmp := file + ".tmp"
				if err := os.WriteFile(tmp, b, 0o644); err == nil {
					_ = os.Rename(tmp, file)
				}
			}
			writeJSONResp(w, map[string]any{})
			return true
		}
		if r.Method == http.MethodGet {
			if b, err := os.ReadFile(file); err == nil {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(b)
				return true
			}
			writeJSONResp(w, map[string]any{})
			return true
		}
	}
	return false
}

// achievements 组装客户端的成就列表（含各档位进度与领取状态）。
func (h *Handler) achievements() []any {
	type def struct {
		ConfigID string `json:"configId"`
	}
	var defs []def
	if b, err := os.ReadFile(filepath.Join(h.DataDir, "achievements_data.json")); err == nil {
		_ = json.Unmarshal(b, &defs)
	}
	state := map[string]struct {
		Tracker   int `json:"tracker"`
		Fulfilled int `json:"fulfilled"`
		Collected int `json:"collected"`
	}{}
	if b, err := os.ReadFile(filepath.Join(h.SavesDir, "achievements_state.json")); err == nil {
		_ = json.Unmarshal(b, &state)
	}
	out := make([]any, 0, len(defs))
	for _, d := range defs {
		s := state[d.ConfigID]
		out = append(out, map[string]any{
			"achievementConfigId":  d.ConfigID,
			"trackerCounter":       s.Tracker,
			"tierFulfilledCounter": s.Fulfilled,
			"tierCollectedCounter": s.Collected,
		})
	}
	return out
}

// updateAchievements 上报成就进度并返回更新后的列表。
func (h *Handler) updateAchievements(body []byte) map[string]any {
	type tier struct {
		Threshold int `json:"threshold"`
	}
	type def struct {
		ConfigID string `json:"configId"`
		Tiers    []tier `json:"tiers"`
	}
	var defs []def
	if b, err := os.ReadFile(filepath.Join(h.DataDir, "achievements_data.json")); err == nil {
		_ = json.Unmarshal(b, &defs)
	}
	byID := map[string]def{}
	for _, d := range defs {
		byID[d.ConfigID] = d
	}
	type achState struct {
		Tracker   int            `json:"tracker"`
		Fulfilled int            `json:"fulfilled"`
		Collected int            `json:"collected"`
		Granted   map[string]int `json:"granted,omitempty"`
	}
	state := map[string]achState{}
	stateFile := filepath.Join(h.SavesDir, "achievements_state.json")
	if b, err := os.ReadFile(stateFile); err == nil {
		_ = json.Unmarshal(b, &state)
	}
	var in struct {
		Achievements []struct {
			ConfigID   string `json:"achievementConfigId"`
			NewCount   int    `json:"newTrackerCount"`
			KnownCount int    `json:"lastKnownTrackerCount"`
		} `json:"achievements"`
	}
	_ = json.Unmarshal(body, &in)
	out := make([]any, 0, len(in.Achievements))
	for _, a := range in.Achievements {
		if a.ConfigID == "" {
			continue
		}
		st := state[a.ConfigID]
		if a.NewCount > st.Tracker {
			st.Tracker = a.NewCount
		}
		if a.KnownCount > st.Tracker {
			st.Tracker = a.KnownCount
		}
		if d, ok := byID[a.ConfigID]; ok {
			f := 0
			for _, t := range d.Tiers {
				if st.Tracker >= t.Threshold {
					f++
				}
			}
			if f > st.Fulfilled {
				st.Fulfilled = f
			}
		}
		state[a.ConfigID] = st
		out = append(out, map[string]any{
			"achievementConfigId": a.ConfigID,
			"trackerCount":        st.Tracker,
			"tierFulfilledCount":  st.Fulfilled,
			"lastFulfilledAt":     time.Now().UTC().Format(http.TimeFormat),
		})
	}
	_ = os.MkdirAll(h.SavesDir, 0o755)
	if b, err := json.Marshal(state); err == nil {
		_ = os.WriteFile(stateFile, b, 0o644)
	}
	return map[string]any{"achievements": out}
}
