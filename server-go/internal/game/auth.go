// 本文件是 CAS 账号域（单账号）。
//
// 客户端 AnonymousAuthenticator 有两条拿身份的路径：没存凭据时 POST
// anonymousLogin，存了凭据时 POST auth?username=&password=。两条路都必须能走通，
// 但目标账号只有一个——1001。
//
// 为什么只保留一个账号：这个工程是"离线单人游玩"的本地服务端，一个 APK 配一份
// 存档，多账号没有使用场景，却带来一串额外问题——账号 id 会漂移（每次清缓存重装
// 都变成 1002、1003…）、存档目录不再是固定路径（打包分发时要照顾任意目录）、
// 账号表本身还可能损坏导致起不来。固定为 1001 后存档目录恒定是
// server/saves/accounts/1001/，打包与恢复到处的部署都能直接跑。
//
// 凭据（username/password/token）仍然保留并落盘：客户端会把它写进 KeyChain，
// 冷启动用旧 token 请求，服务端必须能校验通过；只是这份凭据永远属于 1001。
package game

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"di7d/server/internal/applog"
	"di7d/server/internal/gamedata"
	"di7d/server/internal/jsonfile"
)

const (
	// LocalAccountID 是唯一账号 id，也是存档目录名。
	LocalAccountID = "1001"
	// accountsFile 是账号凭据文件，放在存档根目录。
	accountsFile = "accounts.json"
)

// CASAccount 是客户端 AuthInfo 需要的账号字段。
//
// Token 只走 302 Location 的 fragment，客户端从不落盘，所以每次登录换发；
// CreatedAt 必须 RFC1123 GMT，客户端的 HttpDateTimeConvertor 不认 ISO（会解析成 MinValue）。
type CASAccount struct {
	ID        string `json:"id"`
	Password  string `json:"password"`
	Token     string `json:"token"`
	CreatedAt string `json:"createdAt"`
	LastLogin string `json:"lastLoginAt,omitempty"`
}

