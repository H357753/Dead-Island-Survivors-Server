package game

import (
	"os"
	"path/filepath"
	"testing"
)

// newTestAccounts 构造隔离的账号表。账号逻辑只碰凭据文件与存档目录，
// 数据表用工作区里的 server/（缺表时整体跳过）。
func newTestAccounts(t *testing.T) (*AccountTable, string) {
	t.Helper()
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	a, err := OpenAccounts(root, saves)
	if err != nil {
		t.Fatal(err)
	}
	return a, saves
}

// TestRegisterAlwaysReturnsFixedAccount 锁定单账号契约：
// 无论匿名登录多少次，拿到的都是 1001，不会膨胀出 1002、1003。
//
// 这是"完全打包运行"的前提：存档目录必须恒定，否则每清一次客户端缓存
// 就换一个账号目录，分发出去的那个 APK 找不到之前的存档。
func TestRegisterAlwaysReturnsFixedAccount(t *testing.T) {
	a, saves := newTestAccounts(t)

	first, err := a.Register()
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != LocalAccountID || first.Password == "" || first.Token == "" || first.CreatedAt == "" {
		t.Fatalf("首个账号不完整: %+v", first)
	}
	second, err := a.Register()
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != LocalAccountID {
		t.Fatalf("第二次匿名登录 id=%s want %s（单账号）", second.ID, LocalAccountID)
	}
	if second.Password != first.Password {
		t.Fatal("同一账号的密码必须稳定，否则客户端 KeyChain 里的旧凭据会失效")
	}
	if second.Token == first.Token {
		t.Fatal("每次登录都应换发 token")
	}
	if _, err := os.Stat(filepath.Join(saves, accountsFile)); err != nil {
		t.Fatalf("凭据文件未落盘: %v", err)
	}
}

// TestMigrateLegacySaves 验证旧单账号存档被搬进 accounts/1001/，
// 且迁移出来的存档仍归属唯一账号。
func TestMigrateLegacySaves(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	if err := os.WriteFile(filepath.Join(saves, "playername.json"), []byte(`{"name":"Old"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := OpenAccounts(root, saves)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(saves, "accounts", LocalAccountID, "playername.json")); err != nil {
		t.Fatalf("旧存档未迁移: %v", err)
	}
	acc, err := a.Register()
	if err != nil {
		t.Fatal(err)
	}
	if acc.ID != LocalAccountID {
		t.Fatalf("迁移后登录拿到 %s want %s", acc.ID, LocalAccountID)
	}
}

// TestLoginOnlyAcceptsLocalAccount 验证凭据登录只认 1001 这一组。
func TestLoginOnlyAcceptsLocalAccount(t *testing.T) {
	a, _ := newTestAccounts(t)
	acc, err := a.Register()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Login(LocalAccountID, acc.Password); !ok {
		t.Fatal("正确凭据应登录成功")
	}
	if _, ok := a.Login("1002", acc.Password); ok {
		t.Fatal("非 1001 的用户名必须登录失败")
	}
	if _, ok := a.Login(LocalAccountID, "wrong"); ok {
		t.Fatal("错误密码必须登录失败")
	}
}

// TestStoreIsSingle 验证 StoreFor 对任意 id 都返回同一份 Store，
// 且目录恒为 accounts/1001/。
func TestStoreIsSingle(t *testing.T) {
	a, saves := newTestAccounts(t)
	st1 := a.StoreFor(LocalAccountID)
	st2 := a.StoreFor("1002")
	if st1 != st2 {
		t.Fatal("单账号模式下不同 id 必须拿到同一个 Store")
	}
	want := filepath.Join(saves, "accounts", LocalAccountID)
	if st1.SavesDir != want {
		t.Fatalf("存档目录=%s want %s", st1.SavesDir, want)
	}
}

// TestByTokenRecognizesFixedAccount 验证 token 反查只认 1001。
func TestByTokenRecognizesFixedAccount(t *testing.T) {
	a, _ := newTestAccounts(t)
	acc, err := a.Register()
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := a.ByToken(acc.Token); !ok || got.ID != LocalAccountID {
		t.Fatalf("正确 token 应认出 %s，得到 %+v ok=%v", LocalAccountID, got, ok)
	}
	if _, ok := a.ByToken("deadbeef"); ok {
		t.Fatal("陌生 token 不应通过")
	}
}

// TestAccountRejectsForeignIDs 验证 Account 只对 1001 返回真。
//
// 好友营地标牌会按 2002/2003 查这里，返回 false 让调用方回退浅档案。
func TestAccountRejectsForeignIDs(t *testing.T) {
	a, _ := newTestAccounts(t)
	if _, ok := a.Account("2002"); ok {
		t.Fatal("好友 id 不应命中账号表")
	}
	if _, ok := a.Account(LocalAccountID); !ok {
		t.Fatal("1001 必须存在")
	}
}

// TestBrokenCredentialFileRecovers 验证凭据文件损坏时能自愈启动，
// 而不是整个服务端起不来——打包分发后玩家手改坏了也要能进游戏。
func TestBrokenCredentialFileRecovers(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	if err := os.WriteFile(filepath.Join(saves, accountsFile), []byte(`{not json`), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := OpenAccounts(root, saves)
	if err != nil {
		t.Fatalf("凭据损坏不该导致启动失败: %v", err)
	}
	acc, err := a.Register()
	if err != nil {
		t.Fatal(err)
	}
	if acc.ID != LocalAccountID || acc.Password == "" {
		t.Fatalf("重建后的账号不完整: %+v", acc)
	}
}

// TestLegacyMultiAccountFileKeeps1001 验证读到多账号遗留文件时只取 1001，
// 不会因为文件里还有 1002 就复活多账号行为。
func TestLegacyMultiAccountFileKeeps1001(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	legacy := `{"version":2,"nextId":1003,"accounts":{
		"1001":{"id":"1001","password":"pw1001","token":"t1","createdAt":"Mon, 02 Jan 2006 15:04:05 GMT"},
		"1002":{"id":"1002","password":"pw1002","token":"t2","createdAt":"Mon, 02 Jan 2006 15:04:05 GMT"}}}`
	if err := os.WriteFile(filepath.Join(saves, accountsFile), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := OpenAccounts(root, saves)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Login(LocalAccountID, "pw1001"); !ok {
		t.Fatal("应保留 1001 的原凭据")
	}
	if _, ok := a.Login("1002", "pw1002"); ok {
		t.Fatal("1002 必须被忽略")
	}
	if _, ok := a.Account("1002"); ok {
		t.Fatal("1002 不应再出现在账号表里")
	}
}