// accountFile 是 accounts.json 的磁盘结构。
//
// 保留 accounts 映射是为了兼容已经存在的多账号存档文件：读到 old 里除 1001 之外
// 的账号直接忽略，不报错也不删除文件内容（用户可能想自己找回）。
type accountFile struct {
	Version  int                    `json:"version,omitempty"`
	NextID   int                    `json:"nextId,omitempty"`
	Accounts map[string]*CASAccount `json:"accounts,omitempty"`
	// 单账号扁平结构（最早的版本把 id/password 直接放在顶层）。
	ID        string `json:"id,omitempty"`
	Password  string `json:"password,omitempty"`
	Token     string `json:"token,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

// AccountTable 是单账号凭据表，同时提供唯一的 Store。
//
// 只保留一个 Store 实例：Store 内部有只读数据缓存与每日重置状态，
// 重复构造会让同一天的重置跑多次。
type AccountTable struct {
	dataDir  string
	savesDir string
	data     *gamedata.Data

	mu  sync.Mutex
	acc *CASAccount
	st  *Store
}

// OpenAccounts 打开存档根目录下的凭据文件，并把旧单账号存档迁进 accounts/1001/。
//
// 迁移失败直接返回错误：半迁移状态下继续跑，玩家会看到"档案丢了"，
// 比启动失败更难排查。
func OpenAccounts(dataDir, savesDir string) (*AccountTable, error) {
	data, err := gamedata.Load(dataDir)
	if err != nil {
		return nil, err
	}
	a := &AccountTable{
		dataDir:  dataDir,
		savesDir: savesDir,
		data:     data,
	}
	if err := a.load(); err != nil {
		return nil, err
	}
	if err := a.migrateLegacySaves(); err != nil {
		return nil, err
	}
	return a, nil
}

// load 读凭据文件；不存在或结构不认识时新建一份 1001 的凭据。
func (a *AccountTable) load() error {
	path := filepath.Join(a.savesDir, accountsFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			a.acc = newAccount(LocalAccountID, time.Now().UTC())
			return a.save()
		}
		return err
	}
	var f accountFile
	// 记事本另存会带 UTF-8 BOM；这是玩家可能手改的文件，去掉它再解析。
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if err := json.Unmarshal(raw, &f); err != nil {
		// 解析失败不该让服务端起不来：重新生成一份凭据，玩家最多重新登录一次。
		log.Printf("账号文件损坏，重建 %s: %v", accountsFile, err)
		a.acc = newAccount(LocalAccountID, time.Now().UTC())
		return a.save()
	}
	// 优先取 accounts 映射里的 1001，兼容旧的多账号结构。
	if acc := f.Accounts[LocalAccountID]; acc != nil && acc.ID != "" {
		a.acc = acc
		a.acc.ID = LocalAccountID
		return nil
	}
	// 其次看扁平结构。
	if f.ID != "" && f.Password != "" {
		a.acc = &CASAccount{
			ID: LocalAccountID, Password: f.Password, Token: f.Token,
			CreatedAt: f.CreatedAt,
		}
		if a.acc.CreatedAt == "" {
			a.acc.CreatedAt = fmtGMT(time.Now().UnixMilli())
		}
		return a.save()
	}
	a.acc = newAccount(LocalAccountID, time.Now().UTC())
	return a.save()
}

// migrateLegacySaves 把存档根目录下的旧单账号文件搬进 accounts/1001/。
//
// 旧布局（2026-11 之前）把 23 个 JSON 直接放在 server/saves/ 下；新布局按账号
// 分目录。只搬一次：目标文件已存在时跳过，避免覆盖新数据。
func (a *AccountTable) migrateLegacySaves() error {
	entries, err := os.ReadDir(a.savesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	target := a.savesDirFor(LocalAccountID)
	moved := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || e.Name() == accountsFile {
			continue
		}
		dst := filepath.Join(target, e.Name())
		if _, err := os.Stat(dst); err == nil {
			continue // 目标已存在，不覆盖
		}
		if err := os.MkdirAll(target, 0o755); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(a.savesDir, e.Name()), dst); err != nil {
			return err
		}
		moved++
	}
	if moved > 0 {
		applog.Event("auth.migrate", "account", LocalAccountID, "files", moved)
	}
	return nil
}

// Register 匿名登录：返回唯一账号 1001，并换发 token。
//
// 无账号表时代（测试夹具）也走这里，所以永远有账号可返回。
func (a *AccountTable) Register() (CASAccount, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.acc == nil {
		a.acc = newAccount(LocalAccountID, time.Now().UTC())
	}
	a.acc.Token = randomHex(8)
	a.acc.LastLogin = fmtGMT(time.Now().UTC().UnixMilli())
	if err := a.save(); err != nil {
		return CASAccount{}, err
	}
	applog.Event("auth.register", "account", a.acc.ID)
	return *a.acc, nil
}

// Login 校验客户端存下的用户名与密码，成功时换发新 token。
//
// 只认 1001 这一组凭据；用户名不同一律失败。失败返回 false，由传输层回
// 401 AuthenticationFailed：凭据是唯一真源，静默换发等于没有登录校验。
func (a *AccountTable) Login(username, password string) (CASAccount, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.acc == nil || username != a.acc.ID || password != a.acc.Password {
		return CASAccount{}, false
	}
	a.acc.Token = randomHex(8)
	a.acc.LastLogin = fmtGMT(time.Now().UTC().UnixMilli())
	if err := a.save(); err != nil {
		log.Printf("更新账号文件失败: %v", err)
	}
	applog.Event("auth.login", "account", a.acc.ID)
	return *a.acc, true
}

// Account 按 id 取账号：只有 1001 存在，其余返回 false。
//
// 好友营地标牌会按任意 id 查这里（演示好友 2002/2003），返回 false 让调用方
// 回退到浅档案，不会 503。
func (a *AccountTable) Account(id string) (CASAccount, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.acc == nil || id != LocalAccountID {
		return CASAccount{}, false
	}
	return *a.acc, true
}

// ByToken 按 Authorization 里的 token 反查账号。
//
// 只比对 1001 的 token：客户端冷启动会带旧 token，服务端重启后必须能认出来，
// 否则会被当成未知身份重新登录（凭据还在，玩家不会察觉，但会多一次往返）。
func (a *AccountTable) ByToken(token string) (CASAccount, bool) {
	if token == "" {
		return CASAccount{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.acc != nil && a.acc.Token == token {
		return *a.acc, true
	}
	return CASAccount{}, false
}

// DefaultStore 返回唯一账号的 Store，目录固定 accounts/1001/。
func (a *AccountTable) DefaultStore() *Store { return a.StoreFor(LocalAccountID) }

// StoreFor 返回账号的 Store；非 1001 的 id 一律落到 1001（不存在第二个存档）。
func (a *AccountTable) StoreFor(id string) *Store {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.storeLocked(id)
}

// storeLocked 装配 Store；调用方必须已经持有 a.mu。
func (a *AccountTable) storeLocked(id string) *Store {
	if a.st != nil {
		return a.st
	}
	dir := a.savesDirFor(LocalAccountID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("创建存档目录失败 %s: %v", dir, err)
	}
	a.st = &Store{DataDir: a.dataDir, SavesDir: dir, Data: a.data, AccountID: LocalAccountID}
	return a.st
}

// SavesDir 返回唯一存档目录（不创建）。
func (a *AccountTable) SavesDir(id string) string { return a.savesDirFor(LocalAccountID) }

func (a *AccountTable) savesDirFor(id string) string {
	return filepath.Join(a.savesDir, "accounts", LocalAccountID)
}

// save 原子写凭据文件。调用方必须已经持有 a.mu。
func (a *AccountTable) save() error {
	raw, err := json.Marshal(accountFile{
		Version:  1,
		Accounts: map[string]*CASAccount{LocalAccountID: a.acc},
	})
	if err != nil {
		return err
	}
	return jsonfile.WriteRaw(filepath.Join(a.savesDir, accountsFile), raw)
}

// newAccount 生成一组 1001 的凭据。
//
// password 与 token 都是随机串：password 会被客户端存进 KeyChain 并在冷启动时
// 回传，必须是服务端能验证的确定值，所以落盘。
func newAccount(id string, now time.Time) *CASAccount {
	return &CASAccount{
		ID:        id,
		Password:  randomHex(12),
		Token:     randomHex(8),
		CreatedAt: fmtGMT(now.UnixMilli()),
	}
}

// randomHex 生成 n 字节的随机十六进制串。
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// 随机源不可用时退回时间戳：id 碰撞风险远小于起不来。
		log.Printf("随机数生成失败，回退时间戳: %v", err)
		return fmt.Sprintf("%x", time.Now().UnixNano())[:n*2]
	}
	return hex.EncodeToString(b)
}
